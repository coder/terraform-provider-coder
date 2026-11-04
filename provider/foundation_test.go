package provider_test

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var foundationEnvVars = []string{
	"CODER_FOUNDATION_ID",
	"CODER_FOUNDATION_NAME",
	"CODER_FOUNDATION_TEMPLATE_IDS",
	"CODER_FOUNDATION_SNAPSHOT_ID",
	"CODER_FOUNDATION_OUTPUTS",
}

// setFoundationEnv sets every foundation environment variable, defaulting
// the ones missing from env to empty so the host environment cannot leak in.
func setFoundationEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range foundationEnvVars {
		t.Setenv(name, env[name])
	}
}

// requireRootOutputs returns the root module outputs as strings.
func requireRootOutputs(t *testing.T, state *terraform.State) map[string]string {
	t.Helper()
	outputs := map[string]string{}
	for name, output := range state.RootModule().Outputs {
		value, ok := output.Value.(string)
		require.True(t, ok, "output %q is %T, want string", name, output.Value)
		outputs[name] = value
	}
	return outputs
}

// diagnosticPattern matches text in a Terraform diagnostic. Terraform wraps
// long diagnostic lines, so any run of whitespace in text matches any run of
// whitespace in the output.
func diagnosticPattern(text string) *regexp.Regexp {
	words := strings.Fields(text)
	for i, word := range words {
		words[i] = regexp.QuoteMeta(word)
	}
	return regexp.MustCompile(strings.Join(words, `\s+`))
}

const testFoundationOutputs = `{
	"npm_registry_url": {"value": "https://npm.example.com", "type": "string", "sensitive": false},
	"namespaces": {"value": {"dev": "ns-dev", "prod": "ns-prod"}, "type": ["map", "string"], "sensitive": false},
	"zones": {"value": ["us-east-1b", "us-east-1a"], "type": ["set", "string"], "sensitive": false},
	"replicas": {"value": 3, "type": "number", "sensitive": false},
	"ratio": {"value": 0.25, "type": "number", "sensitive": false},
	"enabled": {"value": true, "type": "bool", "sensitive": false},
	"cluster": {
		"value": {"endpoint": "https://k8s.example.com", "ports": [443, 6443], "labels": {"team": "platform"}},
		"type": ["object", {"endpoint": "string", "ports": ["list", "number"], "labels": ["map", "string"]}],
		"sensitive": false
	},
	"pair": {"value": ["a", 1], "type": ["tuple", ["string", "number"]], "sensitive": false},
	"optional_map": {"value": null, "type": ["map", "string"], "sensitive": false},
	"db_password": {"value": "hunter2", "type": "string", "sensitive": true},
	"credentials": {"value": {"user": "admin", "token": "abc"}, "type": ["map", "string"], "sensitive": true}
}`

func TestFoundationEmpty(t *testing.T) {
	setFoundationEnv(t, nil)

	resource.Test(t, resource.TestCase{
		ProtoV5ProviderFactories: coderFactory(),
		IsUnitTest:               true,
		Steps: []resource.TestStep{{
			Config: `
			provider "coder" {}
			data "coder_foundation" "current" {}

			output "outputs" {
				value = jsonencode(data.coder_foundation.current.outputs)
			}
			output "sensitive_outputs" {
				value = nonsensitive(jsonencode(data.coder_foundation.current.sensitive_outputs))
			}
			output "template_ids" {
				value = jsonencode(data.coder_foundation.current.template_ids)
			}
			output "optional_output" {
				value = try(data.coder_foundation.current.outputs.npm_registry_url, "absent")
			}`,
			Check: func(state *terraform.State) error {
				foundation := state.RootModule().Resources["data.coder_foundation.current"]
				require.NotNil(t, foundation)
				attrs := foundation.Primary.Attributes
				assert.Equal(t, "", attrs["id"])
				assert.Equal(t, "", attrs["name"])
				assert.Equal(t, "", attrs["snapshot_id"])
				assert.Equal(t, "0", attrs["template_ids.#"])

				assert.Equal(t, map[string]string{
					"outputs":           "{}",
					"sensitive_outputs": "{}",
					"template_ids":      "[]",
					"optional_output":   "absent",
				}, requireRootOutputs(t, state))
				return nil
			},
		}},
	})
}

func TestFoundationOutputs(t *testing.T) {
	setFoundationEnv(t, map[string]string{
		"CODER_FOUNDATION_ID":           "8f3a8a52-3c2c-4a8e-9f7e-0a8f8c0d9a11",
		"CODER_FOUNDATION_NAME":         "platform",
		"CODER_FOUNDATION_TEMPLATE_IDS": `["11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"]`,
		"CODER_FOUNDATION_SNAPSHOT_ID":  "3c5d1a0e-7b9f-4d62-8e1a-5f2b6c7d8e9f",
		"CODER_FOUNDATION_OUTPUTS":      testFoundationOutputs,
	})

	resource.Test(t, resource.TestCase{
		ProtoV5ProviderFactories: coderFactory(),
		IsUnitTest:               true,
		Steps: []resource.TestStep{{
			Config: `
			provider "coder" {}
			data "coder_foundation" "current" {}

			resource "coder_agent" "dev" {
				os   = "linux"
				arch = "amd64"
				env = {
					npm_config_registry = data.coder_foundation.current.outputs.npm_registry_url
					DB_PASSWORD         = data.coder_foundation.current.sensitive_outputs.db_password
				}
			}

			# Non-sensitive outputs can be root outputs without sensitive = true.
			output "outputs" {
				value = data.coder_foundation.current.outputs
			}
			output "outputs_json" {
				value = jsonencode(data.coder_foundation.current.outputs)
			}
			output "sensitive_outputs_json" {
				value = nonsensitive(jsonencode(data.coder_foundation.current.sensitive_outputs))
			}
			output "template_ids" {
				value = jsonencode(data.coder_foundation.current.template_ids)
			}
			output "replicas_plus_one" {
				value = tostring(data.coder_foundation.current.outputs.replicas + 1)
			}
			output "enabled_label" {
				value = data.coder_foundation.current.outputs.enabled ? "on" : "off"
			}
			output "cluster_endpoint" {
				value = data.coder_foundation.current.outputs.cluster.endpoint
			}
			output "optional_map_is_null" {
				value = tostring(data.coder_foundation.current.outputs.optional_map == null)
			}
			# Sets cannot be indexed, so this only fails if the set type is kept.
			output "zones_indexable" {
				value = tostring(can(data.coder_foundation.current.outputs.zones[0]))
			}
			output "password_in_outputs" {
				value = try(data.coder_foundation.current.outputs.db_password, "absent")
			}`,
			Check: func(state *terraform.State) error {
				foundation := state.RootModule().Resources["data.coder_foundation.current"]
				require.NotNil(t, foundation)
				attrs := foundation.Primary.Attributes
				assert.Equal(t, "8f3a8a52-3c2c-4a8e-9f7e-0a8f8c0d9a11", attrs["id"])
				assert.Equal(t, "platform", attrs["name"])
				assert.Equal(t, "3c5d1a0e-7b9f-4d62-8e1a-5f2b6c7d8e9f", attrs["snapshot_id"])
				assert.Equal(t, "2", attrs["template_ids.#"])
				assert.Equal(t, "11111111-1111-1111-1111-111111111111", attrs["template_ids.0"])
				assert.Equal(t, "22222222-2222-2222-2222-222222222222", attrs["template_ids.1"])

				agent := state.RootModule().Resources["coder_agent.dev"]
				require.NotNil(t, agent)
				assert.Equal(t, "https://npm.example.com", agent.Primary.Attributes["env.npm_config_registry"])
				assert.Equal(t, "hunter2", agent.Primary.Attributes["env.DB_PASSWORD"])

				// The whole outputs object is a root output without
				// sensitive = true, and never includes sensitive outputs.
				rootOutputs := state.RootModule().Outputs
				require.Contains(t, rootOutputs, "outputs")
				assert.False(t, rootOutputs["outputs"].Sensitive)
				publicOutputs, ok := rootOutputs["outputs"].Value.(map[string]interface{})
				require.True(t, ok, "outputs is %T", rootOutputs["outputs"].Value)
				assert.ElementsMatch(t, []string{
					"npm_registry_url", "namespaces", "zones", "replicas", "ratio",
					"enabled", "cluster", "pair", "optional_map",
				}, slices.Collect(maps.Keys(publicOutputs)))
				delete(rootOutputs, "outputs")

				outputs := requireRootOutputs(t, state)
				assert.Equal(t, map[string]string{
					"outputs_json":           `{"cluster":{"endpoint":"https://k8s.example.com","labels":{"team":"platform"},"ports":[443,6443]},"enabled":true,"namespaces":{"dev":"ns-dev","prod":"ns-prod"},"npm_registry_url":"https://npm.example.com","optional_map":null,"pair":["a",1],"ratio":0.25,"replicas":3,"zones":["us-east-1a","us-east-1b"]}`,
					"sensitive_outputs_json": `{"credentials":{"token":"abc","user":"admin"},"db_password":"hunter2"}`,
					"template_ids":           `["11111111-1111-1111-1111-111111111111","22222222-2222-2222-2222-222222222222"]`,
					"replicas_plus_one":      "4",
					"enabled_label":          "on",
					"cluster_endpoint":       "https://k8s.example.com",
					"optional_map_is_null":   "true",
					"zones_indexable":        "false",
					"password_in_outputs":    "absent",
				}, outputs)
				return nil
			},
		}, {
			// The SDK test harness cannot read for_each instances back from
			// state, so only plan. Planning fails if the for_each value is
			// unknown or sensitive.
			Config: `
			provider "coder" {}
			data "coder_foundation" "current" {}

			resource "coder_agent" "dev" {
				os   = "linux"
				arch = "amd64"
			}

			# A map(string) output works in for_each without nonsensitive().
			resource "coder_env" "namespace" {
				for_each = data.coder_foundation.current.outputs.namespaces
				agent_id = coder_agent.dev.id
				name     = "NAMESPACE_${upper(each.key)}"
				value    = each.value
			}

			# So does a set(string) output.
			resource "coder_env" "zone" {
				for_each = data.coder_foundation.current.outputs.zones
				agent_id = coder_agent.dev.id
				name     = "ZONE_${replace(each.key, "-", "_")}"
				value    = each.value
			}`,
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		}, {
			// Sensitive outputs are rejected by for_each, which shows the
			// previous step passes because outputs are not sensitive.
			Config: `
			provider "coder" {}
			data "coder_foundation" "current" {}

			resource "coder_agent" "dev" {
				os   = "linux"
				arch = "amd64"
			}

			resource "coder_env" "credential" {
				for_each = data.coder_foundation.current.sensitive_outputs.credentials
				agent_id = coder_agent.dev.id
				name     = upper(each.key)
				value    = each.value
			}`,
			PlanOnly:    true,
			ExpectError: diagnosticPattern("Invalid for_each argument"),
		}},
	})
}

func TestFoundationSensitiveOutputsMarked(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outputs string
	}{
		{name: "Empty", outputs: ""},
		{name: "OnlyPublic", outputs: `{"url": {"value": "https://example.com", "type": "string", "sensitive": false}}`},
		{name: "WithSensitive", outputs: testFoundationOutputs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setFoundationEnv(t, map[string]string{
				"CODER_FOUNDATION_OUTPUTS": tc.outputs,
			})

			resource.Test(t, resource.TestCase{
				ProtoV5ProviderFactories: coderFactory(),
				IsUnitTest:               true,
				Steps: []resource.TestStep{{
					Config: `
					provider "coder" {}
					data "coder_foundation" "current" {}

					output "sensitive_outputs" {
						value = data.coder_foundation.current.sensitive_outputs
					}`,
					ExpectError: diagnosticPattern("Output refers to sensitive values"),
				}, {
					Config: `
					provider "coder" {}
					data "coder_foundation" "current" {}

					output "sensitive_outputs" {
						value     = data.coder_foundation.current.sensitive_outputs
						sensitive = true
					}`,
				}},
			})
		})
	}
}

func TestFoundationInvalidEnv(t *testing.T) {
	for _, tc := range []struct {
		name        string
		env         map[string]string
		expectError string
	}{
		{
			name:        "OutputsNotJSON",
			env:         map[string]string{"CODER_FOUNDATION_OUTPUTS": `{not json`},
			expectError: "CODER_FOUNDATION_OUTPUTS must be a JSON object keyed by output name: invalid character",
		},
		{
			name:        "OutputsNotObject",
			env:         map[string]string{"CODER_FOUNDATION_OUTPUTS": `["url"]`},
			expectError: "CODER_FOUNDATION_OUTPUTS must be a JSON object keyed by output name",
		},
		{
			name:        "OutputMissingType",
			env:         map[string]string{"CODER_FOUNDATION_OUTPUTS": `{"url": {"value": "https://example.com"}}`},
			expectError: `output "url": missing type`,
		},
		{
			name:        "OutputInvalidType",
			env:         map[string]string{"CODER_FOUNDATION_OUTPUTS": `{"url": {"value": "https://example.com", "type": "strin"}}`},
			expectError: `output "url": decode type "strin"`,
		},
		{
			name:        "OutputValueMismatch",
			env:         map[string]string{"CODER_FOUNDATION_OUTPUTS": `{"replicas": {"value": "three", "type": "number"}}`},
			expectError: `output "replicas": decode value as number`,
		},
		{
			name:        "TemplateIDsNotJSON",
			env:         map[string]string{"CODER_FOUNDATION_TEMPLATE_IDS": `not json`},
			expectError: "CODER_FOUNDATION_TEMPLATE_IDS must be a JSON array of strings: invalid character",
		},
		{
			name:        "TemplateIDsNotStrings",
			env:         map[string]string{"CODER_FOUNDATION_TEMPLATE_IDS": `[1, 2]`},
			expectError: "CODER_FOUNDATION_TEMPLATE_IDS must be a JSON array of strings",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setFoundationEnv(t, tc.env)

			resource.Test(t, resource.TestCase{
				ProtoV5ProviderFactories: coderFactory(),
				IsUnitTest:               true,
				Steps: []resource.TestStep{{
					Config: `
					provider "coder" {}
					data "coder_foundation" "current" {}`,
					ExpectError: diagnosticPattern(tc.expectError),
				}},
			})
		})
	}
}

func TestFoundationExample(t *testing.T) {
	setFoundationEnv(t, map[string]string{
		"CODER_FOUNDATION_ID":           "8f3a8a52-3c2c-4a8e-9f7e-0a8f8c0d9a11",
		"CODER_FOUNDATION_NAME":         "platform",
		"CODER_FOUNDATION_TEMPLATE_IDS": `["11111111-1111-1111-1111-111111111111"]`,
		"CODER_FOUNDATION_OUTPUTS": `{
			"npm_registry_url": {"value": "https://npm.example.com", "type": "string", "sensitive": false},
			"namespaces": {"value": {"dev": "ns-dev"}, "type": ["map", "string"], "sensitive": false},
			"database_url": {"value": "postgres://db.example.com", "type": "string", "sensitive": true}
		}`,
	})

	resource.Test(t, resource.TestCase{
		ProtoV5ProviderFactories: coderFactory(),
		IsUnitTest:               true,
		Steps: []resource.TestStep{{
			// The example uses for_each, which the SDK test harness cannot
			// read back from state, so only plan.
			Config:             mustReadFile(t, "../examples/data-sources/coder_foundation/data-source.tf"),
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		}},
	})
}

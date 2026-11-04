package provider_test

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/terraform-provider-coder/v2/provider"
)

func TestProvider(t *testing.T) {
	t.Parallel()
	tfProvider := provider.New()
	err := tfProvider.InternalValidate()
	require.NoError(t, err)
}

// TestProviderEmpty ensures that the provider can be configured without
// any actual input data. This is important for adding new fields
// with backwards compatibility guarantees.
func TestProviderEmpty(t *testing.T) {
	t.Parallel()
	resource.Test(t, resource.TestCase{
		ProtoV5ProviderFactories: coderFactory(),
		IsUnitTest:               true,
		Steps: []resource.TestStep{{
			Config: `
			provider "coder" {}
			data "coder_provisioner" "me" {}
			data "coder_workspace" "me" {}
			data "coder_workspace_owner" "me" {}
			data "coder_external_auth" "git" {
				id = "git"
			}
			data "coder_parameter" "param" {
				name = "hey"
			}
			data "coder_task" "me" {}`,
			Check: func(state *terraform.State) error {
				return nil
			},
		}},
	})
}

// TestProviderMuxSchema ensures that the SDK and framework providers can be
// served together. The mux server rejects providers whose provider-level
// schemas differ.
func TestProviderMuxSchema(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	providerServer, err := provider.NewMuxServer(ctx)
	require.NoError(t, err)

	resp, err := providerServer().GetProviderSchema(ctx, &tfprotov5.GetProviderSchemaRequest{})
	require.NoError(t, err)
	for _, d := range resp.Diagnostics {
		assert.NotEqual(t, tfprotov5.DiagnosticSeverityError, d.Severity, "%s: %s", d.Summary, d.Detail)
	}

	sdkProvider := provider.New()
	for name := range sdkProvider.DataSourcesMap {
		assert.Contains(t, resp.DataSourceSchemas, name)
	}
	for name := range sdkProvider.ResourcesMap {
		assert.Contains(t, resp.ResourceSchemas, name)
	}
	assert.Contains(t, resp.DataSourceSchemas, "coder_foundation")
}

// coderFactory serves the provider the same way main does, through the mux
// server that combines the SDK and framework providers.
func coderFactory() map[string]func() (tfprotov5.ProviderServer, error) {
	return map[string]func() (tfprotov5.ProviderServer, error){
		"coder": func() (tfprotov5.ProviderServer, error) {
			providerServer, err := provider.NewMuxServer(context.Background())
			if err != nil {
				return nil, err
			}
			return providerServer(), nil
		},
	}
}

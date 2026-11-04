package provider

import (
	"context"
	"math/big"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeFoundationOutputs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("Empty", func(t *testing.T) {
		t.Parallel()

		for _, raw := range []string{"", "  ", "{}", "null"} {
			outputs, sensitiveOutputs, err := decodeFoundationOutputs(ctx, raw)
			require.NoError(t, err, raw)

			empty := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}, map[string]tftypes.Value{})
			for _, value := range []tftypes.Value{
				requireTerraformValue(ctx, t, outputs.UnderlyingValue()),
				requireTerraformValue(ctx, t, sensitiveOutputs.UnderlyingValue()),
			} {
				assert.True(t, value.Equal(empty), "%q: got %s", raw, value)
			}
		}
	})

	t.Run("ExactTypes", func(t *testing.T) {
		t.Parallel()

		outputs, sensitiveOutputs, err := decodeFoundationOutputs(ctx, `{
			"url": {"value": "https://example.com", "type": "string", "sensitive": false},
			"namespaces": {"value": {"dev": "ns-dev"}, "type": ["map", "string"], "sensitive": false},
			"zones": {"value": ["b", "a"], "type": ["set", "string"], "sensitive": false},
			"ports": {"value": [443], "type": ["list", "number"], "sensitive": false},
			"pair": {"value": ["a", true], "type": ["tuple", ["string", "bool"]], "sensitive": false},
			"big": {"value": 9007199254740993, "type": "number", "sensitive": false},
			"enabled": {"value": false, "type": "bool", "sensitive": false},
			"nested": {
				"value": {"labels": {"team": "platform"}, "count": 2},
				"type": ["object", {"labels": ["map", "string"], "count": "number"}],
				"sensitive": false
			},
			"typed_null": {"value": null, "type": ["list", "string"], "sensitive": false},
			"missing_value": {"type": "string", "sensitive": false},
			"dynamic_null": {"value": null, "type": "dynamic", "sensitive": false},
			"secret": {"value": {"token": "abc"}, "type": ["map", "string"], "sensitive": true}
		}`)
		require.NoError(t, err)

		mapOfString := tftypes.Map{ElementType: tftypes.String}
		nestedType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{
			"labels": mapOfString,
			"count":  tftypes.Number,
		}}
		pairType := tftypes.Tuple{ElementTypes: []tftypes.Type{tftypes.String, tftypes.Bool}}
		bigNumber, _, err := big.ParseFloat("9007199254740993", 10, 512, big.ToNearestEven)
		require.NoError(t, err)

		expectedOutputs := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{
			"url":           tftypes.String,
			"namespaces":    mapOfString,
			"zones":         tftypes.Set{ElementType: tftypes.String},
			"ports":         tftypes.List{ElementType: tftypes.Number},
			"pair":          pairType,
			"big":           tftypes.Number,
			"enabled":       tftypes.Bool,
			"nested":        nestedType,
			"typed_null":    tftypes.List{ElementType: tftypes.String},
			"missing_value": tftypes.String,
			"dynamic_null":  tftypes.DynamicPseudoType,
		}}, map[string]tftypes.Value{
			"url": tftypes.NewValue(tftypes.String, "https://example.com"),
			"namespaces": tftypes.NewValue(mapOfString, map[string]tftypes.Value{
				"dev": tftypes.NewValue(tftypes.String, "ns-dev"),
			}),
			"zones": tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{
				tftypes.NewValue(tftypes.String, "a"),
				tftypes.NewValue(tftypes.String, "b"),
			}),
			"ports": tftypes.NewValue(tftypes.List{ElementType: tftypes.Number}, []tftypes.Value{
				tftypes.NewValue(tftypes.Number, big.NewFloat(443)),
			}),
			"pair": tftypes.NewValue(pairType, []tftypes.Value{
				tftypes.NewValue(tftypes.String, "a"),
				tftypes.NewValue(tftypes.Bool, true),
			}),
			"big":     tftypes.NewValue(tftypes.Number, bigNumber),
			"enabled": tftypes.NewValue(tftypes.Bool, false),
			"nested": tftypes.NewValue(nestedType, map[string]tftypes.Value{
				"labels": tftypes.NewValue(mapOfString, map[string]tftypes.Value{
					"team": tftypes.NewValue(tftypes.String, "platform"),
				}),
				"count": tftypes.NewValue(tftypes.Number, big.NewFloat(2)),
			}),
			"typed_null":    tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil),
			"missing_value": tftypes.NewValue(tftypes.String, nil),
			"dynamic_null":  tftypes.NewValue(tftypes.DynamicPseudoType, nil),
		})
		actualOutputs := requireTerraformValue(ctx, t, outputs.UnderlyingValue())
		assert.True(t, actualOutputs.Equal(expectedOutputs), "got %s\nwant %s", actualOutputs, expectedOutputs)

		var outputValues map[string]tftypes.Value
		require.NoError(t, actualOutputs.As(&outputValues))
		var bigValue *big.Float
		require.NoError(t, outputValues["big"].As(&bigValue))
		assert.Equal(t, "9007199254740993", bigValue.Text('f', -1), "large numbers keep their precision")

		expectedSensitive := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{
			"secret": mapOfString,
		}}, map[string]tftypes.Value{
			"secret": tftypes.NewValue(mapOfString, map[string]tftypes.Value{
				"token": tftypes.NewValue(tftypes.String, "abc"),
			}),
		})
		actualSensitive := requireTerraformValue(ctx, t, sensitiveOutputs.UnderlyingValue())
		assert.True(t, actualSensitive.Equal(expectedSensitive), "got %s\nwant %s", actualSensitive, expectedSensitive)
	})

	t.Run("EmptyCollectionOfDynamic", func(t *testing.T) {
		t.Parallel()

		// tolist([]) in Terraform produces a list of dynamic.
		outputs, _, err := decodeFoundationOutputs(ctx, `{"empty": {"value": [], "type": ["list", "dynamic"], "sensitive": false}}`)
		require.NoError(t, err)

		emptyList := tftypes.List{ElementType: tftypes.DynamicPseudoType}
		expected := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{
			"empty": emptyList,
		}}, map[string]tftypes.Value{
			"empty": tftypes.NewValue(emptyList, []tftypes.Value{}),
		})
		actual := requireTerraformValue(ctx, t, outputs.UnderlyingValue())
		assert.True(t, actual.Equal(expected), "got %s\nwant %s", actual, expected)
	})
}

func TestParseFoundationTemplateIDs(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"", " ", "null", "[]"} {
		ids, err := parseFoundationTemplateIDs(raw)
		require.NoError(t, err, raw)
		assert.NotNil(t, ids, raw)
		assert.Empty(t, ids, raw)
	}

	ids, err := parseFoundationTemplateIDs(`["a", "b"]`)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, ids)
}

type terraformValuer interface {
	ToTerraformValue(context.Context) (tftypes.Value, error)
}

func requireTerraformValue(ctx context.Context, t *testing.T, value terraformValuer) tftypes.Value {
	t.Helper()
	require.NotNil(t, value)
	tfValue, err := value.ToTerraformValue(ctx)
	require.NoError(t, err)
	return tfValue
}

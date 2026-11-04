package provider

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"golang.org/x/xerrors"
)

// Environment variables the Coder Terraform provisioner sets to describe the
// foundation attached to the build. Unset or empty variables mean no
// foundation is attached.
const (
	foundationIDEnv          = "CODER_FOUNDATION_ID"
	foundationNameEnv        = "CODER_FOUNDATION_NAME"
	foundationTemplateIDsEnv = "CODER_FOUNDATION_TEMPLATE_IDS"
	foundationSnapshotIDEnv  = "CODER_FOUNDATION_SNAPSHOT_ID"
	foundationOutputsEnv     = "CODER_FOUNDATION_OUTPUTS"
)

var _ datasource.DataSource = (*foundationDataSource)(nil)

func newFoundationDataSource() datasource.DataSource {
	return &foundationDataSource{}
}

type foundationDataSource struct{}

type foundationDataSourceModel struct {
	ID               types.String  `tfsdk:"id"`
	Name             types.String  `tfsdk:"name"`
	TemplateIDs      types.List    `tfsdk:"template_ids"`
	SnapshotID       types.String  `tfsdk:"snapshot_id"`
	Outputs          types.Dynamic `tfsdk:"outputs"`
	SensitiveOutputs types.Dynamic `tfsdk:"sensitive_outputs"`
}

func (*foundationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_foundation"
}

func (*foundationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dsschema.Schema{
		MarkdownDescription: "Use this data source to read the foundation attached to the template. " +
			"A foundation is a shared Terraform deployment managed by Coder, and templates attached to it read its root module outputs through this data source.\n\n" +
			"When no foundation is attached, `id`, `name`, and `snapshot_id` are empty strings, `template_ids` is an empty list, and `outputs` and `sensitive_outputs` are empty objects. " +
			"Outputs are also empty in the foundation's own builds. " +
			"Referencing an output that the foundation does not define is an error, so wrap outputs that may be absent in `try()`.\n\n" +
			"-> Foundations are an experimental Coder feature. Coder versions without foundation support never set the foundation environment variables, so this data source reports no foundation.",
		Attributes: map[string]dsschema.Attribute{
			"id": dsschema.StringAttribute{
				MarkdownDescription: "The ID of the foundation. Empty when no foundation is attached.",
				Computed:            true,
			},
			"name": dsschema.StringAttribute{
				MarkdownDescription: "The name of the foundation. Empty when no foundation is attached.",
				Computed:            true,
			},
			"template_ids": dsschema.ListAttribute{
				MarkdownDescription: "The IDs of the templates attached to the foundation. " +
					"In the foundation's own builds, these are the templates attached when the build was created. " +
					"In workspace builds, these are the templates recorded with the output snapshot.",
				ElementType: types.StringType,
				Computed:    true,
			},
			"snapshot_id": dsschema.StringAttribute{
				MarkdownDescription: "The ID of the output snapshot that `outputs` and `sensitive_outputs` were read from. " +
					"It is informational and should not be used to select resources.",
				Computed: true,
			},
			"outputs": dsschema.DynamicAttribute{
				MarkdownDescription: "The foundation's non-sensitive root module outputs, as an object keyed by output name. " +
					"Each output keeps its Terraform type, so maps and sets of strings can be used in `for_each` directly.",
				Computed: true,
			},
			"sensitive_outputs": dsschema.DynamicAttribute{
				MarkdownDescription: "The foundation's sensitive root module outputs, as an object keyed by output name. " +
					"Each output keeps its Terraform type. The attribute is always marked sensitive, even when it is empty.",
				Computed:  true,
				Sensitive: true,
			},
		},
	}
}

func (*foundationDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	templateIDs, err := parseFoundationTemplateIDs(os.Getenv(foundationTemplateIDsEnv))
	if err != nil {
		resp.Diagnostics.AddError("Invalid "+foundationTemplateIDsEnv, err.Error())
	}
	outputs, sensitiveOutputs, err := decodeFoundationOutputs(ctx, os.Getenv(foundationOutputsEnv))
	if err != nil {
		resp.Diagnostics.AddError("Invalid "+foundationOutputsEnv, err.Error())
	}
	if resp.Diagnostics.HasError() {
		return
	}

	templateIDList, diags := types.ListValueFrom(ctx, types.StringType, templateIDs)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &foundationDataSourceModel{
		ID:               types.StringValue(os.Getenv(foundationIDEnv)),
		Name:             types.StringValue(os.Getenv(foundationNameEnv)),
		TemplateIDs:      templateIDList,
		SnapshotID:       types.StringValue(os.Getenv(foundationSnapshotIDEnv)),
		Outputs:          outputs,
		SensitiveOutputs: sensitiveOutputs,
	})...)
}

// parseFoundationTemplateIDs parses a JSON array of strings. An empty input or
// a JSON null yields an empty, non-nil slice.
func parseFoundationTemplateIDs(raw string) ([]string, error) {
	ids := []string{}
	if strings.TrimSpace(raw) == "" {
		return ids, nil
	}
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, xerrors.Errorf("%s must be a JSON array of strings: %w", foundationTemplateIDsEnv, err)
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}

// foundationOutput is one entry of CODER_FOUNDATION_OUTPUTS. Value and Type
// use the JSON encodings from `terraform show -json`: Type is a cty type
// (for example "string" or ["map","string"]) and Value is decoded against it.
type foundationOutput struct {
	Value     json.RawMessage `json:"value"`
	Type      json.RawMessage `json:"type"`
	Sensitive bool            `json:"sensitive"`
}

// decodeFoundationOutputs decodes CODER_FOUNDATION_OUTPUTS into two objects
// keyed by output name: one with the non-sensitive outputs and one with the
// sensitive outputs. Each value is decoded with its declared Terraform type,
// so maps, sets, numbers, and typed nulls keep their exact types. An empty
// input yields two empty objects.
func decodeFoundationOutputs(ctx context.Context, raw string) (outputs types.Dynamic, sensitiveOutputs types.Dynamic, err error) {
	var entries map[string]foundationOutput
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			return types.Dynamic{}, types.Dynamic{}, xerrors.Errorf("%s must be a JSON object keyed by output name: %w", foundationOutputsEnv, err)
		}
	}

	public := newTerraformObjectBuilder()
	sensitive := newTerraformObjectBuilder()
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	// Sort so the first reported error is deterministic.
	slices.Sort(names)
	for _, name := range names {
		entry := entries[name]
		value, err := decodeFoundationOutput(entry)
		if err != nil {
			return types.Dynamic{}, types.Dynamic{}, xerrors.Errorf("output %q: %w", name, err)
		}
		if entry.Sensitive {
			sensitive.add(name, value)
		} else {
			public.add(name, value)
		}
	}

	outputs, err = public.dynamic(ctx)
	if err != nil {
		return types.Dynamic{}, types.Dynamic{}, xerrors.Errorf("build outputs: %w", err)
	}
	sensitiveOutputs, err = sensitive.dynamic(ctx)
	if err != nil {
		return types.Dynamic{}, types.Dynamic{}, xerrors.Errorf("build sensitive outputs: %w", err)
	}
	return outputs, sensitiveOutputs, nil
}

// decodeFoundationOutput decodes one output value against its declared type.
// A missing or null value decodes to a null of the declared type.
func decodeFoundationOutput(entry foundationOutput) (tftypes.Value, error) {
	if len(entry.Type) == 0 || string(entry.Type) == "null" {
		return tftypes.Value{}, xerrors.New("missing type")
	}
	ty, err := ctyjson.UnmarshalType(entry.Type)
	if err != nil {
		return tftypes.Value{}, xerrors.Errorf("decode type %s: %w", entry.Type, err)
	}
	value := cty.NullVal(ty)
	if len(entry.Value) > 0 {
		value, err = ctyjson.Unmarshal(entry.Value, ty)
		if err != nil {
			return tftypes.Value{}, xerrors.Errorf("decode value as %s: %w", ty.FriendlyName(), err)
		}
	}
	return ctyValueToTerraformValue(value)
}

// terraformObjectBuilder collects attributes for a tftypes object value.
type terraformObjectBuilder struct {
	types  map[string]tftypes.Type
	values map[string]tftypes.Value
}

func newTerraformObjectBuilder() *terraformObjectBuilder {
	return &terraformObjectBuilder{
		types:  map[string]tftypes.Type{},
		values: map[string]tftypes.Value{},
	}
}

func (b *terraformObjectBuilder) add(name string, value tftypes.Value) {
	b.types[name] = value.Type()
	b.values[name] = value
}

// dynamic returns the collected attributes as a dynamic object value. The
// object type is the exact set of attribute types, so an empty builder yields
// an empty object rather than null.
func (b *terraformObjectBuilder) dynamic(ctx context.Context) (types.Dynamic, error) {
	object, err := newTerraformValue(tftypes.Object{AttributeTypes: b.types}, b.values)
	if err != nil {
		return types.Dynamic{}, err
	}
	value, err := types.DynamicType.ValueFromTerraform(ctx, object)
	if err != nil {
		return types.Dynamic{}, err
	}
	dynamic, ok := value.(types.Dynamic)
	if !ok {
		return types.Dynamic{}, xerrors.Errorf("unexpected dynamic value type %T", value)
	}
	return dynamic, nil
}

// ctyTypeToTerraformType converts a cty type to the equivalent tftypes type.
func ctyTypeToTerraformType(ty cty.Type) (tftypes.Type, error) {
	switch {
	case ty == cty.DynamicPseudoType:
		return tftypes.DynamicPseudoType, nil
	case ty == cty.String:
		return tftypes.String, nil
	case ty == cty.Number:
		return tftypes.Number, nil
	case ty == cty.Bool:
		return tftypes.Bool, nil
	case ty.IsListType(), ty.IsSetType(), ty.IsMapType():
		elem, err := ctyTypeToTerraformType(ty.ElementType())
		if err != nil {
			return nil, err
		}
		switch {
		case ty.IsListType():
			return tftypes.List{ElementType: elem}, nil
		case ty.IsSetType():
			return tftypes.Set{ElementType: elem}, nil
		default:
			return tftypes.Map{ElementType: elem}, nil
		}
	case ty.IsObjectType():
		attrs := map[string]tftypes.Type{}
		for name, attrType := range ty.AttributeTypes() {
			converted, err := ctyTypeToTerraformType(attrType)
			if err != nil {
				return nil, xerrors.Errorf("attribute %q: %w", name, err)
			}
			attrs[name] = converted
		}
		return tftypes.Object{AttributeTypes: attrs}, nil
	case ty.IsTupleType():
		elems := make([]tftypes.Type, 0, len(ty.TupleElementTypes()))
		for i, elemType := range ty.TupleElementTypes() {
			converted, err := ctyTypeToTerraformType(elemType)
			if err != nil {
				return nil, xerrors.Errorf("element %d: %w", i, err)
			}
			elems = append(elems, converted)
		}
		return tftypes.Tuple{ElementTypes: elems}, nil
	default:
		return nil, xerrors.Errorf("unsupported type %s", ty.FriendlyName())
	}
}

// ctyValueToTerraformValue converts a known, unmarked cty value to the
// equivalent tftypes value, preserving its exact type.
func ctyValueToTerraformValue(value cty.Value) (tftypes.Value, error) {
	ty := value.Type()
	tfType, err := ctyTypeToTerraformType(ty)
	if err != nil {
		return tftypes.Value{}, err
	}
	if value.IsNull() {
		return tftypes.NewValue(tfType, nil), nil
	}
	if !value.IsWhollyKnown() {
		return tftypes.Value{}, xerrors.New("value is not known")
	}

	switch {
	case ty == cty.String:
		return newTerraformValue(tfType, value.AsString())
	case ty == cty.Number:
		return newTerraformValue(tfType, value.AsBigFloat())
	case ty == cty.Bool:
		return newTerraformValue(tfType, value.True())
	case ty.IsListType(), ty.IsSetType(), ty.IsTupleType():
		elems := make([]tftypes.Value, 0, value.LengthInt())
		for it := value.ElementIterator(); it.Next(); {
			key, elem := it.Element()
			converted, err := ctyValueToTerraformValue(elem)
			if err != nil {
				return tftypes.Value{}, xerrors.Errorf("element %s: %w", key.GoString(), err)
			}
			elems = append(elems, converted)
		}
		return newTerraformValue(tfType, elems)
	case ty.IsMapType():
		elems := map[string]tftypes.Value{}
		for it := value.ElementIterator(); it.Next(); {
			key, elem := it.Element()
			converted, err := ctyValueToTerraformValue(elem)
			if err != nil {
				return tftypes.Value{}, xerrors.Errorf("element %q: %w", key.AsString(), err)
			}
			elems[key.AsString()] = converted
		}
		return newTerraformValue(tfType, elems)
	case ty.IsObjectType():
		attrs := map[string]tftypes.Value{}
		for name := range ty.AttributeTypes() {
			converted, err := ctyValueToTerraformValue(value.GetAttr(name))
			if err != nil {
				return tftypes.Value{}, xerrors.Errorf("attribute %q: %w", name, err)
			}
			attrs[name] = converted
		}
		return newTerraformValue(tfType, attrs)
	default:
		return tftypes.Value{}, xerrors.Errorf("unsupported value of type %s", ty.FriendlyName())
	}
}

// newTerraformValue is tftypes.NewValue, but returns an error instead of
// panicking when the value does not match the type.
func newTerraformValue(t tftypes.Type, v any) (tftypes.Value, error) {
	if err := tftypes.ValidateValue(t, v); err != nil {
		return tftypes.Value{}, err
	}
	return tftypes.NewValue(t, v), nil
}

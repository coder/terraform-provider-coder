package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	providerschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-mux/tf5muxserver"
)

// providerTypeName is the provider type name shared by the SDK and framework
// providers. Resource and data source names are prefixed with it.
const providerTypeName = "coder"

// NewMuxServer returns a factory for a protocol version 5 server that serves
// the SDK provider returned by New and the framework provider returned by
// NewFrameworkProvider as a single provider. Resources and data sources that
// need features the SDK cannot express, such as dynamic attributes, live in
// the framework provider.
func NewMuxServer(ctx context.Context) (func() tfprotov5.ProviderServer, error) {
	muxServer, err := tf5muxserver.NewMuxServer(ctx,
		New().GRPCProvider,
		providerserver.NewProtocol5(NewFrameworkProvider()),
	)
	if err != nil {
		return nil, err
	}
	return muxServer.ProviderServer, nil
}

// NewFrameworkProvider returns the terraform-plugin-framework half of the
// provider. It is served alongside the SDK provider by NewMuxServer.
func NewFrameworkProvider() fwprovider.Provider {
	return &frameworkProvider{}
}

var _ fwprovider.Provider = (*frameworkProvider)(nil)

type frameworkProvider struct{}

func (*frameworkProvider) Metadata(_ context.Context, _ fwprovider.MetadataRequest, resp *fwprovider.MetadataResponse) {
	resp.TypeName = providerTypeName
}

// Schema must match the SDK provider schema in New exactly, because the mux
// server rejects providers whose schemas differ. The SDK provider owns
// validation and defaulting of these attributes.
func (*frameworkProvider) Schema(_ context.Context, _ fwprovider.SchemaRequest, resp *fwprovider.SchemaResponse) {
	resp.Schema = providerschema.Schema{
		Attributes: map[string]providerschema.Attribute{
			"url": providerschema.StringAttribute{
				Description: "The URL to access Coder.",
				Optional:    true,
			},
		},
	}
}

// Configure is a no-op. Framework data sources read their inputs from the
// environment and do not need provider configuration.
func (*frameworkProvider) Configure(context.Context, fwprovider.ConfigureRequest, *fwprovider.ConfigureResponse) {
}

func (*frameworkProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newFoundationDataSource,
	}
}

func (*frameworkProvider) Resources(context.Context) []func() resource.Resource {
	return nil
}

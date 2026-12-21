// Package provider is the Terraform provider for PIRS (https://pirs.host).
package provider

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/pirs-host/terraform-provider-pirs/internal/client"
)

var _ provider.Provider = &pirsProvider{}

type pirsProvider struct{ version string }

func New(version string) func() provider.Provider {
	return func() provider.Provider { return &pirsProvider{version: version} }
}

type providerModel struct {
	APIKey   types.String `tfsdk:"api_key"`
	Endpoint types.String `tfsdk:"endpoint"`
}

func (p *pirsProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "pirs"
	resp.Version = p.version
}

func (p *pirsProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manage PIRS (pirs.host) servers as code. Orders are paid from the account balance.",
		Attributes: map[string]schema.Attribute{
			"api_key": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "API key from the PIRS panel (API → Keys); a full-access key to create or delete resources. Prefer the `PIRS_API_KEY` environment variable over writing it in a file.",
			},
			"endpoint": schema.StringAttribute{
				Optional:    true,
				Description: "API address. Defaults to `" + client.DefaultEndpoint + "`; can be set with `PIRS_ENDPOINT` (for a local stand).",
			},
		},
	}
}

func (p *pirsProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if cfg.APIKey.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Unknown API key",
			"The API key is not known yet; pass it with the PIRS_API_KEY environment variable or a variable known at plan time.")
		return
	}
	key := os.Getenv("PIRS_API_KEY")
	if !cfg.APIKey.IsNull() {
		key = cfg.APIKey.ValueString()
	}
	key = strings.TrimSpace(key)
	if key == "" {
		resp.Diagnostics.AddError("Missing API key",
			"Set the PIRS_API_KEY environment variable (or the api_key provider argument). Create a key in the PIRS panel: API, Keys.")
		return
	}
	if !strings.HasPrefix(key, "pirs_") {
		resp.Diagnostics.AddError("Invalid API key", "A PIRS API key starts with \"pirs_\". Check that you did not paste something else.")
		return
	}
	endpoint := os.Getenv("PIRS_ENDPOINT")
	if !cfg.Endpoint.IsNull() && !cfg.Endpoint.IsUnknown() {
		endpoint = cfg.Endpoint.ValueString()
	}
	if endpoint != "" && !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		resp.Diagnostics.AddError("Invalid endpoint", "The endpoint must start with https:// (or http:// for a local stand).")
		return
	}
	c := client.New(endpoint, key, "terraform-provider-pirs/"+p.version)
	resp.DataSourceData = c
	resp.ResourceData = c
}

func (p *pirsProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{NewServerResource, NewSSHKeyResource, NewProjectResource, NewFirewallResource}
}

func (p *pirsProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{NewPlansDataSource, NewRegionsDataSource, NewTagsDataSource, NewServersDataSource}
}

// clientFrom takes the configured client out of ProviderData (nil before Configure ran).
func clientFrom(data any, diags interface{ AddError(string, string) }) *client.Client {
	if data == nil {
		return nil
	}
	c, ok := data.(*client.Client)
	if !ok {
		diags.AddError("Unexpected provider data", "Expected *client.Client; report this as a bug of the provider.")
		return nil
	}
	return c
}

func asAPI(err error, target **client.APIError) bool { return errors.As(err, target) }

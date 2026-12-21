package provider

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/pirs-host/terraform-provider-pirs/internal/client"
)

type serversDataSource struct{ client *client.Client }

type serversModel struct {
	ID        types.String       `tfsdk:"id"`
	Region    types.String       `tfsdk:"region"`
	Status    types.String       `tfsdk:"status"`
	Plan      types.String       `tfsdk:"plan"`
	ProjectID types.Int64        `tfsdk:"project_id"`
	Tags      types.Set          `tfsdk:"tags"`
	Servers   []discoveredServer `tfsdk:"servers"`
}
type discoveredServer struct {
	ID          string       `tfsdk:"id"`
	Name        string       `tfsdk:"name"`
	IP          string       `tfsdk:"ip"`
	Status      string       `tfsdk:"status"`
	Region      string       `tfsdk:"region"`
	Plan        string       `tfsdk:"plan"`
	OS          string       `tfsdk:"os"`
	PaidUntil   string       `tfsdk:"paid_until"`
	AutoRenew   bool         `tfsdk:"auto_renew"`
	ProjectID   types.Int64  `tfsdk:"project_id"`
	ProjectName types.String `tfsdk:"project_name"`
	Tags        []string     `tfsdk:"tags"`
	Networks    []membership `tfsdk:"networks"`
}

type membership struct {
	ID    int64  `tfsdk:"id"`
	Name  string `tfsdk:"name"`
	IP    string `tfsdk:"ip"`
	State string `tfsdk:"state"`
}

func NewServersDataSource() datasource.DataSource { return &serversDataSource{} }
func (d *serversDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_servers"
}
func (d *serversDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}
func (d *serversDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	text := func(help string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: help}
	}
	number := func(help string) schema.Int64Attribute {
		return schema.Int64Attribute{Computed: true, Description: help}
	}
	filter := func(help string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Description: help}
	}
	resp.Schema = schema.Schema{Description: "Discover existing servers with a read-only key. All filters must match. Results exclude deleted servers and are sorted by ID. An empty result is valid. Use IDs as map keys because names can repeat.", Attributes: map[string]schema.Attribute{
		"id":         text("Always `servers`."),
		"region":     filter("Exact region code, for example `de`."),
		"plan":       filter("Exact plan ID."),
		"status":     filter("Exact API status, for example `run` or `off`."),
		"project_id": schema.Int64Attribute{Optional: true, Description: "Project ID. Use zero for servers without a project."},
		"tags":       schema.SetAttribute{Optional: true, ElementType: types.StringType, Description: "Require all listed tags. Matching is exact."},
		"servers": schema.ListNestedAttribute{Computed: true, Description: "Matching servers.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"id": text("Stable server ID."), "name": text("Display name."), "ip": text("Public IP, empty until assigned."), "region": text("Region code."), "status": text("Current API status."), "plan": text("Plan ID."), "os": text("System ID."),
			"paid_until": text("End of the paid period, as reported by the API."), "auto_renew": schema.BoolAttribute{Computed: true, Description: "Whether automatic renewal is enabled."},
			"project_id": number("Project ID, or null."), "project_name": text("Project name, or null."),
			"tags": schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Tags in alphabetical order."},
			"networks": schema.ListNestedAttribute{Computed: true, Description: "Private network memberships, ordered by ID. Check state before using an address.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id": number("Network ID."), "name": text("Network name."), "ip": text("Private IP."), "state": text("Attachment state, for example `applied` or `pending`."),
			}}},
		}}},
	}}
}

func (d *serversDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg serversModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var tags []string
	if !cfg.Tags.IsNull() {
		resp.Diagnostics.Append(cfg.Tags.ElementsAs(ctx, &tags, false)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if d.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "Set PIRS_API_KEY before reading servers.")
		return
	}
	servers, err := d.client.ListServers(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot list servers", err.Error())
		return
	}
	cfg.ID = types.StringValue("servers")
	cfg.Servers = []discoveredServer{}
	for _, s := range servers {
		if s.Status == "deleted" || (!cfg.Region.IsNull() && s.Region != cfg.Region.ValueString()) ||
			(!cfg.Status.IsNull() && s.Status != cfg.Status.ValueString()) || (!cfg.Plan.IsNull() && s.Plan != cfg.Plan.ValueString()) {
			continue
		}
		var pid int64
		if s.Project != nil {
			pid = s.Project.ID
		}
		if !cfg.ProjectID.IsNull() && cfg.ProjectID.ValueInt64() != pid {
			continue
		}
		if slices.ContainsFunc(tags, func(tag string) bool { return !slices.Contains(s.Tags, tag) }) {
			continue
		}
		m := discoveredServer{ID: s.ID, Name: s.Name, IP: s.IP, OS: s.OS, Region: s.Region, Plan: s.Plan, Status: s.Status,
			PaidUntil: s.PaidUntil, AutoRenew: s.AutoRenew, Tags: append([]string{}, s.Tags...), Networks: []membership{}}
		if s.Project != nil {
			m.ProjectID = types.Int64Value(pid)
			m.ProjectName = types.StringValue(s.Project.Name)
		}
		slices.Sort(m.Tags)
		for _, n := range s.Networks {
			m.Networks = append(m.Networks, membership(n))
		}
		slices.SortFunc(m.Networks, func(a, b membership) int { return cmp.Compare(a.ID, b.ID) })
		cfg.Servers = append(cfg.Servers, m)
	}
	slices.SortFunc(cfg.Servers, func(a, b discoveredServer) int { return strings.Compare(a.ID, b.ID) })
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

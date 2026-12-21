package provider

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/pirs-host/terraform-provider-pirs/internal/client"
)

var (
	_ datasource.DataSource              = &plansDataSource{}
	_ datasource.DataSourceWithConfigure = &plansDataSource{}
	_ datasource.DataSource              = &tagsDataSource{}
	_ datasource.DataSource              = &regionsDataSource{}
	_ datasource.DataSourceWithConfigure = &regionsDataSource{}
)

func NewPlansDataSource() datasource.DataSource   { return &plansDataSource{} }
func NewRegionsDataSource() datasource.DataSource { return &regionsDataSource{} }

type plansDataSource struct{ client *client.Client }
type regionsDataSource struct{ client *client.Client }

type regionPriceModel struct {
	Region         types.String `tfsdk:"region"`
	Name           types.String `tfsdk:"name"`
	PriceMonth     types.Int64  `tfsdk:"price_month"`
	TrafficTBMonth types.Int64  `tfsdk:"traffic_tb_month"`
	InStock        types.Bool   `tfsdk:"in_stock"`
}

type planModel struct {
	ID       types.String       `tfsdk:"id"`
	Line     types.String       `tfsdk:"line"`
	Name     types.String       `tfsdk:"name"`
	CPU      types.Int64        `tfsdk:"cpu"`
	RAMGB    types.Int64        `tfsdk:"ram_gb"`
	DiskGB   types.Int64        `tfsdk:"disk_gb"`
	PortMbit types.Int64        `tfsdk:"port_mbit"`
	Terms    []types.Int64      `tfsdk:"terms"`
	Regions  []regionPriceModel `tfsdk:"regions"`
}

type plansModel struct {
	Region   types.String      `tfsdk:"region"`
	InStock  types.Bool        `tfsdk:"in_stock"`
	ID       types.String      `tfsdk:"id"`
	Line     types.String      `tfsdk:"line"`
	Currency types.String      `tfsdk:"currency"`
	Units    types.String      `tfsdk:"units"`
	Systems  map[string]string `tfsdk:"systems"`
	Plans    []planModel       `tfsdk:"plans"`
}

func (d *plansDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_plans"
}

func (d *plansDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Plans with prices by region and stock, and the operating systems that can be ordered. Prices are in the account's units.",
		Attributes: map[string]schema.Attribute{
			"id":       schema.StringAttribute{Computed: true, Description: "Always `plans`."},
			"region":   schema.StringAttribute{Optional: true, Description: "Only return this region and plans that offer it."},
			"in_stock": schema.BoolAttribute{Optional: true, Description: "Filter region offers by availability. Omit to show all. Availability can change before ordering."},
			"line":     schema.StringAttribute{Optional: true, Description: "Keep only this product line: `regular` (cloud), `channel`, `game`, `dedicated`."},
			"currency": schema.StringAttribute{Computed: true, Description: "Account currency, `RUB` or `USD`."},
			"units":    schema.StringAttribute{Computed: true, Description: "`rubles` or `cents`: the unit of every price."},
			"systems":  schema.MapAttribute{Computed: true, ElementType: types.StringType, Description: "Operating system keys (for `pirs_server.os`) and their names."},
			"plans": schema.ListNestedAttribute{
				Computed: true, Description: "The plans.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id": schema.StringAttribute{Computed: true, Description: "Plan id for `pirs_server.plan`."}, "line": schema.StringAttribute{Computed: true},
					"name": schema.StringAttribute{Computed: true}, "cpu": schema.Int64Attribute{Computed: true}, "ram_gb": schema.Int64Attribute{Computed: true},
					"disk_gb": schema.Int64Attribute{Computed: true}, "port_mbit": schema.Int64Attribute{Computed: true},
					"terms": schema.ListAttribute{Computed: true, ElementType: types.Int64Type, Description: "Months that can be paid at once."},
					"regions": schema.ListNestedAttribute{Computed: true, Description: "Where the plan is sold.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
						"region":           schema.StringAttribute{Computed: true, Description: "Region code for `pirs_server.region`."},
						"name":             schema.StringAttribute{Computed: true},
						"price_month":      schema.Int64Attribute{Computed: true, Description: "Price per month."},
						"traffic_tb_month": schema.Int64Attribute{Computed: true, Description: "Included traffic in TB per month; null when it is not counted."},
						"in_stock":         schema.BoolAttribute{Computed: true},
					}}},
				}},
			},
		},
	}
}

func (d *plansDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func sortedRegions(m map[string]client.RegionPrice) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (d *plansDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	var cfg plansModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := d.client.Plans(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the plans", err.Error())
		return
	}
	cfg.ID = types.StringValue("plans")
	cfg.Currency = types.StringValue(p.Currency)
	cfg.Units = types.StringValue(p.Units)
	cfg.Systems = p.Systems
	cfg.Plans = []planModel{}
	for _, pl := range p.Plans {
		if !cfg.Line.IsNull() && cfg.Line.ValueString() != pl.Line {
			continue
		}
		m := planModel{ID: types.StringValue(pl.ID), Line: types.StringValue(pl.Line), Name: types.StringValue(pl.Name),
			CPU: types.Int64Value(int64(pl.CPU)), RAMGB: types.Int64Value(int64(pl.RAMGB)), DiskGB: types.Int64Value(int64(pl.DiskGB)),
			PortMbit: types.Int64Value(int64(pl.PortMbit)), Terms: []types.Int64{}, Regions: []regionPriceModel{}}
		for _, t := range pl.Terms {
			m.Terms = append(m.Terms, types.Int64Value(int64(t)))
		}
		for _, r := range sortedRegions(pl.Regions) {
			rp := pl.Regions[r]
			if (!cfg.Region.IsNull() && r != cfg.Region.ValueString()) || (!cfg.InStock.IsNull() && rp.InStock != cfg.InStock.ValueBool()) {
				continue
			}
			rm := regionPriceModel{Region: types.StringValue(r), Name: types.StringValue(rp.Name), PriceMonth: types.Int64Value(int64(rp.PriceMonth)),
				TrafficTBMonth: types.Int64Null(), InStock: types.BoolValue(rp.InStock)}
			if rp.TrafficTBMonth != nil {
				rm.TrafficTBMonth = types.Int64Value(int64(*rp.TrafficTBMonth))
			}
			m.Regions = append(m.Regions, rm)
		}
		if len(m.Regions) > 0 || (cfg.Region.IsNull() && cfg.InStock.IsNull()) {
			cfg.Plans = append(cfg.Plans, m)
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// ---- regions: the API has no regions endpoint, so they are read from the plans

type regionModel struct {
	ID      types.String   `tfsdk:"id"`
	Name    types.String   `tfsdk:"name"`
	PlanIDs []types.String `tfsdk:"plan_ids"`
	InStock []types.String `tfsdk:"in_stock_plan_ids"`
}

type regionsModel struct {
	ID      types.String  `tfsdk:"id"`
	Regions []regionModel `tfsdk:"regions"`
}

func (d *regionsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_regions"
}

func (d *regionsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Regions where something is sold now, built from the plan list (the API has no separate regions endpoint).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "Always `regions`."},
			"regions": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id":                schema.StringAttribute{Computed: true, Description: "Region code for `pirs_server.region`."},
				"name":              schema.StringAttribute{Computed: true},
				"plan_ids":          schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Plans sold in the region."},
				"in_stock_plan_ids": schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Plans in stock in the region right now."},
			}}},
		},
	}
}

func (d *regionsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *regionsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	p, err := d.client.Plans(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the plans", err.Error())
		return
	}
	byID := map[string]*regionModel{}
	for _, pl := range p.Plans {
		for _, r := range sortedRegions(pl.Regions) {
			rp := pl.Regions[r]
			m := byID[r]
			if m == nil {
				m = &regionModel{ID: types.StringValue(r), Name: types.StringValue(rp.Name), PlanIDs: []types.String{}, InStock: []types.String{}}
				byID[r] = m
			}
			m.PlanIDs = append(m.PlanIDs, types.StringValue(pl.ID))
			if rp.InStock {
				m.InStock = append(m.InStock, types.StringValue(pl.ID))
			}
		}
	}
	ids := make([]string, 0, len(byID))
	for k := range byID {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	out := regionsModel{ID: types.StringValue("regions"), Regions: []regionModel{}}
	for _, id := range ids {
		out.Regions = append(out.Regions, *byID[id])
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &out)...)
}

// ---- tags

type tagsDataSource struct{ client *client.Client }

func NewTagsDataSource() datasource.DataSource { return &tagsDataSource{} }

type tagModel struct {
	Tag     types.String `tfsdk:"tag"`
	Servers types.Int64  `tfsdk:"servers"`
}

type tagsModel struct {
	ID   types.String `tfsdk:"id"`
	Tags []tagModel   `tfsdk:"tags"`
}

func (d *tagsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tags"
}

func (d *tagsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The tags in use on the account's servers, the most used first.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "Always `tags`."},
			"tags": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"tag": schema.StringAttribute{Computed: true}, "servers": schema.Int64Attribute{Computed: true, Description: "How many servers carry the tag."},
			}}},
		},
	}
}

func (d *tagsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *tagsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	tags, err := d.client.ListTags(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the tags", err.Error())
		return
	}
	out := tagsModel{ID: types.StringValue("tags"), Tags: []tagModel{}}
	for _, t := range tags {
		out.Tags = append(out.Tags, tagModel{Tag: types.StringValue(t.Tag), Servers: types.Int64Value(int64(t.Servers))})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &out)...)
}

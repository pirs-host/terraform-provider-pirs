package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/pirs-host/terraform-provider-pirs/internal/client"
)

var (
	_ resource.Resource                   = &firewallResource{}
	_ resource.ResourceWithConfigure      = &firewallResource{}
	_ resource.ResourceWithImportState    = &firewallResource{}
	_ resource.ResourceWithValidateConfig = &firewallResource{}
)

func NewFirewallResource() resource.Resource { return &firewallResource{} }

type firewallResource struct{ client *client.Client }

type ruleModel struct {
	Proto   types.String `tfsdk:"proto"`
	Ports   types.String `tfsdk:"ports"`
	Sources types.List   `tfsdk:"sources"`
	Note    types.String `tfsdk:"note"`
}

type firewallModel struct {
	ServerID        types.String `tfsdk:"server_id"`
	Policy          types.String `tfsdk:"policy"`
	Ping            types.Bool   `tfsdk:"ping"`
	ConfirmSSHClose types.Bool   `tfsdk:"confirm_ssh_close"`
	State           types.String `tfsdk:"state"`
	Rules           []ruleModel  `tfsdk:"rule"`
}

func (r *firewallResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall"
}

var portItem = regexp.MustCompile(`^([0-9]{1,5})(?:-([0-9]{1,5}))?$`)

// canonicalPorts returns the form the API stores ("80,443,8000-8100": no spaces, no duplicates, a range with equal ends as one port) or an error.
func canonicalPorts(raw string) (string, error) {
	items := strings.Split(raw, ",")
	if raw == "" || len(items) > 10 {
		return "", fmt.Errorf("give 1 to 10 ports or ranges")
	}
	seen := map[string]bool{}
	for _, it := range items {
		m := portItem.FindStringSubmatch(it)
		if m == nil {
			return "", fmt.Errorf("%q is not a port or a range like 8000-8100", it)
		}
		lo, _ := strconv.Atoi(m[1])
		hi := lo
		if m[2] != "" {
			hi, _ = strconv.Atoi(m[2])
		}
		if lo < 1 || hi > 65535 || lo > hi {
			return "", fmt.Errorf("%q is out of range 1-65535", it)
		}
		v := strconv.Itoa(lo)
		if lo != hi {
			v = fmt.Sprintf("%d-%d", lo, hi)
		}
		if v != strings.TrimSpace(it) || seen[v] {
			return "", fmt.Errorf("%q is not in the canonical form (no leading zeros, no duplicates)", it)
		}
		seen[v] = true
	}
	return raw, nil
}

func canonicalSource(s string) (string, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil || !p.Addr().Is4() {
			return "", fmt.Errorf("%q is not an IPv4 network", s)
		}
		if p.Bits() == 0 {
			return "", fmt.Errorf("0.0.0.0/0 means everyone: leave `sources` empty instead")
		}
		if p.Masked() != p || p.Bits() == 32 {
			return "", fmt.Errorf("write %q as %q", s, canonSrcForm(p))
		}
		return s, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || !a.Is4() {
		return "", fmt.Errorf("%q is not an IPv4 address", s)
	}
	return s, nil
}

func canonSrcForm(p netip.Prefix) string {
	m := p.Masked()
	if m.Bits() == 32 {
		return m.Addr().String()
	}
	return m.String()
}

type portsValidator struct{}

func (portsValidator) Description(context.Context) string {
	return "ports as `22`, `80,443` or `8000-8100` (no spaces, up to 10 items)"
}
func (v portsValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (v portsValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := canonicalPorts(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid ports", err.Error()+". Use `22`, `80,443` or `8000-8100`.")
	}
}

type sourceValidator struct{}

func (sourceValidator) Description(context.Context) string {
	return "an IPv4 address or a network such as 203.0.113.0/24"
}
func (v sourceValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (v sourceValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := canonicalSource(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid source", err.Error())
	}
}

func (r *firewallResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The inbound firewall of a cloud server: one per server (`server_id`). Only cloud servers on PIRS hosts have one (not «Traffic» VPS, dedicated servers or game containers). " +
			"Destroying the resource sets the policy back to `open`. The firewall applies to the whole server: Terraform replaces the full rule list each time.",
		Attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{Required: true, Description: "The server (`pirs_server.x.id`). A change replaces the resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"policy": schema.StringAttribute{Required: true, Description: "`open`: everything is allowed (rules are kept but not enforced); `allowlist`: only the rules (and ping, if enabled) are let in.",
				Validators: []validator.String{stringvalidator.OneOf("open", "allowlist")}},
			"ping": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Answer ping (ICMP) when the policy is `allowlist`. Default `true`."},
			"confirm_ssh_close": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Set to `true` to allow a rule set that closes SSH (port 22) for everyone or for the address the request comes from. Without it the API refuses with `ssh_closed`. Not stored by the API."},
			"state": schema.StringAttribute{Computed: true, Description: "`applied` once the host has the rules, `pending` while it is being sent (the platform keeps retrying)."},
		},
		Blocks: map[string]schema.Block{
			"rule": schema.ListNestedBlock{
				Description: "Allowed inbound traffic (up to 40 rules). Order is kept. Identical proto, ports and sources are one rule.",
				Validators:  []validator.List{listvalidator.SizeAtMost(40)},
				NestedObject: schema.NestedBlockObject{Attributes: map[string]schema.Attribute{
					"proto": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("tcp"), Description: "`tcp` (default), `udp` or `both`.",
						Validators: []validator.String{stringvalidator.OneOf("tcp", "udp", "both")}},
					"ports": schema.StringAttribute{Required: true, Description: "`22`, `80,443` or `8000-8100`: up to 10 ports or ranges, no spaces.", Validators: []validator.String{portsValidator{}}},
					"sources": schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{})),
						Description: "IPv4 addresses or networks allowed in (up to 10). Empty: from anywhere. Networks must be written in the masked form (`203.0.113.0/24`; a single host as a bare address).",
						Validators:  []validator.List{listvalidator.SizeAtMost(10), listvalidator.ValueStringsAre(sourceValidator{})}},
					"note": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), Description: "A label, up to 40 characters.",
						Validators: []validator.String{stringvalidator.LengthAtMost(40)}},
				}},
			},
		},
	}
}

func (r *firewallResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg firewallModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	seen := map[string]int{}
	for i, rule := range cfg.Rules {
		if rule.Proto.IsUnknown() || rule.Ports.IsUnknown() || rule.Sources.IsUnknown() {
			continue
		}
		proto := rule.Proto.ValueString()
		if rule.Proto.IsNull() {
			proto = "tcp"
		}
		var src []string
		for _, v := range rule.Sources.Elements() {
			src = append(src, v.(types.String).ValueString())
		}
		key := proto + "|" + rule.Ports.ValueString() + "|" + strings.Join(src, ",")
		if j, ok := seen[key]; ok {
			resp.Diagnostics.AddAttributeError(path.Root("rule"), "Duplicate rule", fmt.Sprintf("Rules %d and %d have the same proto, ports and sources; the API merges them, which would make Terraform see a difference. Remove one.", j+1, i+1))
			return
		}
		seen[key] = i
	}
}

func (r *firewallResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func toClientFirewall(m *firewallModel) client.Firewall {
	f := client.Firewall{Policy: m.Policy.ValueString(), Ping: m.Ping.ValueBool(), Rules: []client.FirewallRule{}}
	for _, rule := range m.Rules {
		cr := client.FirewallRule{Proto: rule.Proto.ValueString(), Ports: rule.Ports.ValueString(), Note: rule.Note.ValueString(), Sources: []string{}}
		for _, v := range rule.Sources.Elements() {
			cr.Sources = append(cr.Sources, v.(types.String).ValueString())
		}
		f.Rules = append(f.Rules, cr)
	}
	return f
}

func fillFirewall(m *firewallModel, f *client.Firewall) {
	m.Policy = types.StringValue(f.Policy)
	m.Ping = types.BoolValue(f.Ping)
	m.State = types.StringValue(f.State)
	m.Rules = []ruleModel{}
	for _, cr := range f.Rules {
		vals := []attr.Value{}
		for _, s := range cr.Sources {
			vals = append(vals, types.StringValue(s))
		}
		m.Rules = append(m.Rules, ruleModel{Proto: types.StringValue(cr.Proto), Ports: types.StringValue(cr.Ports),
			Sources: types.ListValueMust(types.StringType, vals), Note: types.StringValue(cr.Note)})
	}
}

func (r *firewallResource) apply(ctx context.Context, m *firewallModel, confirm bool) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	out, err := r.client.SetFirewall(ctx, m.ServerID.ValueString(), toClientFirewall(m), confirm)
	if err != nil {
		return err
	}
	fillFirewall(m, out)
	return nil
}

func (r *firewallResource) notReady(diags interface{ AddError(string, string) }) bool {
	if r.client == nil {
		diags.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return true
	}
	return false
}

func (r *firewallResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if r.notReady(&resp.Diagnostics) {
		return
	}
	var plan firewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &plan, plan.ConfirmSSHClose.ValueBool()); err != nil {
		resp.Diagnostics.AddError("Cannot set the firewall", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.notReady(&resp.Diagnostics) {
		return
	}
	var state firewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	f, err := r.client.GetFirewall(ctx, state.ServerID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // the server is gone, and its firewall with it
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the firewall", err.Error())
		return
	}
	if !f.Available {
		resp.Diagnostics.AddError("The server has no firewall", messageForReason(f.Reason))
		return
	}
	fillFirewall(&state, f)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func messageForReason(reason string) string {
	if reason == "not_cloud" {
		return "Only cloud servers on PIRS hosts have a firewall (not «Traffic» VPS, dedicated servers or game containers)."
	}
	return "The API reports the firewall as unavailable for this server (" + reason + ")."
}

func (r *firewallResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if r.notReady(&resp.Diagnostics) {
		return
	}
	var plan firewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &plan, plan.ConfirmSSHClose.ValueBool()); err != nil {
		resp.Diagnostics.AddError("Cannot set the firewall", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.notReady(&resp.Diagnostics) {
		return
	}
	var state firewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	// back to everything open, as a new server has it (opening never needs confirmation)
	_, err := r.client.SetFirewall(ctx, state.ServerID.ValueString(), client.Firewall{Policy: "open", Ping: true}, true)
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot reset the firewall", err.Error())
	}
}

func (r *firewallResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := strings.TrimSpace(req.ID)
	if id == "" {
		resp.Diagnostics.AddError("Invalid import id", "Use the server id: terraform import pirs_firewall.name <server id>")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("confirm_ssh_close"), false)...)
}

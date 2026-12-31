package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/pirs-host/terraform-provider-pirs/internal/client"
)

var (
	_ resource.Resource                = &serverResource{}
	_ resource.ResourceWithConfigure   = &serverResource{}
	_ resource.ResourceWithImportState = &serverResource{}
)

// pollEvery is the pause between status checks while waiting for a server; tests shorten it.
var pollEvery = 5 * time.Second

func NewServerResource() resource.Resource { return &serverResource{} }

type serverResource struct {
	client    *client.Client
	pollEvery time.Duration
}

type serverModel struct {
	ID               types.String   `tfsdk:"id"`
	Name             types.String   `tfsdk:"name"`
	Plan             types.String   `tfsdk:"plan"`
	Region           types.String   `tfsdk:"region"`
	OS               types.String   `tfsdk:"os"`
	Months           types.Int64    `tfsdk:"months"`
	AutoRenew        types.Bool     `tfsdk:"auto_renew"`
	WaitUntilRunning types.Bool     `tfsdk:"wait_until_running"`
	IP               types.String   `tfsdk:"ip"`
	Status           types.String   `tfsdk:"status"`
	Created          types.String   `tfsdk:"created"`
	PaidUntil        types.String   `tfsdk:"paid_until"`
	Price            types.Int64    `tfsdk:"price"`
	PlanName         types.String   `tfsdk:"plan_name"`
	OSName           types.String   `tfsdk:"os_name"`
	CPU              types.Int64    `tfsdk:"cpu"`
	RAMGB            types.Int64    `tfsdk:"ram_gb"`
	DiskGB           types.Int64    `tfsdk:"disk_gb"`
	Subdomain        types.String   `tfsdk:"subdomain"`
	ProjectID        types.Int64    `tfsdk:"project_id"`
	Tags             types.Set      `tfsdk:"tags"`
	Timeouts         timeouts.Value `tfsdk:"timeouts"`
}

func (r *serverResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

// keepAfterCreate keeps the value from state once the server exists: the order fields (months) matter only at purchase.
type keepAfterCreate struct{}

func (keepAfterCreate) Description(context.Context) string {
	return "Used only when the server is ordered; later changes are ignored."
}
func (m keepAfterCreate) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }
func (keepAfterCreate) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if !req.State.Raw.IsNull() && !req.StateValue.IsNull() {
		resp.PlanValue = req.StateValue
	}
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,24}$`)

func (r *serverResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	useState := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A PIRS server. Ordering pays the first period from the account balance. Changing `plan`, `region` or `os` replaces the server (the API has no resize or in-place reinstall). " +
			"Every SSH key of the account is installed on a new server; create `pirs_ssh_key` resources first and add them to `depends_on`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "Server id.", PlanModifiers: useState},
			"plan": schema.StringAttribute{
				Required: true, Description: "Plan id, for example `start`; see the `pirs_plans` data source.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 16)},
			},
			"region": schema.StringAttribute{
				Optional: true, Computed: true, Description: "Country code, for example `de`, `fr`, `fi`, `nl`, `pl`; see the `pirs_regions` data source. Default: the API picks one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 8)},
			},
			"os": schema.StringAttribute{
				Optional: true, Computed: true, Description: "Operating system key, for example `ubuntu`, `debian`; the keys are in `pirs_plans.systems`. Default: `ubuntu`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 24)},
			},
			"name": schema.StringAttribute{
				Optional: true, Computed: true,
				Description:   "Server name, up to 24 characters of letters, digits, `-`, `_`, `.` (the API drops other characters). Changed in place. Default: `server-N`.",
				PlanModifiers: useState,
				Validators: []validator.String{stringvalidator.RegexMatches(nameRe,
					"must be 1 to 24 characters of letters, digits, '-', '_' or '.' (the PIRS API removes anything else, which would make Terraform see a change forever)")},
			},
			"months": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(1),
				Description:   "Months paid at the order (1, 3 or 12; the plan's `terms`). Used only at creation; later changes are ignored. Extend with `auto_renew` or in the panel.",
				PlanModifiers: []planmodifier.Int64{keepAfterCreate{}},
				Validators:    []validator.Int64{int64validator.Between(1, 36)},
			},
			"auto_renew": schema.BoolAttribute{
				Optional: true, Computed: true, Description: "Renew from the balance when the paid period ends. The API default is `true`.",
			},
			"wait_until_running": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				Description: "Wait until the status is `run` before finishing the creation (bounded by `timeouts.create`). Default `true`.",
			},
			"project_id": schema.Int64Attribute{
				Optional: true, Description: "Id of a `pirs_project` the server belongs to. Changed in place; remove the argument to take the server out of its project.",
				Validators: []validator.Int64{int64validator.AtLeast(1)},
			},
			"tags": schema.SetAttribute{
				Optional: true, ElementType: types.StringType,
				Description: "Free-form tags, up to 10, changed in place. Each tag is kept as the API stores it: lower case, letters, digits and `_ . : / -`, up to 32 characters, not starting or ending with `.:/-_`. `tags = []` removes all.",
				Validators:  []validator.Set{setvalidator.SizeAtMost(10), setvalidator.ValueStringsAre(tagValidator{})},
			},
			"ip":         schema.StringAttribute{Computed: true, Description: "Public IPv4 address."},
			"status":     schema.StringAttribute{Computed: true, Description: "`create`, `run`, `off`, `reboot`, `install`, `suspended` and so on."},
			"created":    schema.StringAttribute{Computed: true, Description: "Creation time.", PlanModifiers: useState},
			"paid_until": schema.StringAttribute{Computed: true, Description: "The end of the paid period."},
			"price":      schema.Int64Attribute{Computed: true, Description: "Price per month in the account's units (rubles, or cents for a US dollar account)."},
			"plan_name":  schema.StringAttribute{Computed: true, Description: "Human name of the plan.", PlanModifiers: useState},
			"os_name":    schema.StringAttribute{Computed: true, Description: "Human name of the system."},
			"cpu":        schema.Int64Attribute{Computed: true, Description: "vCPU count.", PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"ram_gb":     schema.Int64Attribute{Computed: true, Description: "Memory in GB.", PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"disk_gb":    schema.Int64Attribute{Computed: true, Description: "Disk in GB.", PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"subdomain":  schema.StringAttribute{Computed: true, Description: "The free pirs.dev name of the server, when it has one."},
			"timeouts":   timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *serverResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
	r.pollEvery = pollEvery
}

func (r *serverResource) ready(diags interface{ AddError(string, string) }) bool {
	if r.client == nil {
		diags.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return false
	}
	return true
}

func fillServer(m *serverModel, s *client.Server) {
	m.ID = types.StringValue(s.ID)
	m.Name = types.StringValue(s.Name)
	m.Plan = types.StringValue(s.Plan)
	m.Region = types.StringValue(s.Region)
	m.OS = types.StringValue(s.OS)
	m.AutoRenew = types.BoolValue(s.AutoRenew)
	m.IP = types.StringValue(s.IP)
	m.Status = types.StringValue(s.Status)
	m.Created = types.StringValue(s.Created)
	m.PaidUntil = types.StringValue(s.PaidUntil)
	m.Price = types.Int64Value(int64(s.Price))
	m.PlanName = types.StringValue(s.PlanName)
	m.OSName = types.StringValue(s.OSName)
	m.CPU = types.Int64Value(int64(s.CPU))
	m.RAMGB = types.Int64Value(int64(s.RAM))
	m.DiskGB = types.Int64Value(int64(s.Disk))
	if s.Subdomain != nil {
		m.Subdomain = types.StringValue(*s.Subdomain)
	} else {
		m.Subdomain = types.StringNull()
	}
	if s.Project != nil {
		m.ProjectID = types.Int64Value(s.Project.ID)
	} else {
		m.ProjectID = types.Int64Null()
	}
	// no tags and an unset argument stay null; an explicit empty set stays an empty set
	if len(s.Tags) == 0 && (m.Tags.IsNull() || m.Tags.IsUnknown()) {
		m.Tags = types.SetNull(types.StringType)
	} else {
		vals := make([]attr.Value, 0, len(s.Tags))
		for _, t := range s.Tags {
			vals = append(vals, types.StringValue(t))
		}
		m.Tags = types.SetValueMust(types.StringType, vals)
	}
}

func tagsOf(set types.Set) []string {
	out := []string{}
	for _, v := range set.Elements() {
		if sv, ok := v.(types.String); ok {
			out = append(out, sv.ValueString())
		}
	}
	sort.Strings(out)
	return out
}

var tagRe = regexp.MustCompile(`^[\p{L}\p{N}_.:/-]+$`)

// tagValidator accepts only tags the API keeps unchanged, so Terraform never sees a difference after apply.
type tagValidator struct{}

func (tagValidator) Description(context.Context) string {
	return "a tag as the API stores it: lower case, no spaces, letters, digits and _ . : / -, up to 32 characters"
}
func (v tagValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (v tagValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	t := req.ConfigValue.ValueString()
	if t != strings.ToLower(t) || len([]rune(t)) > 32 || !tagRe.MatchString(t) || strings.Trim(t, ".:/-_") != t {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid tag", fmt.Sprintf("%q is not stored as written by PIRS: use %s (the API would change it and Terraform would see a difference forever).", t, v.Description(ctx)))
	}
}

func (r *serverResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !r.ready(&resp.Diagnostics) {
		return
	}
	var plan serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	wait, diags := plan.Timeouts.Create(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	order := client.OrderRequest{Plan: plan.Plan.ValueString(), Months: int(plan.Months.ValueInt64())}
	if !plan.OS.IsUnknown() && !plan.OS.IsNull() {
		order.OS = plan.OS.ValueString()
	}
	if !plan.Region.IsUnknown() && !plan.Region.IsNull() {
		order.Region = plan.Region.ValueString()
	}
	if !plan.Name.IsUnknown() && !plan.Name.IsNull() {
		order.Name = plan.Name.ValueString()
	}
	if !plan.ProjectID.IsNull() && !plan.ProjectID.IsUnknown() {
		v := plan.ProjectID.ValueInt64()
		order.ProjectID = &v
	}
	if !plan.Tags.IsNull() && !plan.Tags.IsUnknown() {
		order.Tags = tagsOf(plan.Tags)
	}
	// One key per create call: if the answer is lost and the call is repeated, the API returns the same server instead of charging twice.
	s, err := r.client.CreateServer(ctx, order, "tf-"+uuid.NewString())
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the server", err.Error())
		return
	}
	fillServer(&plan, s)
	// Save the server at once: if the wait below fails or times out, Terraform keeps it (tainted) instead of losing a paid server.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var cfgAuto types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("auto_renew"), &cfgAuto)...)
	if !cfgAuto.IsNull() && !cfgAuto.IsUnknown() && cfgAuto.ValueBool() != s.AutoRenew {
		v := cfgAuto.ValueBool()
		if s, err = r.client.PatchServer(ctx, s.ID, client.ServerPatch{AutoRenew: &v}); err != nil {
			resp.Diagnostics.AddError("Server created, but auto_renew was not set", fmt.Sprintf("The server %s exists and is saved in the state. %s", plan.ID.ValueString(), err))
			return
		}
		fillServer(&plan, s)
	}
	if plan.WaitUntilRunning.ValueBool() {
		s, err = r.waitRunning(ctx, s.ID)
		if s != nil {
			fillServer(&plan, s)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		if err != nil {
			resp.Diagnostics.AddError("Server created, but it did not become ready",
				fmt.Sprintf("Server %s was ordered and paid and is saved in the state (marked tainted). %s", plan.ID.ValueString(), err))
		}
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// busy statuses of the API: the server is moving towards `run`.
var busyStatus = map[string]bool{"create": true, "install": true, "reboot": true, "starting": true, "stopping": true, "resize": true, "restore": true}

func (r *serverResource) waitRunning(ctx context.Context, id string) (*client.Server, error) {
	var last *client.Server
	for {
		s, err := r.client.GetServer(ctx, id)
		if err == nil {
			last = s
			switch {
			case s.Status == "run":
				return s, nil
			case s.Status == "suspended":
				reason := ""
				if s.SuspendReason != nil {
					reason = " (" + *s.SuspendReason + ")"
				}
				return s, fmt.Errorf("the server was suspended%s; contact PIRS support", reason)
			case !busyStatus[s.Status]:
				return s, fmt.Errorf("the server status is %q instead of \"run\": the provisioning most likely failed; PIRS support is told by the platform, see the panel", s.Status)
			}
		} else if client.IsNotFound(err) || ctx.Err() == nil && !isTransient(err) {
			return last, err
		}
		select {
		case <-ctx.Done():
			status := "unknown"
			if last != nil {
				status = last.Status
			}
			return last, fmt.Errorf("timed out waiting for status \"run\" (last status %q); raise timeouts.create or check the panel", status)
		case <-time.After(r.pollEvery):
		}
	}
}

func isTransient(err error) bool {
	var ae *client.APIError
	if asAPI(err, &ae) {
		return ae.Status == 429 || ae.Status >= 500
	}
	return true // network errors: keep trying until the timeout
}

func (r *serverResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !r.ready(&resp.Diagnostics) {
		return
	}
	var state serverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.GetServer(ctx, state.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // deleted outside Terraform
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the server", err.Error())
		return
	}
	fillServer(&state, s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *serverResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !r.ready(&resp.Diagnostics) {
		return
	}
	var plan, state serverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	to, diags := plan.Timeouts.Update(ctx, 5*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	var patch client.ServerPatch
	changed := false
	if !plan.Name.IsUnknown() && !plan.Name.Equal(state.Name) {
		v := plan.Name.ValueString()
		patch.Name, changed = &v, true
	}
	if !plan.AutoRenew.IsUnknown() && !plan.AutoRenew.Equal(state.AutoRenew) {
		v := plan.AutoRenew.ValueBool()
		patch.AutoRenew, changed = &v, true
	}
	if !plan.ProjectID.Equal(state.ProjectID) {
		v := int64(0) // 0 takes the server out of its project
		if !plan.ProjectID.IsNull() {
			v = plan.ProjectID.ValueInt64()
		}
		patch.ProjectID, changed = &v, true
	}
	if !plan.Tags.Equal(state.Tags) {
		t := []string{}
		if !plan.Tags.IsNull() {
			t = tagsOf(plan.Tags)
		}
		patch.Tags, changed = &t, true
	}
	if changed {
		s, err := r.client.PatchServer(ctx, state.ID.ValueString(), patch)
		if err != nil {
			resp.Diagnostics.AddError("Cannot update the server", err.Error())
			return
		}
		fillServer(&plan, s)
	} else {
		s, err := r.client.GetServer(ctx, state.ID.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Cannot read the server", err.Error())
			return
		}
		fillServer(&plan, s)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !r.ready(&resp.Diagnostics) {
		return
	}
	var state serverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	to, diags := state.Timeouts.Delete(ctx, 5*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	if err := r.deleteAndVerify(ctx, state.ID.ValueString()); err != nil {
		hint := ""
		if client.ErrorCode(err) == "suspended" {
			hint = " A server stopped for abuse can be removed only by PIRS staff."
		}
		resp.Diagnostics.AddError("Cannot delete the server", err.Error()+hint)
	}
}

// deleteAndVerify removes the server and checks that it is gone. The API answers ok to a delete of a server that is
// still being created, and then the creation finishes and the server is back (and keeps being billed): so a server
// in a busy status is waited for first, and after the delete the id is read again.
func (r *serverResource) deleteAndVerify(ctx context.Context, id string) error {
	for attempt := 0; attempt < 5; attempt++ {
		for {
			s, err := r.client.GetServer(ctx, id)
			if client.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if s.Status != "create" {
				break
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("timed out waiting for the server %s to finish creating before it can be deleted; run destroy again", id)
			case <-time.After(r.pollEvery):
			}
		}
		if err := r.client.DeleteServer(ctx, id); err != nil && !client.IsNotFound(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.pollEvery):
		}
		if _, err := r.client.GetServer(ctx, id); client.IsNotFound(err) {
			return nil
		}
	}
	return fmt.Errorf("the server %s is still there after several delete requests; check the panel", id)
}

func (r *serverResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := strings.TrimSpace(req.ID)
	if id == "" {
		resp.Diagnostics.AddError("Invalid import id", "Use the server id: terraform import pirs_server.name <server id>")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	// imported servers have no order settings: take the defaults so the next plan shows no change
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("months"), int64(1))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("wait_until_running"), true)...)
}

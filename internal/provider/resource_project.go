package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/pirs-host/terraform-provider-pirs/internal/client"
)

var (
	_ resource.Resource                = &projectResource{}
	_ resource.ResourceWithConfigure   = &projectResource{}
	_ resource.ResourceWithImportState = &projectResource{}
)

func NewProjectResource() resource.Resource { return &projectResource{} }

type projectResource struct{ client *client.Client }

type projectModel struct {
	ID      types.String `tfsdk:"id"`
	Name    types.String `tfsdk:"name"`
	Color   types.String `tfsdk:"color"`
	Created types.String `tfsdk:"created"`
}

var projectColors = []string{"blue", "green", "orange", "purple", "pink", "teal", "yellow", "gray"}

func (r *projectResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

// plainName accepts a project name the API keeps as written (single spaces, no edges, printable).
type plainName struct{}

func (plainName) Description(context.Context) string {
	return "1 to 40 printable characters, single spaces, no space at the start or the end"
}
func (v plainName) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (v plainName) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	n := req.ConfigValue.ValueString()
	bad := strings.Join(strings.Fields(n), " ") != n || len([]rune(n)) > 40 || n == ""
	for _, ch := range n {
		if ch < 32 || ch == 127 {
			bad = true
		}
	}
	if bad {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid project name", fmt.Sprintf("%q: use %s (the API would change anything else and Terraform would see a difference forever).", n, v.Description(ctx)))
	}
}

func (r *projectResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A project groups servers (`pirs_server.project_id`). Deleting a project leaves its servers without a project. Names are unique per account, compared without case.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, Description: "Project id (a number); use `tonumber(pirs_project.x.id)` for `project_id`.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, Description: "Name, changed in place.", Validators: []validator.String{plainName{}}},
			"color": schema.StringAttribute{Optional: true, Description: "One of: " + strings.Join(projectColors, ", ") + ". Remove the argument to clear the colour.",
				Validators: []validator.String{stringvalidator.OneOf(projectColors...)}},
			"created": schema.StringAttribute{Computed: true, Description: "Creation time.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *projectResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func fillProject(m *projectModel, p *client.Project) {
	m.ID = types.StringValue(strconv.FormatInt(p.ID, 10))
	m.Name = types.StringValue(p.Name)
	if p.Color != nil && *p.Color != "" {
		m.Color = types.StringValue(*p.Color)
	} else {
		m.Color = types.StringNull()
	}
	m.Created = types.StringValue(p.Created)
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	var plan projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	p, err := r.client.CreateProject(ctx, plan.Name.ValueString(), plan.Color.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the project", err.Error())
		return
	}
	fillProject(&plan, p)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	list, err := r.client.ListProjects(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the projects", err.Error())
		return
	}
	for i := range list {
		if strconv.FormatInt(list[i].ID, 10) == state.ID.ValueString() {
			fillProject(&state, &list[i])
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	var plan, state projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, _ := strconv.ParseInt(state.ID.ValueString(), 10, 64)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	p, err := r.client.PatchProject(ctx, id, plan.Name.ValueString(), plan.Color.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Cannot update the project", err.Error())
		return
	}
	fillProject(&plan, p)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	id, err := strconv.ParseInt(state.ID.ValueString(), 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid project id in the state", state.ID.ValueString())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := r.client.DeleteProject(ctx, id); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot delete the project", err.Error())
	}
}

func (r *projectResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := strconv.ParseInt(strings.TrimSpace(req.ID), 10, 64); err != nil {
		resp.Diagnostics.AddError("Invalid import id", "Use the numeric project id: terraform import pirs_project.name <id>")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), strings.TrimSpace(req.ID))...)
}

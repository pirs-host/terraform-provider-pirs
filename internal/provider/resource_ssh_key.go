package provider

import (
	"context"
	"fmt"
	"regexp"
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
	_ resource.Resource                = &sshKeyResource{}
	_ resource.ResourceWithConfigure   = &sshKeyResource{}
	_ resource.ResourceWithImportState = &sshKeyResource{}
)

func NewSSHKeyResource() resource.Resource { return &sshKeyResource{} }

type sshKeyResource struct{ client *client.Client }

type sshKeyModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	PublicKey   types.String `tfsdk:"public_key"`
	Fingerprint types.String `tfsdk:"fingerprint"`
	Created     types.String `tfsdk:"created"`
}

var keyRe = regexp.MustCompile(`^(ssh-(rsa|ed25519|dss)|ecdsa-sha2-nistp(256|384|521)) [A-Za-z0-9+/=]+( .*)?$`)

func (r *sshKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_key"
}

func (r *sshKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "An SSH public key of the PIRS account. The account's keys are installed on every server created or reinstalled afterwards. " +
			"There is no per-server choice: add `depends_on = [pirs_ssh_key.x]` to servers that need the key at creation.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "Key id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required: true, Description: "Label, up to 40 characters. The API cannot rename a key, so a change replaces it.",
				PlanModifiers: replace, Validators: []validator.String{stringvalidator.LengthBetween(1, 40)},
			},
			"public_key": schema.StringAttribute{
				Required: true, Description: "One line: type, key and an optional comment (the content of `id_ed25519.pub`). A change replaces the key.",
				PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.RegexMatches(keyRe,
					"must be one OpenSSH public key line, such as \"ssh-ed25519 AAAA... comment\" (the content of a .pub file, not the private key)")},
			},
			"fingerprint": schema.StringAttribute{Computed: true, Description: "SHA256 fingerprint.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"created":     schema.StringAttribute{Computed: true, Description: "Creation time.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *sshKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func sshAPIError(err error) string {
	if client.IsNotFound(err) && client.ErrorCode(err) == "" {
		return err.Error() + " The PIRS API v1 does not offer SSH key endpoints on this server; add the key in the panel (Settings, SSH keys) until it does."
	}
	return err.Error()
}

func (r *sshKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	k, err := r.client.CreateSSHKey(ctx, plan.Name.ValueString(), strings.Join(strings.Fields(plan.PublicKey.ValueString()), " "))
	if err != nil {
		resp.Diagnostics.AddError("Cannot create the SSH key", sshAPIError(err))
		return
	}
	plan.ID = types.StringValue(strconv.FormatInt(k.ID, 10))
	plan.Fingerprint = types.StringValue(k.Fingerprint)
	plan.Created = types.StringValue(k.Created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sshKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	keys, err := r.client.ListSSHKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the SSH keys", sshAPIError(err))
		return
	}
	for _, k := range keys {
		if strconv.FormatInt(k.ID, 10) == state.ID.ValueString() {
			state.Name = types.StringValue(k.Name)
			state.Fingerprint = types.StringValue(k.Fingerprint)
			state.Created = types.StringValue(k.Created)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *sshKeyResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "Every argument of pirs_ssh_key forces replacement; this is a bug of the provider.")
}

func (r *sshKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError("Provider not configured", "The pirs provider is not configured; check the provider block and PIRS_API_KEY.")
		return
	}
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := strconv.ParseInt(state.ID.ValueString(), 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid key id in the state", fmt.Sprintf("%q is not a number", state.ID.ValueString()))
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := r.client.DeleteSSHKey(ctx, id); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot delete the SSH key", sshAPIError(err))
	}
}

func (r *sshKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := strconv.ParseInt(strings.TrimSpace(req.ID), 10, 64); err != nil {
		resp.Diagnostics.AddError("Invalid import id", "Use the numeric key id: terraform import pirs_ssh_key.name <id>. The public key is not returned by the API: set it in the configuration and expect a replace once if it differs.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), strings.TrimSpace(req.ID))...)
}

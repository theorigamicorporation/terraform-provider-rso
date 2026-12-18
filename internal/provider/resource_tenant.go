// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// tenantPollInterval is the pause between two looks at an organisation that
// is being set up.
var tenantPollInterval = 3 * time.Second

const defaultTenantTimeout = "10m"

// codeTenantDeleteIncomplete is a deletion that stopped half way; asking
// again carries on.
const codeTenantDeleteIncomplete = "TENANT_DELETE_INCOMPLETE"

type tenantResource struct{ api *platform.Client }

type tenantModel struct {
	ID      types.String `tfsdk:"id"`
	Name    types.String `tfsdk:"name"`
	Region  types.String `tfsdk:"region"`
	Timeout types.String `tfsdk:"timeout"`
	Status  types.String `tfsdk:"status"`
}

func NewTenantResource() resource.Resource { return &tenantResource{} }

func (r *tenantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tenant"
}

func (r *tenantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An organisation (a tenant; the console also calls it a cloud project). Whoever the provider signs in as becomes its administrator. " +
			"The platform sets an organisation up in the background; the resource waits until it is ready, for at most `timeout`.\n\n" +
			"This is the one resource that needs no `tenant` in the provider. To create things inside the new organisation in the same configuration, " +
			"add a provider alias whose `tenant` is this resource's `id` and give it to those resources with `provider = rso.<alias>`, as in the example.\n\n" +
			"**What to know before using it:**\n\n" +
			"- **Names are not unique.** The `id` identifies an organisation. Applying the same configuration from an empty state creates another organisation of the same name.\n" +
			"- **Nothing can be changed in place.** The platform cannot rename an organisation or move it to another region, so a new `name` or `region` plans a replacement: " +
			"a new organisation with a new `id`, and the deletion of the old one, which is refused while it holds anything (see below). " +
			"Destroy what is inside it first.\n" +
			"- **A provider alias configured with the `id`.** While the organisation does not exist yet, Terraform configures that alias with an unknown tenant. " +
			"The provider accepts this, so the first `plan` and `apply` work: the resources under the alias are planned without a call and created after the organisation is ready. " +
			"Anything that has to be read before then cannot be: a data source under the alias, or a resource under it that is already in the state while the organisation is being replaced, " +
			"fails with \"Tenant not known yet\". For a new organisation, create it first (`terraform apply -target=rso_tenant.<name>`); before replacing one, destroy what is inside it.\n" +
			"- **Sign in with a service account.** An access token lists the organisations its bearer belonged to when it was issued, " +
			"so the token that creates an organisation cannot act in it. With a service account the provider signs in again where needed. " +
			"A ready `access_token` (`RSO_ACCESS_TOKEN`) cannot be renewed: the organisation is created, with a warning, " +
			"and everything inside it, and its deletion, fails with an authentication error until the provider is given a token issued afterwards.\n" +
			"- **Destroy is refused while the organisation holds anything.** The platform never deletes a customer's resources: " +
			"instances, apps, databases, buckets, registries, queues, volumes, secrets, domains, service accounts made in it, other members and so on " +
			"have to go first, including those this configuration does not manage. The error lists what is in the way.\n" +
			"- **Deleting organisations is switched off on a platform unless its operator enables it.** Where it is off, destroy fails and changes nothing; " +
			"remove the resource from the state with `terraform state rm` to keep the organisation, or ask the operator.\n" +
			"- **An organisation that is gone, or that the provider's account is no longer a member of, is dropped from the state** at the next plan, which then plans a new one.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The organisation's id: what the provider's `tenant` argument and `RSO_TENANT` take."},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the organisation, 3 to 50 characters. It does not have to be unique. Changing it creates a new organisation.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"region": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Region the organisation is created in, such as `" + platform.RegionBGCentral1 + "` or `" + platform.RegionEUWest1 + "`. " +
					"Defaults to the platform's default region. Changing it creates a new organisation.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"timeout": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(defaultTenantTimeout),
				MarkdownDescription: "How long to wait for the organisation to be set up after it is created, as a duration such as `90s`, `10m` or `1h`. Default `10m`. " +
					"An organisation is usually ready within a minute or two.",
			},
			"status": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "`READY`, `SETTING_UP`, `FAILED` (a part of the setup failed) or `NOT_SET_UP` (parts are missing and nothing is making them)."},
		},
	}
}

func (r *tenantResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = accountClient(req.ProviderData, &resp.Diagnostics)
}

func (r *tenantResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg tenantModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if !cfg.Name.IsNull() && !cfg.Name.IsUnknown() {
		name := cfg.Name.ValueString()
		if n := utf8.RuneCountInString(name); n < 3 || n > 50 || strings.TrimSpace(name) != name {
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid name",
				fmt.Sprintf("%q must be 3 to 50 characters long, without a space at either end.", name))
		}
	}
	if !cfg.Timeout.IsNull() && !cfg.Timeout.IsUnknown() {
		if d, err := time.ParseDuration(cfg.Timeout.ValueString()); err != nil || d <= 0 {
			resp.Diagnostics.AddAttributeError(path.Root("timeout"), "Invalid timeout",
				fmt.Sprintf("%q is not a duration. Write it like 90s, 10m or 1h.", cfg.Timeout.ValueString()))
		}
	}
}

func (m *tenantModel) set(status *platform.TenantStatus) {
	m.ID = types.StringValue(status.ID)
	m.Name = types.StringValue(status.Name)
	m.Region = types.StringValue(status.Region)
	m.Status = types.StringValue(string(status.State))
}

// tenantSetupProblem says what the platform reported about a setup that did
// not finish: its message, and the parts that failed.
func tenantSetupProblem(status platform.TenantStatus) string {
	text := status.Message
	if text == "" {
		text = "the platform gave no reason"
	}
	for _, part := range status.Parts {
		if part.Error != "" && !strings.Contains(text, part.Error) {
			text += fmt.Sprintf("\n  - %s: %s", part.Part, part.Error)
		}
	}
	return text
}

func (r *tenantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan tenantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, err := time.ParseDuration(plan.Timeout.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("timeout"), "Invalid timeout", err.Error())
		return
	}
	created, err := r.api.CreateTenant(ctx, plan.Name.ValueString(), plan.Region.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "create the organisation", err)
		return
	}
	// The organisation exists from here on. It goes into the state before
	// the wait, so that a setup that fails or takes too long leaves a
	// resource Terraform knows about (tainted) and not an organisation
	// nobody tracks.
	plan.ID = types.StringValue(created.ID)
	plan.Name = types.StringValue(created.Name)
	plan.Region = types.StringValue(created.Region)
	plan.Status = types.StringValue(string(platform.TenantSettingUp))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	status, err := r.api.WaitForTenant(ctx, created.ID, platform.WaitOptions{Interval: tenantPollInterval, Timeout: timeout})
	if status != nil {
		plan.set(status)
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
	const kept = "The organisation exists and is in the state, marked as tainted: the next apply replaces it, which deletes this one " +
		"(where the platform allows deleting organisations). To keep it instead, run terraform untaint once it is ready."
	var notReady *platform.TenantNotReadyError
	switch {
	case errors.As(err, &notReady):
		resp.Diagnostics.AddError("Organisation not set up", fmt.Sprintf(
			"The organisation %s (%s) was created, but its setup ended in the state %s: %s\n\n%s",
			created.Name, created.ID, notReady.Status.State, tenantSetupProblem(notReady.Status), kept))
	case err != nil && status != nil:
		resp.Diagnostics.AddError("Organisation not ready yet", fmt.Sprintf(
			"The organisation %s (%s) was created, but the wait for its setup ended after at most %s: %s\n\n%s Raise timeout if the platform is slow.",
			created.Name, created.ID, timeout, err, kept))
	case err != nil:
		apiError(&resp.Diagnostics, "wait for the organisation "+created.ID, err)
	case !status.Selectable:
		resp.Diagnostics.AddWarning("The access token cannot act in the new organisation", fmt.Sprintf(
			"The organisation %s (%s) is ready, but the access token the provider holds was issued before it existed and does not list it, "+
				"and the provider could not get another one (a ready access_token cannot be renewed). "+
				"Creating anything in the organisation, and deleting it, will fail with an authentication error until the provider is given a token issued now. "+
				"Sign in with a service account to avoid this.", created.Name, created.ID))
	}
}

func (r *tenantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state tenantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	status, err := r.api.TenantStatus(ctx, state.ID.ValueString())
	if platform.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the organisation", err)
		return
	}
	if state.Timeout.IsNull() || state.Timeout.IsUnknown() {
		state.Timeout = types.StringValue(defaultTenantTimeout) // after import
	}
	state.set(status)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update only takes a new timeout into the state; everything else forces
// replacement.
func (r *tenantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state tenantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Timeout = plan.Timeout
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *tenantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state tenantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, name := state.ID.ValueString(), state.Name.ValueString()
	err := r.api.DeleteTenant(ctx, id, name)
	// A token from before the organisation existed cannot act in it; one
	// from a new sign-in can.
	if platform.IsUnauthenticated(err) && r.api.RenewToken(ctx) == nil {
		err = r.api.DeleteTenant(ctx, id, name)
	}
	if err == nil || platform.IsNotFound(err) {
		return
	}
	// The answer may have been lost on the way while the deletion went through.
	if _, statusErr := r.api.TenantStatus(ctx, id); platform.IsNotFound(statusErr) {
		return
	}
	tenantDeleteError(&resp.Diagnostics, name, id, err)
}

// tenantDeleteError explains a refused deletion. The platform refuses for
// reasons a configuration cannot fix by trying again, so each has its own
// diagnostic.
func tenantDeleteError(diags *diag.Diagnostics, name, id string, err error) {
	blockers := platform.TenantBlockers(err)
	switch {
	case platform.HasCode(err, platform.CodeNotConfigured):
		diags.AddError("Deleting organisations is switched off on this platform", fmt.Sprintf(
			"Could not delete the organisation %s (%s): %s\n\n"+
				"The platform this provider is configured for does not allow deleting organisations (it is off unless the operator enables it). Nothing was changed. "+
				"To keep the organisation and stop managing it here, remove it from the state: terraform state rm <address of this rso_tenant>. "+
				"To have it deleted, ask the platform's operator.", name, id, err))
	case platform.HasCode(err, codeTenantDeleteIncomplete):
		diags.AddError("Organisation only partly deleted", fmt.Sprintf(
			"The deletion of the organisation %s (%s) stopped half way: %s\n\n"+
				"Run the destroy again: the platform carries on from where it stopped. The organisation stays in the state until it is gone.", name, id, err))
	case len(blockers) > 0 || platform.IsConflict(err):
		detail := fmt.Sprintf("Could not delete the organisation %s (%s): it still holds resources, or the platform could not check that it does not.\n", name, id)
		for _, blocker := range blockers {
			detail += "\n  - " + tenantBlockerLine(blocker)
		}
		if len(blockers) == 0 {
			detail += "\n  " + err.Error()
		}
		detail += "\n\nThe platform never deletes what an organisation holds, and neither does this provider: nothing was removed. " +
			"Destroy or delete these first, including the ones this configuration does not manage (made in the console, by another configuration or by hand), then run the destroy again."
		diags.AddError("Organisation still holds resources", detail)
	case platform.IsUnauthenticated(err):
		diags.AddError("The access token cannot act in the organisation", fmt.Sprintf(
			"Could not delete the organisation %s (%s): %s\n\n"+
				"An access token lists the organisations its bearer belonged to when it was issued. The token the provider holds does not list this one "+
				"(it was issued before the organisation was created, or its bearer is not a member), and the provider could not get another: a ready access_token cannot be renewed. "+
				"Give the provider a token issued now, or sign in with a service account, and run the destroy again.", name, id, err))
	default:
		apiError(diags, "delete the organisation "+id, err)
	}
}

// tenantBlockerLine is one kind of thing in the way: the kind, how many and
// which.
func tenantBlockerLine(blocker platform.TenantBlocker) string {
	line := blocker.Kind
	if blocker.Count != nil {
		line += fmt.Sprintf(" (%d)", *blocker.Count)
	} else {
		line += " (could not be counted)"
	}
	switch {
	case len(blocker.Names) > 0:
		line += ": " + strings.Join(blocker.Names, ", ")
		if blocker.Count != nil && *blocker.Count > len(blocker.Names) {
			line += ", ..."
		}
	case blocker.Message != "":
		line += ": " + blocker.Message
	}
	return line
}

func (r *tenantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

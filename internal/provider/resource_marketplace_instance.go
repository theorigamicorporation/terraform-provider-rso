// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// marketplacePollInterval is how often an instance that is being installed is
// looked at.
var marketplacePollInterval = 5 * time.Second

const defaultMarketplaceTimeout = "20m"

// marketplaceSlug is the form of the first part of an instance's address.
var marketplaceSlug = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{1,30})[a-z0-9]$`)

type marketplaceInstanceResource struct{ api *platform.Client }

type marketplaceInstanceModel struct {
	ID            types.String `tfsdk:"id"`
	App           types.String `tfsdk:"app"`
	Plan          types.String `tfsdk:"plan"`
	AdminEmail    types.String `tfsdk:"admin_email"`
	Slug          types.String `tfsdk:"slug"`
	CustomDomains types.Set    `tfsdk:"custom_domains"`
	URL           types.String `tfsdk:"url"`
	Version       types.String `tfsdk:"version"`
	State         types.String `tfsdk:"state"`
	Timeout       types.String `tfsdk:"timeout"`
}

func NewMarketplaceInstanceResource() resource.Resource { return &marketplaceInstanceResource{} }

func (r *marketplaceInstanceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_marketplace_instance"
}

func (r *marketplaceInstanceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An app of the marketplace, run and updated by the platform. `rso marketplace apps` and the console list the apps with their plans.\n\n" +
			"Creating it waits until the app is up. `plan` and `custom_domains` change in place. " +
			"Destroying it stops the app for good. No backup is taken; its data is kept for a time, in which `rso marketplace restore` brings it back, and is then deleted. " +
			"Its `slug` may stay taken for as long, so a replacement needs another one.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Id of the instance."},
			"app": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Id of the app. Changing it creates a new instance."},
			"plan": schema.StringAttribute{Required: true,
				MarkdownDescription: "Id of the plan. A plan with less storage than the instance uses is refused."},
			"admin_email": schema.StringAttribute{Required: true,
				MarkdownDescription: "Address that gets a link to set the administrator's password. It is used when the app is installed; changing it later changes nothing in the app."},
			"slug": schema.StringAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "First part of the address: 3 to 32 lower-case letters, digits and hyphens. Left out, the platform chooses one. " +
					"Changing it creates a new, empty instance."},
			"custom_domains": schema.SetAttribute{Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Hosts of your own the app answers at too, each at or below a verified `rso_domain`. Left out, hosts attached in the console are left alone; `[]` detaches them."},
			"url":     schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Address of the app."},
			"version": schema.StringAttribute{Computed: true, MarkdownDescription: "Version of the app; the platform updates it."},
			"state":   schema.StringAttribute{Computed: true, MarkdownDescription: "`ACTIVE` once it is up; also `PROVISIONING`, `SUSPENDED` or `FAILED`."},
			"timeout": timeoutAttribute(defaultMarketplaceTimeout, "the installation"),
		},
	}
}

func (r *marketplaceInstanceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *marketplaceInstanceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg marketplaceInstanceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(cfg.Slug) && !marketplaceSlug.MatchString(cfg.Slug.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("slug"), "Invalid slug", "slug is 3 to 32 lower-case letters, digits and hyphens, without a hyphen at either end.")
	}
	checkTimeout(&resp.Diagnostics, cfg.Timeout)
}

// set takes over what the platform reports, except the arguments that are not
// read back.
func (m *marketplaceInstanceModel) set(a *platform.MarketplaceInstance) {
	m.ID, m.App, m.Plan = types.StringValue(a.ID), types.StringValue(a.App), types.StringValue(a.Plan)
	m.Slug, m.URL = types.StringValue(a.Slug), types.StringValue(a.URL)
	m.Version, m.State = types.StringValue(a.Version), types.StringValue(a.State)
}

// domains attaches and detaches hosts until the instance has those of m. It
// does nothing unless the configuration names them, or did in before.
func (r *marketplaceInstanceResource) domains(ctx context.Context, diags *diag.Diagnostics, m *marketplaceInstanceModel, before types.Set, attached []string) {
	if m.CustomDomains.IsNull() && before.IsNull() {
		return
	}
	wanted := []string{}
	if known(m.CustomDomains) {
		diags.Append(m.CustomDomains.ElementsAs(ctx, &wanted, false)...)
	}
	id := m.ID.ValueString()
	for _, host := range attached {
		if !slices.Contains(wanted, host) {
			if _, err := r.api.DetachMarketplaceDomain(ctx, id, host); err != nil && !isGone(err) {
				apiError(diags, "detach "+host+" from the app", err)
			}
		}
	}
	for _, host := range wanted {
		if !slices.Contains(attached, host) {
			if _, err := r.api.AttachMarketplaceDomain(ctx, id, host); err != nil {
				apiError(diags, "attach "+host+" to the app", err)
			}
		}
	}
}

func (r *marketplaceInstanceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan marketplaceInstanceModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	if diags.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeout, defaultMarketplaceTimeout)
	defer cancel()
	installed, err := r.api.InstallMarketplaceApp(ctx, platform.MarketplaceInstallInput{
		App: plan.App.ValueString(), Plan: plan.Plan.ValueString(), AdminEmail: plan.AdminEmail.ValueString(), Slug: plan.Slug.ValueString(),
	})
	if err != nil {
		apiError(diags, "install the app", err)
		return
	}
	// It exists from here on: a wait that takes too long does not lose it.
	plan.set(installed)
	diags.Append(resp.State.Set(ctx, &plan)...)
	id := installed.ID
	err = waitUntil(ctx, marketplacePollInterval, func(ctx context.Context) (bool, error) {
		now, err := r.api.GetMarketplaceInstance(ctx, id)
		if err != nil {
			return false, err
		}
		installed = now
		if now.State == platform.MarketplaceFailed {
			reason := "it gave no reason"
			if now.StatusMessage != nil {
				reason = *now.StatusMessage
			}
			return false, stop("the installation failed: %s", reason)
		}
		return now.State == platform.MarketplaceActive, nil
	})
	plan.set(installed)
	diags.Append(resp.State.Set(ctx, &plan)...)
	if err != nil {
		diags.AddError("App not ready", fmt.Sprintf(
			"The app %s was installed as %s, but is not up: %s.\n\nIt is in the state, marked as tainted: the next apply replaces it, and its data is then kept only for a time. "+
				"To keep it, run terraform untaint once it is up. Raise timeout if it only takes longer.", plan.App.ValueString(), id, err))
		return
	}
	r.domains(ctx, diags, &plan, types.SetNull(types.StringType), installed.CustomDomains)
}

func (r *marketplaceInstanceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state marketplaceInstanceModel
	diags := &resp.Diagnostics
	diags.Append(req.State.Get(ctx, &state)...)
	if diags.HasError() {
		return
	}
	instance, err := r.api.GetMarketplaceInstance(ctx, state.ID.ValueString())
	if isGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(diags, "read the app", err)
		return
	}
	switch instance.State {
	case platform.MarketplaceTerminating, platform.MarketplaceTerminated, platform.MarketplaceDeleted:
		resp.State.RemoveResource(ctx)
		return
	}
	importing := state.App.IsNull()
	if importing {
		state.AdminEmail, state.Timeout = types.StringValue(instance.AdminEmail), types.StringValue(defaultMarketplaceTimeout)
	}
	if !state.CustomDomains.IsNull() || (importing && len(instance.CustomDomains) > 0) {
		hosts, d := types.SetValueFrom(ctx, types.StringType, append([]string{}, instance.CustomDomains...))
		diags.Append(d...)
		state.CustomDomains = hosts
	}
	state.set(instance)
	diags.Append(resp.State.Set(ctx, &state)...)
}

func (r *marketplaceInstanceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state marketplaceInstanceModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	diags.Append(req.State.Get(ctx, &state)...)
	if diags.HasError() {
		return
	}
	id := state.ID.ValueString()
	if !plan.Plan.Equal(state.Plan) {
		if _, err := r.api.ChangeMarketplacePlan(ctx, id, plan.Plan.ValueString()); err != nil {
			apiError(diags, "change the plan of the app", err)
			return
		}
	}
	now, err := r.api.GetMarketplaceInstance(ctx, id)
	if err != nil {
		apiError(diags, "read the app", err)
		return
	}
	r.domains(ctx, diags, &plan, state.CustomDomains, now.CustomDomains)
	if diags.HasError() {
		return // the next refresh has what was attached until then
	}
	wanted := plan.Plan // the platform may still report the plan before
	plan.set(now)
	plan.Plan = wanted
	diags.Append(resp.State.Set(ctx, &plan)...)
}

func (r *marketplaceInstanceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state marketplaceInstanceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.TerminateMarketplaceInstance(ctx, state.ID.ValueString()); err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "terminate the app", err)
	}
}

func (r *marketplaceInstanceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

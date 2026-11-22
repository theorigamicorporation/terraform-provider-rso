// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type resourceLabelsResource struct{ api *platform.Client }

type resourceLabelsModel struct {
	ID           types.String `tfsdk:"id"`
	ResourceType types.String `tfsdk:"resource_type"`
	Name         types.String `tfsdk:"name"`
	Labels       types.Map    `tfsdk:"labels"`
}

func NewResourceLabelsResource() resource.Resource { return &resourceLabelsResource{} }

func (r *resourceLabelsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_resource_labels"
}

func (r *resourceLabelsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The labels of one object of the tenant, for example `env = \"prod\"` on a bucket.\n\n" +
			"Access can be granted to the objects that carry a label, so labelling is an access-management action: it " +
			"needs the right to manage labels and the permissions of the object's type for that object.\n\n" +
			"This resource owns the complete set of labels of the object; destroying it removes them all.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`<resource_type>/<name>`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"resource_type": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Kind of object: `bucket`, `queue`, `topic`, `app`, `postgresCluster`, `scheduledJob`, " +
					"`registry`, `secret`, `volume`, `kubernetesCluster` or `aiModel`."},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "Name of the object.", PlanModifiers: replace},
			"labels": schema.MapAttribute{Required: true, ElementType: types.StringType,
				MarkdownDescription: "The labels, as key/value pairs."},
		},
	}
}

func (r *resourceLabelsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *resourceLabelsResource) set(ctx context.Context, m resourceLabelsModel, labels map[string]string) error {
	return r.api.SetResourceLabels(ctx, m.ResourceType.ValueString(), m.Name.ValueString(), labels)
}

func (r *resourceLabelsResource) apply(ctx context.Context, plan *resourceLabelsModel, diags *diag.Diagnostics) bool {
	labels := map[string]string{}
	diags.Append(plan.Labels.ElementsAs(ctx, &labels, false)...)
	if diags.HasError() {
		return false
	}
	if err := r.set(ctx, *plan, labels); err != nil {
		apiError(diags, "set the labels", err)
		return false
	}
	plan.ID = types.StringValue(plan.ResourceType.ValueString() + "/" + plan.Name.ValueString())
	return true
}

func (r *resourceLabelsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan resourceLabelsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.apply(ctx, &plan, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *resourceLabelsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state resourceLabelsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	labels, err := r.api.GetResourceLabels(ctx, state.ResourceType.ValueString(), state.Name.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the labels", err)
		return
	}
	if len(labels) == 0 {
		// No labels left: the object lost them or is gone.
		resp.State.RemoveResource(ctx)
		return
	}
	value, d := types.MapValueFrom(ctx, types.StringType, labels)
	resp.Diagnostics.Append(d...)
	state.Labels = value
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *resourceLabelsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan resourceLabelsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.apply(ctx, &plan, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *resourceLabelsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state resourceLabelsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.set(ctx, state, nil); err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "remove the labels", err)
	}
}

// ImportState takes "<resource_type>/<name>".
func (r *resourceLabelsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	kind, name, ok := strings.Cut(req.ID, "/")
	if !ok || kind == "" || name == "" {
		resp.Diagnostics.AddError("Invalid import id", "Use <resource_type>/<name>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("resource_type"), kind)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}

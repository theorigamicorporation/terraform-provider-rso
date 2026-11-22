// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type dockerRegistryResource struct{ api *platform.Client }

type dockerRegistryModel struct {
	ID     types.String `tfsdk:"id"`
	Name   types.String `tfsdk:"name"`
	Domain types.String `tfsdk:"domain"`
	Status types.String `tfsdk:"status"`
}

func NewDockerRegistryResource() resource.Resource { return &dockerRegistryResource{} }

func (r *dockerRegistryResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_docker_registry"
}

func (r *dockerRegistryResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A private container registry for the tenant. Push with `docker login <domain>` using a service account.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Registry name, unique within the tenant. Changing it creates a new registry.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"domain": schema.StringAttribute{Computed: true, MarkdownDescription: "Hostname to push to and pull from.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "`READY` or `ERROR`."},
		},
	}
}

func (r *dockerRegistryResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

type dockerRegistryAPI struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
	Status string `json:"status"`
}

func (m *dockerRegistryModel) set(a dockerRegistryAPI) {
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	m.Domain = types.StringValue(a.Domain)
	m.Status = types.StringValue(a.Status)
}

func (r *dockerRegistryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dockerRegistryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Created dockerRegistryAPI `json:"createDockerRegistry"`
	}
	err := r.api.Do(ctx, `mutation($input: CreateDockerRegistryInput!) { createDockerRegistry(input: $input) { name domain status } }`,
		map[string]any{"input": map[string]any{"name": plan.Name.ValueString()}}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the registry", err)
		return
	}
	plan.set(out.Created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dockerRegistryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dockerRegistryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Registry *dockerRegistryAPI `json:"dockerRegistry"`
	}
	err := r.api.Do(ctx, `query($name: String!) { dockerRegistry(name: $name) { name domain status } }`,
		map[string]any{"name": state.Name.ValueString()}, &out)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "read the registry", err)
		return
	}
	if out.Registry == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(*out.Registry)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *dockerRegistryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Every argument forces replacement; nothing to update in place.
	var plan dockerRegistryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dockerRegistryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dockerRegistryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.Do(ctx, `mutation($name: String!) { deleteDockerRegistry(name: $name) }`,
		map[string]any{"name": state.Name.ValueString()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the registry", err)
	}
}

func (r *dockerRegistryResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

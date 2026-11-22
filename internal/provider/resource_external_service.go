// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type externalServiceResource struct{ api *platform.Client }

type externalServicePortModel struct {
	Name       types.String `tfsdk:"name"`
	Port       types.Int64  `tfsdk:"port"`
	Protocol   types.String `tfsdk:"protocol"`
	TargetPort types.Int64  `tfsdk:"target_port"`
}

type externalServiceModel struct {
	ID           types.String               `tfsdk:"id"`
	Name         types.String               `tfsdk:"name"`
	ExternalName types.String               `tfsdk:"external_name"`
	Ports        []externalServicePortModel `tfsdk:"ports"`
}

func NewExternalServiceResource() resource.Resource { return &externalServiceResource{} }

func (r *externalServiceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_external_service"
}

func (r *externalServiceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A named backend at the public edge: an address (usually an instance's IP) and the ports it serves. " +
			"An `rso_ingress_route` sends traffic to it. The API has no update, so every change replaces the service.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Service name, unique within the tenant.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"external_name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "IP address or host name traffic is forwarded to, e.g. an instance's address.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"ports": schema.ListNestedAttribute{
				Required:            true,
				MarkdownDescription: "Ports the backend serves. With more than one port, each needs a `name`.",
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplace()},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":        schema.StringAttribute{Optional: true, MarkdownDescription: "Port name; required when there are several ports."},
					"port":        schema.Int64Attribute{Required: true, MarkdownDescription: "Port the service exposes."},
					"target_port": schema.Int64Attribute{Required: true, MarkdownDescription: "Port on the backend."},
					"protocol": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("TCP"),
						MarkdownDescription: "`TCP` (default) or `UDP`."},
				}},
			},
		},
	}
}

func (r *externalServiceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

const externalServiceFields = `name externalName ports { name port protocol targetPort }`

type externalServiceAPI struct {
	Name         string `json:"name"`
	ExternalName string `json:"externalName"`
	Ports        []struct {
		Name       *string `json:"name"`
		Port       int64   `json:"port"`
		Protocol   string  `json:"protocol"`
		TargetPort int64   `json:"targetPort"`
	} `json:"ports"`
}

func (m *externalServiceModel) set(a externalServiceAPI) {
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	m.ExternalName = types.StringValue(a.ExternalName)
	m.Ports = make([]externalServicePortModel, 0, len(a.Ports))
	for _, p := range a.Ports {
		name := types.StringNull()
		if p.Name != nil && *p.Name != "" {
			name = types.StringValue(*p.Name)
		}
		m.Ports = append(m.Ports, externalServicePortModel{
			Name: name, Port: types.Int64Value(p.Port), Protocol: types.StringValue(p.Protocol), TargetPort: types.Int64Value(p.TargetPort),
		})
	}
}

func (r *externalServiceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan externalServiceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ports := make([]map[string]any, 0, len(plan.Ports))
	for _, p := range plan.Ports {
		port := map[string]any{"port": p.Port.ValueInt64(), "targetPort": p.TargetPort.ValueInt64(), "protocol": p.Protocol.ValueString()}
		if !p.Name.IsNull() {
			port["name"] = p.Name.ValueString()
		}
		ports = append(ports, port)
	}
	var out struct {
		Created externalServiceAPI `json:"createExternalService"`
	}
	err := r.api.Do(ctx, `mutation($input: CreateExternalServiceInput!) { createExternalService(input: $input) { `+externalServiceFields+` } }`,
		map[string]any{"input": map[string]any{
			"name": plan.Name.ValueString(), "externalName": plan.ExternalName.ValueString(), "ports": ports,
		}}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the external service", err)
		return
	}
	// The plan is what was asked for; the API echoes it back. Keeping the plan
	// avoids a spurious diff if the edge normalises a field.
	plan.ID = types.StringValue(plan.Name.ValueString())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *externalServiceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state externalServiceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Service *externalServiceAPI `json:"externalService"`
	}
	err := r.api.Do(ctx, `query($id: ID!) { externalService(id: $id) { `+externalServiceFields+` } }`,
		map[string]any{"id": state.Name.ValueString()}, &out)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "read the external service", err)
		return
	}
	if out.Service == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(*out.Service)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *externalServiceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Every argument forces replacement; nothing to update in place.
	var plan externalServiceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *externalServiceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state externalServiceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.Do(ctx, `mutation($id: ID!) { deleteExternalService(id: $id) }`,
		map[string]any{"id": state.Name.ValueString()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the external service", err)
	}
}

func (r *externalServiceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

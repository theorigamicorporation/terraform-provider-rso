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

func (m *externalServiceModel) set(a platform.ExternalService) {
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
			Name: name, Port: types.Int64Value(int64(p.Port)), Protocol: types.StringValue(p.Protocol), TargetPort: types.Int64Value(int64(p.TargetPort)),
		})
	}
}

func (r *externalServiceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan externalServiceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := platform.ExternalService{Name: plan.Name.ValueString(), ExternalName: plan.ExternalName.ValueString()}
	for _, p := range plan.Ports {
		port := platform.ServicePort{Port: int(p.Port.ValueInt64()), TargetPort: int(p.TargetPort.ValueInt64()), Protocol: p.Protocol.ValueString()}
		if !p.Name.IsNull() {
			name := p.Name.ValueString()
			port.Name = &name
		}
		in.Ports = append(in.Ports, port)
	}
	if _, err := r.api.CreateExternalService(ctx, in); err != nil {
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
	service, err := r.api.GetExternalService(ctx, state.Name.ValueString())
	if platform.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the external service", err)
		return
	}
	state.set(*service)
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
	err := r.api.DeleteExternalService(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the external service", err)
	}
}

func (r *externalServiceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

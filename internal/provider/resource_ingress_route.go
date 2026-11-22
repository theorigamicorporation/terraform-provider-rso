// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// certResolverNone is how the configuration spells "no TLS": the API takes an
// explicit null for it, and an omitted value means the default resolver.
const certResolverNone = "none"

type ingressRouteResource struct{ api *platform.Client }

type ingressRouteServiceModel struct {
	ExternalService  types.String `tfsdk:"external_service"`
	Port             types.Int64  `tfsdk:"port"`
	Scheme           types.String `tfsdk:"scheme"`
	ServersTransport types.String `tfsdk:"servers_transport"`
}

type ingressRouteRuleModel struct {
	Match       types.String               `tfsdk:"match"`
	Services    []ingressRouteServiceModel `tfsdk:"services"`
	Middlewares []types.String             `tfsdk:"middlewares"`
}

type ingressRouteModel struct {
	ID           types.String            `tfsdk:"id"`
	Name         types.String            `tfsdk:"name"`
	Routes       []ingressRouteRuleModel `tfsdk:"routes"`
	CertResolver types.String            `tfsdk:"cert_resolver"`
	EntryPoints  []types.String          `tfsdk:"entry_points"`
}

func NewIngressRouteResource() resource.Resource { return &ingressRouteResource{} }

func (r *ingressRouteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ingress_route"
}

func (r *ingressRouteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A public HTTP(S) route at the edge: requests matching a rule are sent to an `rso_external_service`. " +
			"The API has no update, so every change replaces the route.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Route name, unique within the tenant.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"routes": schema.ListNestedAttribute{
				Required:            true,
				MarkdownDescription: "Rules, evaluated by Traefik.",
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplace()},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"match": schema.StringAttribute{Required: true,
						MarkdownDescription: "Traefik rule, e.g. ``Host(`app.example.com`)`` or ``Host(`app.example.com`) && PathPrefix(`/api`)``."},
					"services": schema.ListNestedAttribute{
						Required:            true,
						MarkdownDescription: "Backends for the rule.",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"external_service":  schema.StringAttribute{Required: true, MarkdownDescription: "Name of the `rso_external_service` to send traffic to."},
							"port":              schema.Int64Attribute{Required: true, MarkdownDescription: "Port of the external service."},
							"scheme":            schema.StringAttribute{Optional: true, MarkdownDescription: "`http` or `https` towards the backend."},
							"servers_transport": schema.StringAttribute{Optional: true, MarkdownDescription: "Traefik ServersTransport to use towards the backend."},
						}},
					},
					"middlewares": schema.ListAttribute{Optional: true, ElementType: types.StringType,
						MarkdownDescription: "Names of Traefik middlewares applied to the rule, in order."},
				}},
			},
			"cert_resolver": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("letsencrypt"),
				MarkdownDescription: "Certificate resolver: `letsencrypt` (default; DNS-01, the domain must be a Cloudflare zone), " +
					"`letsencrypt-http` (HTTP-01, any DNS provider) or `none` for a plain-HTTP route.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"entry_points": schema.ListAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				Default:             listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{types.StringValue("websecure")})),
				MarkdownDescription: "Entrypoints the route listens on: `websecure` (:443, default) and/or `web` (:80).",
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplace()},
			},
		},
	}
}

func (r *ingressRouteResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

const ingressRouteFields = `name certResolver entryPoints routes { match services { name port scheme serversTransport } middlewares { name } }`

type ingressRouteAPI struct {
	Name         string   `json:"name"`
	CertResolver *string  `json:"certResolver"`
	EntryPoints  []string `json:"entryPoints"`
	Routes       []struct {
		Match    string `json:"match"`
		Services []struct {
			Name             string  `json:"name"`
			Port             int64   `json:"port"`
			Scheme           *string `json:"scheme"`
			ServersTransport *string `json:"serversTransport"`
		} `json:"services"`
		Middlewares []struct {
			Name string `json:"name"`
		} `json:"middlewares"`
	} `json:"routes"`
}

func optString(v *string) types.String {
	if v == nil || *v == "" {
		return types.StringNull()
	}
	return types.StringValue(*v)
}

// setFromAPI fills the whole model from the API. Used for import only: after a
// create the configuration is kept as written (see Read).
func (m *ingressRouteModel) setFromAPI(a ingressRouteAPI) {
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	m.CertResolver = types.StringValue(certResolverNone)
	if a.CertResolver != nil && *a.CertResolver != "" {
		m.CertResolver = types.StringValue(*a.CertResolver)
	}
	m.EntryPoints = []types.String{}
	for _, e := range a.EntryPoints {
		m.EntryPoints = append(m.EntryPoints, types.StringValue(e))
	}
	if len(m.EntryPoints) == 0 {
		m.EntryPoints = []types.String{types.StringValue("websecure")}
	}
	m.Routes = make([]ingressRouteRuleModel, 0, len(a.Routes))
	for _, rt := range a.Routes {
		rule := ingressRouteRuleModel{Match: types.StringValue(rt.Match), Services: []ingressRouteServiceModel{}}
		for _, s := range rt.Services {
			rule.Services = append(rule.Services, ingressRouteServiceModel{
				ExternalService: types.StringValue(s.Name), Port: types.Int64Value(s.Port),
				Scheme: optString(s.Scheme), ServersTransport: optString(s.ServersTransport),
			})
		}
		for _, mw := range rt.Middlewares {
			rule.Middlewares = append(rule.Middlewares, types.StringValue(mw.Name))
		}
		m.Routes = append(m.Routes, rule)
	}
}

func (m *ingressRouteModel) input() map[string]any {
	routes := make([]map[string]any, 0, len(m.Routes))
	for _, rt := range m.Routes {
		services := make([]map[string]any, 0, len(rt.Services))
		for _, s := range rt.Services {
			// The API identifies the backend twice: `name` is what Traefik
			// routes to, `externalServiceId` is the same service's id.
			svc := map[string]any{
				"name": s.ExternalService.ValueString(), "externalServiceId": s.ExternalService.ValueString(), "port": s.Port.ValueInt64(),
			}
			if !s.Scheme.IsNull() {
				svc["scheme"] = s.Scheme.ValueString()
			}
			if !s.ServersTransport.IsNull() {
				svc["serversTransport"] = s.ServersTransport.ValueString()
			}
			services = append(services, svc)
		}
		middlewares := make([]map[string]any, 0, len(rt.Middlewares))
		for _, mw := range rt.Middlewares {
			middlewares = append(middlewares, map[string]any{"name": mw.ValueString()})
		}
		routes = append(routes, map[string]any{"match": rt.Match.ValueString(), "services": services, "middlewares": middlewares})
	}
	entryPoints := make([]string, 0, len(m.EntryPoints))
	for _, e := range m.EntryPoints {
		entryPoints = append(entryPoints, e.ValueString())
	}
	in := map[string]any{"name": m.Name.ValueString(), "routes": routes, "entryPoints": entryPoints}
	if m.CertResolver.ValueString() == certResolverNone {
		in["certResolver"] = nil
	} else {
		in["certResolver"] = m.CertResolver.ValueString()
	}
	return in
}

func (r *ingressRouteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ingressRouteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.Do(ctx, `mutation($input: CreateIngressRouteInput!) { createIngressRoute(input: $input) { name } }`,
		map[string]any{"input": plan.input()}, nil)
	if err != nil {
		apiError(&resp.Diagnostics, "create the ingress route", err)
		return
	}
	plan.ID = types.StringValue(plan.Name.ValueString())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ingressRouteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ingressRouteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Route *ingressRouteAPI `json:"ingressRoute"`
	}
	err := r.api.Do(ctx, `query($id: ID!) { ingressRoute(id: $id) { `+ingressRouteFields+` } }`,
		map[string]any{"id": state.Name.ValueString()}, &out)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "read the ingress route", err)
		return
	}
	if out.Route == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	// A route cannot be changed in place, and the edge may spell a rule back
	// differently from how it was written (defaults filled in). So the rules
	// are read from the API only when the state has none yet, i.e. on import;
	// otherwise this checks that the route still exists.
	if state.Routes == nil {
		state.setFromAPI(*out.Route)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ingressRouteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Every argument forces replacement; nothing to update in place.
	var plan ingressRouteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ingressRouteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ingressRouteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.Do(ctx, `mutation($id: ID!) { deleteIngressRoute(id: $id) }`,
		map[string]any{"id": state.Name.ValueString()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the ingress route", err)
	}
}

func (r *ingressRouteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

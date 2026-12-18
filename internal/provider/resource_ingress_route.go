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
	ID          types.String            `tfsdk:"id"`
	Name        types.String            `tfsdk:"name"`
	Routes      []ingressRouteRuleModel `tfsdk:"routes"`
	Certificate types.String            `tfsdk:"certificate"`
	EntryPoints []types.String          `tfsdk:"entry_points"`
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
				MarkdownDescription: "Rules of the route. A request is sent to the services of the rule it matches.",
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplace()},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"match": schema.StringAttribute{Required: true,
						MarkdownDescription: "Match rule, e.g. ``Host(`app.example.com`)`` or ``Host(`app.example.com`) && PathPrefix(`/api`)``."},
					"services": schema.ListNestedAttribute{
						Required:            true,
						MarkdownDescription: "Backends for the rule.",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"external_service":  schema.StringAttribute{Required: true, MarkdownDescription: "Name of the `rso_external_service` to send traffic to."},
							"port":              schema.Int64Attribute{Required: true, MarkdownDescription: "Port of the external service."},
							"scheme":            schema.StringAttribute{Optional: true, MarkdownDescription: "`http` or `https` towards the backend."},
							"servers_transport": schema.StringAttribute{Optional: true, MarkdownDescription: "Name of the transport settings to use towards the backend, when it needs other than the defaults."},
						}},
					},
					"middlewares": schema.ListAttribute{Optional: true, ElementType: types.StringType,
						MarkdownDescription: "Names of `rso_middleware` resources applied to the rule, in order."},
				}},
			},
			"certificate": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(certificateDNS),
				MarkdownDescription: "How the certificate is obtained: `dns` (default; validated through DNS, the domain must be a zone the platform manages), " +
					"`http` (validated over HTTP, works with any DNS provider) or `none` for a route without a certificate.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"entry_points": schema.ListAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				Default:             listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{types.StringValue(entryHTTPS)})),
				MarkdownDescription: "Listeners of the route: `https` (port 443, default) and/or `http` (port 80).",
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplace()},
			},
		},
	}
}

func (r *ingressRouteResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func optString(v *string) types.String {
	if v == nil || *v == "" {
		return types.StringNull()
	}
	return types.StringValue(*v)
}

// setFromAPI fills the whole model from the API. Used for import only: after a
// create the configuration is kept as written (see Read).
func (m *ingressRouteModel) setFromAPI(a platform.IngressRoute) {
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	m.Certificate = types.StringValue(certificateNone)
	if a.CertResolver != nil && *a.CertResolver != "" {
		m.Certificate = types.StringValue(fromAPI(certificateToAPI, *a.CertResolver))
	}
	m.EntryPoints = []types.String{}
	for _, e := range a.EntryPoints {
		m.EntryPoints = append(m.EntryPoints, types.StringValue(fromAPI(entryToAPI, e)))
	}
	if len(m.EntryPoints) == 0 {
		m.EntryPoints = []types.String{types.StringValue(entryHTTPS)}
	}
	m.Routes = make([]ingressRouteRuleModel, 0, len(a.Routes))
	for _, rt := range a.Routes {
		rule := ingressRouteRuleModel{Match: types.StringValue(rt.Match), Services: []ingressRouteServiceModel{}}
		for _, s := range rt.Services {
			rule.Services = append(rule.Services, ingressRouteServiceModel{
				ExternalService: types.StringValue(s.Name), Port: types.Int64Value(int64(s.Port)),
				Scheme: optString(s.Scheme), ServersTransport: optString(s.ServersTransport),
			})
		}
		for _, mw := range rt.Middlewares {
			rule.Middlewares = append(rule.Middlewares, types.StringValue(mw))
		}
		m.Routes = append(m.Routes, rule)
	}
}

func (m *ingressRouteModel) input() platform.IngressRoute {
	in := platform.IngressRoute{Name: m.Name.ValueString()}
	for _, rt := range m.Routes {
		rule := platform.RouteRule{Match: rt.Match.ValueString()}
		for _, s := range rt.Services {
			svc := platform.RouteService{Name: s.ExternalService.ValueString(), Port: int(s.Port.ValueInt64())}
			if !s.Scheme.IsNull() {
				scheme := s.Scheme.ValueString()
				svc.Scheme = &scheme
			}
			if !s.ServersTransport.IsNull() {
				transport := s.ServersTransport.ValueString()
				svc.ServersTransport = &transport
			}
			rule.Services = append(rule.Services, svc)
		}
		for _, mw := range rt.Middlewares {
			rule.Middlewares = append(rule.Middlewares, mw.ValueString())
		}
		in.Routes = append(in.Routes, rule)
	}
	for _, e := range m.EntryPoints {
		in.EntryPoints = append(in.EntryPoints, toAPI(entryToAPI, e.ValueString()))
	}
	// "No certificate" is an explicit null for the API; an omitted value
	// would mean the default.
	if m.Certificate.ValueString() == certificateNone {
		in.NoTLS = true
	} else {
		resolver := toAPI(certificateToAPI, m.Certificate.ValueString())
		in.CertResolver = &resolver
	}
	return in
}

func (r *ingressRouteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ingressRouteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.api.CreateIngressRoute(ctx, plan.input())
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
	route, err := r.api.GetIngressRoute(ctx, state.Name.ValueString())
	if platform.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the ingress route", err)
		return
	}
	// A route cannot be changed in place, and the edge may spell a rule back
	// differently from how it was written (defaults filled in). So the rules
	// are read from the API only when the state has none yet, i.e. on import;
	// otherwise this checks that the route still exists.
	if state.Routes == nil {
		state.setFromAPI(*route)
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
	err := r.api.DeleteIngressRoute(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the ingress route", err)
	}
}

func (r *ingressRouteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

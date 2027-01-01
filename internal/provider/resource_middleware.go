// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type middlewareResource struct{ api *platform.Client }

type middlewareBasicAuthModel struct {
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
}

type middlewareRedirectRegexModel struct {
	Regex       types.String `tfsdk:"regex"`
	Replacement types.String `tfsdk:"replacement"`
	Permanent   types.Bool   `tfsdk:"permanent"`
}

type middlewareRedirectSchemeModel struct {
	Scheme    types.String `tfsdk:"scheme"`
	Port      types.String `tfsdk:"port"`
	Permanent types.Bool   `tfsdk:"permanent"`
}

type middlewareStripPrefixModel struct {
	Prefixes []types.String `tfsdk:"prefixes"`
}

type middlewareModel struct {
	ID             types.String                   `tfsdk:"id"`
	Name           types.String                   `tfsdk:"name"`
	Type           types.String                   `tfsdk:"type"`
	BasicAuth      *middlewareBasicAuthModel      `tfsdk:"basic_auth"`
	RedirectRegex  *middlewareRedirectRegexModel  `tfsdk:"redirect_regex"`
	RedirectScheme *middlewareRedirectSchemeModel `tfsdk:"redirect_scheme"`
	StripPrefix    *middlewareStripPrefixModel    `tfsdk:"strip_prefix"`
	IPAllowList    *middlewareIPAllowListModel    `tfsdk:"ip_allow_list"`
	RateLimit      *middlewareRateLimitModel      `tfsdk:"rate_limit"`
	Headers        *middlewareHeadersModel        `tfsdk:"headers"`
	Compress       *middlewareCompressModel       `tfsdk:"compress"`
}

func NewMiddlewareResource() resource.Resource { return &middlewareResource{} }

func (r *middlewareResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_middleware"
}

func (r *middlewareResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.Object{objectplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A middleware changes requests on their way through an `rso_ingress_route`: it asks for a password, " +
			"redirects, strips a path prefix, lets only some addresses through, limits the rate of requests, sets headers or compresses the answers. " +
			"Set exactly one of the blocks. The API has no update, so every change replaces the middleware.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Middleware name, unique within the tenant; ingress routes refer to it by this name.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Which block is set: `basicAuth`, `redirectRegex`, `redirectScheme`, `stripPrefix`, `ipAllowList`, `rateLimit`, `headers` or `compress`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"basic_auth": schema.SingleNestedAttribute{
				Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Ask for a user name and a password.",
				Attributes: map[string]schema.Attribute{
					"username": schema.StringAttribute{Required: true, MarkdownDescription: "User name."},
					"password": schema.StringAttribute{Required: true, Sensitive: true, MarkdownDescription: "Password. It is sent to the platform and never read back."},
				},
			},
			"redirect_regex": schema.SingleNestedAttribute{
				Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Redirect requests whose URL matches a regular expression.",
				Attributes: map[string]schema.Attribute{
					"regex":       schema.StringAttribute{Required: true, MarkdownDescription: "Regular expression matched against the request URL."},
					"replacement": schema.StringAttribute{Required: true, MarkdownDescription: "URL to redirect to; `${1}` refers to the first capture group."},
					"permanent": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
						MarkdownDescription: "Answer with a permanent redirect. Default `false`."},
				},
			},
			"redirect_scheme": schema.SingleNestedAttribute{
				Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Redirect requests to another scheme, usually `https`.",
				Attributes: map[string]schema.Attribute{
					"scheme": schema.StringAttribute{Required: true, MarkdownDescription: "Scheme to redirect to, e.g. `https`."},
					"port":   schema.StringAttribute{Optional: true, MarkdownDescription: "Port to redirect to, when not the scheme's default."},
					"permanent": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
						MarkdownDescription: "Answer with a permanent redirect. Default `false`."},
				},
			},
			"strip_prefix": schema.SingleNestedAttribute{
				Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Remove a path prefix before the request is passed on.",
				Attributes: map[string]schema.Attribute{
					"prefixes": schema.ListAttribute{Required: true, ElementType: types.StringType, MarkdownDescription: "Prefixes to remove, e.g. `[\"/api\"]`."},
				},
			},
		},
	}
	maps.Copy(resp.Schema.Attributes, middlewareEdgeBlocks(replace))
}

func (r *middlewareResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

// input builds the API value; ok is false unless exactly one block is set.
func (m *middlewareModel) input(ctx context.Context, diags *diag.Diagnostics) (in platform.Middleware, ok bool) {
	in.Name = m.Name.ValueString()
	set := 0
	if m.BasicAuth != nil {
		set++
		in.Type = platform.MiddlewareBasicAuth
		in.BasicAuth = &platform.BasicAuth{Username: m.BasicAuth.Username.ValueString(), Password: m.BasicAuth.Password.ValueString()}
	}
	if m.RedirectRegex != nil {
		set++
		in.Type = platform.MiddlewareRedirectRegex
		in.RedirectRegex = &platform.RedirectRegex{
			Regex: m.RedirectRegex.Regex.ValueString(), Replacement: m.RedirectRegex.Replacement.ValueString(), Permanent: m.RedirectRegex.Permanent.ValueBool(),
		}
	}
	if m.RedirectScheme != nil {
		set++
		in.Type = platform.MiddlewareRedirectScheme
		in.RedirectScheme = &platform.RedirectScheme{
			Scheme: m.RedirectScheme.Scheme.ValueString(), Port: textPtr(m.RedirectScheme.Port), Permanent: m.RedirectScheme.Permanent.ValueBool(),
		}
	}
	if m.StripPrefix != nil {
		set++
		in.Type = platform.MiddlewareStripPrefix
		prefixes := make([]string, 0, len(m.StripPrefix.Prefixes))
		for _, p := range m.StripPrefix.Prefixes {
			prefixes = append(prefixes, p.ValueString())
		}
		in.StripPrefix = &platform.StripPrefix{Prefixes: prefixes}
	}
	set += m.edgeInput(ctx, diags, &in)
	return in, set == 1
}

// setFromAPI fills the model on import. The password of basic_auth is never
// returned, so an imported basic_auth middleware is replaced on the next apply.
func (m *middlewareModel) setFromAPI(ctx context.Context, diags *diag.Diagnostics, a *platform.Middleware) {
	m.setEdge(ctx, diags, a)
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	m.Type = types.StringValue(a.Type)
	if a.RedirectRegex != nil {
		m.RedirectRegex = &middlewareRedirectRegexModel{
			Regex: types.StringValue(a.RedirectRegex.Regex), Replacement: types.StringValue(a.RedirectRegex.Replacement), Permanent: types.BoolValue(a.RedirectRegex.Permanent),
		}
	}
	if a.RedirectScheme != nil {
		port := types.StringNull()
		if a.RedirectScheme.Port != nil && *a.RedirectScheme.Port != "" {
			port = types.StringValue(*a.RedirectScheme.Port)
		}
		m.RedirectScheme = &middlewareRedirectSchemeModel{Scheme: types.StringValue(a.RedirectScheme.Scheme), Port: port, Permanent: types.BoolValue(a.RedirectScheme.Permanent)}
	}
	if a.StripPrefix != nil {
		prefixes := make([]types.String, 0, len(a.StripPrefix.Prefixes))
		for _, p := range a.StripPrefix.Prefixes {
			prefixes = append(prefixes, types.StringValue(p))
		}
		m.StripPrefix = &middlewareStripPrefixModel{Prefixes: prefixes}
	}
}

func (r *middlewareResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan middlewareModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in, ok := plan.input(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !ok {
		resp.Diagnostics.AddError("Invalid middleware", "Set exactly one of basic_auth, redirect_regex, redirect_scheme, strip_prefix, ip_allow_list, rate_limit, headers and compress.")
		return
	}
	if _, err := r.api.CreateMiddleware(ctx, in); err != nil {
		apiError(&resp.Diagnostics, "create the middleware", err)
		return
	}
	plan.ID = types.StringValue(plan.Name.ValueString())
	plan.Type = types.StringValue(in.Type)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *middlewareResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state middlewareModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	middleware, err := r.api.GetMiddleware(ctx, state.Name.ValueString())
	if platform.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the middleware", err)
		return
	}
	// A middleware cannot be changed in place, so the configuration is kept
	// as written; the API fills the model only when the state has no type
	// yet, i.e. on import.
	if state.Type.IsNull() || state.Type.ValueString() == "" {
		state.setFromAPI(ctx, &resp.Diagnostics, middleware)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *middlewareResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Every argument forces replacement; nothing to update in place.
	var plan middlewareModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *middlewareResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state middlewareModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteMiddleware(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the middleware", err)
	}
}

func (r *middlewareResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

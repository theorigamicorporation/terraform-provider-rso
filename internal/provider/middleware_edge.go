// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// The middlewares for addresses, rates, headers and compression.

type middlewareIPAllowListModel struct {
	SourceRanges types.List `tfsdk:"source_ranges"`
}

type middlewareRateLimitModel struct {
	Average       types.Int64 `tfsdk:"average"`
	PeriodSeconds types.Int64 `tfsdk:"period_seconds"`
	Burst         types.Int64 `tfsdk:"burst"`
}

type middlewareCORSModel struct {
	AllowOrigins     types.List  `tfsdk:"allow_origins"`
	AllowMethods     types.List  `tfsdk:"allow_methods"`
	AllowHeaders     types.List  `tfsdk:"allow_headers"`
	ExposeHeaders    types.List  `tfsdk:"expose_headers"`
	AllowCredentials types.Bool  `tfsdk:"allow_credentials"`
	MaxAgeSeconds    types.Int64 `tfsdk:"max_age_seconds"`
}

type middlewareSecurityModel struct {
	HSTSSeconds           types.Int64  `tfsdk:"hsts_seconds"`
	HSTSIncludeSubdomains types.Bool   `tfsdk:"hsts_include_subdomains"`
	HSTSPreload           types.Bool   `tfsdk:"hsts_preload"`
	FrameOptions          types.String `tfsdk:"frame_options"`
	ContentTypeNosniff    types.Bool   `tfsdk:"content_type_nosniff"`
	ReferrerPolicy        types.String `tfsdk:"referrer_policy"`
	ContentSecurityPolicy types.String `tfsdk:"content_security_policy"`
	PermissionsPolicy     types.String `tfsdk:"permissions_policy"`
}

type middlewareHeadersModel struct {
	Request  types.Map                `tfsdk:"request"`
	Response types.Map                `tfsdk:"response"`
	CORS     *middlewareCORSModel     `tfsdk:"cors"`
	Security *middlewareSecurityModel `tfsdk:"security"`
}

type middlewareCompressModel struct {
	MinResponseBodyBytes types.Int64 `tfsdk:"min_response_body_bytes"`
}

func middlewareEdgeBlocks(replace []planmodifier.Object) map[string]schema.Attribute {
	texts := func(what string) schema.ListAttribute {
		return schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: what}
	}
	headers := func(what string) schema.MapAttribute {
		return schema.MapAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: what + " A map of name to value; an empty value removes the header."}
	}
	text := func(what string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, MarkdownDescription: what}
	}
	flag := func(what string) schema.BoolAttribute {
		return schema.BoolAttribute{Optional: true, MarkdownDescription: what + " Default `false`."}
	}
	return map[string]schema.Attribute{
		"ip_allow_list": schema.SingleNestedAttribute{
			Optional: true, PlanModifiers: replace,
			MarkdownDescription: "Let only the listed addresses through; everybody else gets 403. The address is that of the connection to the platform. " +
				"For a host behind another proxy, such as a CDN, that is the proxy's address, and the list then refuses everybody.",
			Attributes: map[string]schema.Attribute{
				"source_ranges": schema.ListAttribute{Required: true, ElementType: types.StringType, MarkdownDescription: "IPv4 or IPv6 addresses or ranges, e.g. `[\"203.0.113.7\", \"198.51.100.0/24\"]`."},
			},
		},
		"rate_limit": schema.SingleNestedAttribute{
			Optional: true, PlanModifiers: replace,
			MarkdownDescription: "Limit how many requests one address may make; the rest get 429. It is counted for each rule of a route on its own.",
			Attributes: map[string]schema.Attribute{
				"average":        schema.Int64Attribute{Required: true, MarkdownDescription: "How many requests an address may make in a period, over time."},
				"period_seconds": schema.Int64Attribute{Optional: true, MarkdownDescription: "Length of the period, 1 to 3600 seconds. Default 1."},
				"burst":          schema.Int64Attribute{Optional: true, MarkdownDescription: "How many requests may come at once. Default: `average`."},
			},
		},
		"headers": schema.SingleNestedAttribute{
			Optional: true, PlanModifiers: replace,
			MarkdownDescription: "Set or remove headers of requests and answers. Whoever can see the middleware can read the values: they are no place for a password or a token.",
			Attributes: map[string]schema.Attribute{
				"request":  headers("Headers of the requests."),
				"response": headers("Headers of the answers."),
				"cors": schema.SingleNestedAttribute{
					Optional: true, MarkdownDescription: "Which other sites may read the answers.",
					Attributes: map[string]schema.Attribute{
						"allow_origins": schema.ListAttribute{Required: true, ElementType: types.StringType,
							MarkdownDescription: "E.g. `[\"https://www.example.com\"]`, or `[\"*\"]` for every site, which does not go with `allow_credentials`."},
						"allow_methods":     texts("Methods a page may use."),
						"allow_headers":     texts("Request headers a page may send."),
						"expose_headers":    texts("Response headers a page may read."),
						"allow_credentials": flag("Whether a page may send cookies."),
						"max_age_seconds":   schema.Int64Attribute{Optional: true, MarkdownDescription: "How long a browser may keep the answer to a preflight request, 0 to 86400 seconds."},
					},
				},
				"security": schema.SingleNestedAttribute{
					Optional: true, MarkdownDescription: "Protective headers of the answers. What is left out is not set.",
					Attributes: map[string]schema.Attribute{
						"hsts_seconds":            schema.Int64Attribute{Optional: true, MarkdownDescription: "`Strict-Transport-Security`: how long browsers use only https for the host, up to 63072000 seconds."},
						"hsts_include_subdomains": flag("Whether that holds for every name below the host."),
						"hsts_preload": flag("Whether browsers may list the host in advance. It needs `hsts_include_subdomains` and at least 31536000 seconds, " +
							"and is hard to undo once the host is listed."),
						"frame_options":           text("`X-Frame-Options`: `DENY` or `SAMEORIGIN`."),
						"content_type_nosniff":    flag("Whether `X-Content-Type-Options: nosniff` is sent."),
						"referrer_policy":         text("`Referrer-Policy`, e.g. `strict-origin-when-cross-origin`."),
						"content_security_policy": text("`Content-Security-Policy`."),
						"permissions_policy":      text("`Permissions-Policy`."),
					},
				},
			},
		},
		"compress": schema.SingleNestedAttribute{
			Optional: true, PlanModifiers: replace,
			MarkdownDescription: "Compress answers for browsers that accept it. `{}` is enough.",
			Attributes: map[string]schema.Attribute{
				"min_response_body_bytes": schema.Int64Attribute{Optional: true, MarkdownDescription: "Smaller answers are sent as they are. Default 1024."},
			},
		},
	}
}

func headerList(ctx context.Context, diags *diag.Diagnostics, values types.Map) []platform.Header {
	entries := map[string]string{}
	if known(values) {
		diags.Append(values.ElementsAs(ctx, &entries, false)...)
	}
	headers := make([]platform.Header, 0, len(entries))
	for _, name := range sortedNames(entries) {
		headers = append(headers, platform.Header{Name: name, Value: entries[name]})
	}
	return headers
}

// edgeInput fills in the blocks of this file and returns how many are set.
func (m *middlewareModel) edgeInput(ctx context.Context, diags *diag.Diagnostics, in *platform.Middleware) (set int) {
	if m.IPAllowList != nil {
		set++
		in.Type = platform.MiddlewareIPAllowList
		in.IPAllowList = &platform.IPAllowList{SourceRanges: append([]string{}, texts(ctx, diags, m.IPAllowList.SourceRanges)...)}
	}
	if m.RateLimit != nil {
		set++
		in.Type = platform.MiddlewareRateLimit
		in.RateLimit = &platform.RateLimit{
			Average: int(m.RateLimit.Average.ValueInt64()), PeriodSeconds: int(m.RateLimit.PeriodSeconds.ValueInt64()), Burst: int(m.RateLimit.Burst.ValueInt64()),
		}
	}
	if h := m.Headers; h != nil {
		set++
		in.Type = platform.MiddlewareHeaders
		in.Headers = &platform.Headers{Request: headerList(ctx, diags, h.Request), Response: headerList(ctx, diags, h.Response)}
		if c := h.CORS; c != nil {
			in.Headers.CORS = &platform.CORS{
				AllowOrigins: append([]string{}, texts(ctx, diags, c.AllowOrigins)...), AllowMethods: texts(ctx, diags, c.AllowMethods), AllowHeaders: texts(ctx, diags, c.AllowHeaders),
				ExposeHeaders: texts(ctx, diags, c.ExposeHeaders), AllowCredentials: c.AllowCredentials.ValueBool(), MaxAgeSeconds: intPtr(c.MaxAgeSeconds),
			}
		}
		if s := h.Security; s != nil {
			in.Headers.Security = &platform.SecurityHeaders{
				HSTSSeconds: int(s.HSTSSeconds.ValueInt64()), HSTSIncludeSubdomains: s.HSTSIncludeSubdomains.ValueBool(), HSTSPreload: s.HSTSPreload.ValueBool(),
				FrameOptions: textPtr(s.FrameOptions), ContentTypeNosniff: s.ContentTypeNosniff.ValueBool(), ReferrerPolicy: textPtr(s.ReferrerPolicy),
				ContentSecurityPolicy: textPtr(s.ContentSecurityPolicy), PermissionsPolicy: textPtr(s.PermissionsPolicy),
			}
		}
	}
	if m.Compress != nil {
		set++
		in.Type = platform.MiddlewareCompress
		in.Compress = &platform.Compress{MinResponseBodyBytes: intPtr(m.Compress.MinResponseBodyBytes)}
	}
	return set
}

// setEdge fills in the blocks of this file on import. What is off or empty is
// left unset.
func (m *middlewareModel) setEdge(ctx context.Context, diags *diag.Diagnostics, a *platform.Middleware) {
	positive := func(n int) types.Int64 {
		if n == 0 {
			return types.Int64Null()
		}
		return types.Int64Value(int64(n))
	}
	on := func(v bool) types.Bool {
		if !v {
			return types.BoolNull()
		}
		return types.BoolValue(true)
	}
	headers := func(list []platform.Header) types.Map {
		if len(list) == 0 {
			return types.MapNull(types.StringType)
		}
		entries := map[string]string{}
		for _, h := range list {
			entries[h.Name] = h.Value
		}
		value, d := types.MapValueFrom(ctx, types.StringType, entries)
		diags.Append(d...)
		return value
	}
	if a.IPAllowList != nil {
		m.IPAllowList = &middlewareIPAllowListModel{SourceRanges: textsValue(ctx, diags, a.IPAllowList.SourceRanges)}
	}
	if a.RateLimit != nil {
		// The platform fills in its defaults; they are left unset here.
		m.RateLimit = &middlewareRateLimitModel{Average: types.Int64Value(int64(a.RateLimit.Average)), PeriodSeconds: types.Int64Null(), Burst: types.Int64Null()}
		if a.RateLimit.PeriodSeconds != 1 {
			m.RateLimit.PeriodSeconds = positive(a.RateLimit.PeriodSeconds)
		}
		if a.RateLimit.Burst != a.RateLimit.Average {
			m.RateLimit.Burst = positive(a.RateLimit.Burst)
		}
	}
	if h := a.Headers; h != nil {
		m.Headers = &middlewareHeadersModel{Request: headers(h.Request), Response: headers(h.Response)}
		if c := h.CORS; c != nil {
			m.Headers.CORS = &middlewareCORSModel{
				AllowOrigins: textsValue(ctx, diags, c.AllowOrigins), AllowMethods: textsValue(ctx, diags, c.AllowMethods), AllowHeaders: textsValue(ctx, diags, c.AllowHeaders),
				ExposeHeaders: textsValue(ctx, diags, c.ExposeHeaders), AllowCredentials: on(c.AllowCredentials), MaxAgeSeconds: intValue(c.MaxAgeSeconds),
			}
		}
		if s := h.Security; s != nil {
			m.Headers.Security = &middlewareSecurityModel{
				HSTSSeconds: positive(s.HSTSSeconds), HSTSIncludeSubdomains: on(s.HSTSIncludeSubdomains), HSTSPreload: on(s.HSTSPreload),
				FrameOptions: types.StringPointerValue(s.FrameOptions), ContentTypeNosniff: on(s.ContentTypeNosniff), ReferrerPolicy: types.StringPointerValue(s.ReferrerPolicy),
				ContentSecurityPolicy: types.StringPointerValue(s.ContentSecurityPolicy), PermissionsPolicy: types.StringPointerValue(s.PermissionsPolicy),
			}
		}
	}
	if a.Type == platform.MiddlewareCompress {
		m.Compress = &middlewareCompressModel{MinResponseBodyBytes: types.Int64Null()}
		if a.Compress != nil {
			m.Compress.MinResponseBodyBytes = intValue(a.Compress.MinResponseBodyBytes)
		}
	}
}

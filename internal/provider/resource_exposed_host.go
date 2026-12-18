// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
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

// A host that is accepted but not in place yet is looked at again this often,
// for this long.
var (
	exposurePollInterval = 5 * time.Second
	exposureWait         = 3 * time.Minute
)

type exposedHostResource struct{ api *platform.Client }

type exposedHostTargetModel struct {
	Address            types.String `tfsdk:"address"`
	Port               types.Int64  `tfsdk:"port"`
	Scheme             types.String `tfsdk:"scheme"`
	InsecureSkipVerify types.Bool   `tfsdk:"insecure_skip_verify"`
}

type exposedHostBasicAuthModel struct {
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
}

type exposedHostModel struct {
	ID         types.String               `tfsdk:"id"`
	Host       types.String               `tfsdk:"host"`
	Target     *exposedHostTargetModel    `tfsdk:"target"`
	TLS        types.String               `tfsdk:"tls"`
	BasicAuth  *exposedHostBasicAuthModel `tfsdk:"basic_auth"`
	Status     types.String               `tfsdk:"status"`
	DNSManaged types.Bool                 `tfsdk:"dns_managed"`
	DNSTarget  types.List                 `tfsdk:"dns_target"`
	Domain     types.String               `tfsdk:"domain"`
}

func NewExposedHostResource() resource.Resource { return &exposedHostResource{} }

func (r *exposedHostResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_exposed_host"
}

func (r *exposedHostResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A host name that is reachable from the internet, and the address in the tenant's private network its traffic goes to. " +
			"The platform routes the host, obtains and renews its certificate and, for a name under the tenant's platform domain or in an active zone of its own (`rso_dns_zone`), keeps its DNS record. " +
			"For a host of a verified domain (`rso_domain_verification`) whose DNS is hosted elsewhere, point the host at `dns_target` yourself. " +
			"A host has one holder: a name somebody else published is refused.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The host name."},
			"host": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "The full host name in lower case without a trailing dot: a name under the tenant's platform domain, or at or below a verified domain of its own. Changing it publishes another host.",
			},
			"target": schema.SingleNestedAttribute{
				Required:            true,
				MarkdownDescription: "Where the host's traffic goes. It can be changed in place.",
				Attributes: map[string]schema.Attribute{
					"address": schema.StringAttribute{Required: true, MarkdownDescription: "An IPv4 address in the tenant's own private network, for example an instance or a load balancer."},
					"port":    schema.Int64Attribute{Required: true, MarkdownDescription: "Port of the target, 1 to 65535."},
					"scheme":  schema.StringAttribute{Required: true, MarkdownDescription: "How the platform talks to the target: `HTTP` or `HTTPS`."},
					"insecure_skip_verify": schema.BoolAttribute{
						Optional: true, Computed: true,
						MarkdownDescription: "For an `HTTPS` target: `true` accepts whatever certificate the target presents (self-signed, or for another name), the usual case for an address inside your network; " +
							"`false` verifies it against the public authorities. A new host with an `HTTPS` target has to say; left out later, the host keeps the setting it has. Ignored for `HTTP`.",
					},
				},
			},
			"tls": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(platform.ExposureTLSAuto),
				MarkdownDescription: "`AUTO` (default): the platform obtains and renews a certificate for the host. `NONE`: the host is served over plain HTTP.",
			},
			"basic_auth": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Make visitors sign in with a user name and a password. Removing the block removes the sign-in.",
				Attributes: map[string]schema.Attribute{
					"username": schema.StringAttribute{Required: true, MarkdownDescription: "User name: 1 to 64 letters, digits, dots, dashes, underscores or `@`."},
					"password": schema.StringAttribute{Required: true, Sensitive: true, MarkdownDescription: "Password, 8 to 256 characters. It is sent to the platform and never read back."},
				},
			},
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "`ACTIVE`, or `PENDING` while a change is being put in place."},
			"dns_managed": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the platform keeps the host's DNS record. `false` for a host of a domain of your own whose DNS is hosted elsewhere.",
			},
			"dns_target": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "For a host whose DNS record you keep yourself: what to point it at, a host name for a CNAME record or addresses for A records. Empty when the platform keeps the record.",
			},
			"domain": schema.StringAttribute{Computed: true, MarkdownDescription: "The domain of the tenant's own the host is under, if any."},
		},
	}
}

func (r *exposedHostResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func oneOf(diags *diag.Diagnostics, at path.Path, value types.String, allowed ...string) {
	if value.IsNull() || value.IsUnknown() {
		return
	}
	for _, a := range allowed {
		if value.ValueString() == a {
			return
		}
	}
	diags.AddAttributeError(at, "Invalid value", fmt.Sprintf("%q is not one of %v.", value.ValueString(), allowed))
}

func (r *exposedHostResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg exposedHostModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkHostName(&resp.Diagnostics, "host", cfg.Host)
	oneOf(&resp.Diagnostics, path.Root("tls"), cfg.TLS, platform.ExposureTLSAuto, platform.ExposureTLSNone)
	if cfg.Target != nil {
		oneOf(&resp.Diagnostics, path.Root("target").AtName("scheme"), cfg.Target.Scheme, platform.ExposureHTTP, platform.ExposureHTTPS)
		if cfg.Target.Scheme.ValueString() == platform.ExposureHTTP && cfg.Target.InsecureSkipVerify.ValueBool() {
			resp.Diagnostics.AddAttributeError(path.Root("target").AtName("insecure_skip_verify"), "Invalid value",
				"insecure_skip_verify is about the certificate of an HTTPS target; leave it out for scheme HTTP.")
		}
	}
}

// input builds the request. Whether an HTTPS target's certificate is checked
// is only sent when the configuration says so: left out, a host keeps its
// setting, and the platform asks a new HTTPS host to choose.
func (m *exposedHostModel) input(configured *exposedHostModel, hadBasicAuth bool) platform.ExposeHostInput {
	in := platform.ExposeHostInput{
		Host: m.Host.ValueString(),
		Target: platform.ExposureTarget{
			Address: m.Target.Address.ValueString(), Port: int(m.Target.Port.ValueInt64()), Scheme: m.Target.Scheme.ValueString(),
		},
		TLS: m.TLS.ValueString(),
	}
	if configured.Target != nil && !configured.Target.InsecureSkipVerify.IsNull() && !configured.Target.InsecureSkipVerify.IsUnknown() {
		skip := configured.Target.InsecureSkipVerify.ValueBool()
		in.Target.InsecureSkipVerify = &skip
	}
	switch {
	case m.BasicAuth != nil:
		in.BasicAuth = &platform.ExposureBasicAuth{Username: m.BasicAuth.Username.ValueString(), Password: m.BasicAuth.Password.ValueString()}
	case hadBasicAuth:
		in.RemoveBasicAuth = true
	}
	return in
}

// set takes over what the platform answers. The password cannot be read
// back, so basic_auth stays as configured, unless the host has no sign-in.
func (m *exposedHostModel) set(a *platform.Exposure) {
	m.ID = types.StringValue(a.Host)
	m.Host = types.StringValue(a.Host)
	m.Status = types.StringValue(a.Status)
	m.TLS = types.StringValue(a.TLS)
	m.DNSManaged = types.BoolValue(a.DNSManaged)
	targets := make([]attr.Value, 0, len(a.DNSTarget))
	for _, target := range a.DNSTarget {
		targets = append(targets, types.StringValue(target))
	}
	m.DNSTarget = types.ListValueMust(types.StringType, targets)
	m.Domain = types.StringPointerValue(a.Domain)
	m.Target = nil
	if a.Target != nil {
		skip := false
		if a.Target.InsecureSkipVerify != nil {
			skip = *a.Target.InsecureSkipVerify
		}
		m.Target = &exposedHostTargetModel{
			Address: types.StringValue(a.Target.Address), Port: types.Int64Value(int64(a.Target.Port)),
			Scheme: types.StringValue(a.Target.Scheme), InsecureSkipVerify: types.BoolValue(skip),
		}
	}
	switch {
	case a.BasicAuthUser == nil:
		m.BasicAuth = nil
	case m.BasicAuth != nil:
		m.BasicAuth.Username = types.StringValue(*a.BasicAuthUser)
	}
}

// settle waits for a host that was accepted but is not in place yet. A host
// that is still pending afterwards is kept, with a warning: the platform
// goes on trying.
func (r *exposedHostResource) settle(ctx context.Context, exposure *platform.Exposure, diags *diag.Diagnostics) *platform.Exposure {
	deadline := time.Now().Add(exposureWait)
	for exposure.Status == platform.ExposurePending && time.Now().Before(deadline) {
		if err := sleep(ctx, exposurePollInterval); err != nil {
			break
		}
		next, err := r.api.GetExposure(ctx, exposure.Host, "")
		if err != nil {
			apiError(diags, "read the published host while it is put in place", err)
			return exposure
		}
		exposure = next
	}
	if exposure.Status == platform.ExposurePending {
		diags.AddWarning("Host is still being published", fmt.Sprintf(
			"%s was accepted but is not in place after %s. The platform keeps trying; run plan again to see its status.", exposure.Host, exposureWait))
	}
	return exposure
}

func (r *exposedHostResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, cfg exposedHostModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	exposure, err := r.api.ExposeHost(ctx, plan.input(&cfg, false))
	if err != nil {
		apiError(&resp.Diagnostics, "publish the host", err)
		return
	}
	plan.set(exposure)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if exposure.Status == platform.ExposurePending {
		plan.set(r.settle(ctx, exposure, &resp.Diagnostics))
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *exposedHostResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state exposedHostModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	exposure, err := r.api.GetExposure(ctx, state.ID.ValueString(), "")
	if platform.IsNotFound(err) || (err == nil && exposure.Host == "") {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the published host", err)
		return
	}
	state.set(exposure)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *exposedHostResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, cfg, state exposedHostModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	exposure, err := r.api.ExposeHost(ctx, plan.input(&cfg, state.BasicAuth != nil))
	if err != nil {
		apiError(&resp.Diagnostics, "change the published host", err)
		return
	}
	plan.set(r.settle(ctx, exposure, &resp.Diagnostics))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *exposedHostResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state exposedHostModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.UnexposeHost(ctx, state.ID.ValueString(), "")
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "withdraw the host", err)
	}
}

func (r *exposedHostResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

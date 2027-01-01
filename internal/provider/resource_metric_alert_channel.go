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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type metricAlertChannelResource struct{ api *platform.Client }

type metricAlertChannelModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Type        types.String `tfsdk:"type"`
	URL         types.String `tfsdk:"url"`
	Secret      types.String `tfsdk:"secret"`
	Recipients  types.Set    `tfsdk:"recipients"`
	Enabled     types.Bool   `tfsdk:"enabled"`
	Destination types.String `tfsdk:"destination"`
}

func NewMetricAlertChannelResource() resource.Resource { return &metricAlertChannelResource{} }

func (r *metricAlertChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_metric_alert_channel"
}

func (r *metricAlertChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Where metric alert rules are announced: a webhook or email. A rule names its channels in `channel_ids`.\n\n" +
			"Everything but the type changes in place. Destroying a channel leaves the rules, which then no longer name it. " +
			"`rso alert channel test` and the console send a test notification.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Id of the channel."},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "Name of the channel."},
			"type": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "`WEBHOOK` or `EMAIL`. Changing it creates a new channel."},
			"url": schema.StringAttribute{Optional: true, Sensitive: true,
				MarkdownDescription: "For `WEBHOOK`, required: the `https` URL that gets a POST, on a public host. Redirects are not followed. " +
					"It is not read back: only `destination` is."},
			"secret": schema.StringAttribute{Optional: true, Sensitive: true,
				MarkdownDescription: "For `WEBHOOK`: 16 to 256 characters the requests are signed with (`X-RSO-Signature`). Its value is not read back, only whether there is one."},
			"recipients": schema.SetAttribute{Optional: true, ElementType: types.StringType,
				MarkdownDescription: "For `EMAIL`, required: email addresses of members of the tenant."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Set to `false` to keep the channel but send nothing to it. Default `true`."},
			"destination": schema.StringAttribute{Computed: true, MarkdownDescription: "Scheme, host and port of a webhook; null for email."},
		},
	}
}

func (r *metricAlertChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *metricAlertChannelResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg metricAlertChannelModel
	diags := &resp.Diagnostics
	diags.Append(req.Config.Get(ctx, &cfg)...)
	if diags.HasError() {
		return
	}
	checkOneOf(diags, path.Root("type"), cfg.Type, platform.AlertChannelWebhook, platform.AlertChannelEmail)
	refuse := func(attribute, why string) {
		diags.AddAttributeError(path.Root(attribute), "Channel not complete", why)
	}
	switch cfg.Type.ValueString() {
	case platform.AlertChannelWebhook:
		if cfg.URL.IsNull() {
			refuse("url", "A WEBHOOK channel needs a url.")
		}
		if known(cfg.URL) && !strings.HasPrefix(strings.ToLower(cfg.URL.ValueString()), "https://") {
			refuse("url", "url must start with https://.")
		}
		if !cfg.Recipients.IsNull() {
			refuse("recipients", "Only an EMAIL channel has recipients.")
		}
		if n := len(cfg.Secret.ValueString()); known(cfg.Secret) && (n < 16 || n > 256) {
			refuse("secret", "secret is 16 to 256 characters. Leave it out to send unsigned requests.")
		}
	case platform.AlertChannelEmail:
		if cfg.Recipients.IsNull() || (known(cfg.Recipients) && len(cfg.Recipients.Elements()) == 0) {
			refuse("recipients", "An EMAIL channel needs recipients.")
		}
		if !cfg.URL.IsNull() {
			refuse("url", "Only a WEBHOOK channel has a url.")
		}
		if !cfg.Secret.IsNull() {
			refuse("secret", "Only a WEBHOOK channel has a secret.")
		}
	}
}

func (m *metricAlertChannelModel) recipients(ctx context.Context, diags *diag.Diagnostics) []string {
	var recipients []string
	if known(m.Recipients) {
		diags.Append(m.Recipients.ElementsAs(ctx, &recipients, false)...)
	}
	return recipients
}

// set takes over what the platform shows. The URL and the secret stay as they
// are, except a secret that is no longer there.
func (m *metricAlertChannelModel) set(ctx context.Context, diags *diag.Diagnostics, c *platform.MetricAlertChannel) {
	m.ID, m.Name, m.Type = types.StringValue(c.ID), types.StringValue(c.Name), types.StringValue(c.Type)
	m.Enabled, m.Destination = types.BoolValue(c.Enabled), types.StringPointerValue(c.Destination)
	if !c.HasSecret {
		m.Secret = types.StringNull()
	}
	m.Recipients = types.SetNull(types.StringType)
	if c.Type == platform.AlertChannelEmail {
		recipients, d := types.SetValueFrom(ctx, types.StringType, append([]string{}, c.Recipients...))
		diags.Append(d...)
		m.Recipients = recipients
	}
}

func (r *metricAlertChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan metricAlertChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	recipients := plan.recipients(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateMetricAlertChannel(ctx, platform.MetricAlertChannelInput{
		Name: plan.Name.ValueString(), Type: plan.Type.ValueString(), URL: plan.URL.ValueString(), Secret: plan.Secret.ValueString(),
		Recipients: recipients, Enabled: plan.Enabled.ValueBool(),
	})
	if err != nil {
		apiError(&resp.Diagnostics, "create the notification channel", err)
		return
	}
	plan.ID, plan.Destination = types.StringValue(created.ID), types.StringPointerValue(created.Destination)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *metricAlertChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state metricAlertChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	channel, err := r.api.GetMetricAlertChannel(ctx, state.ID.ValueString())
	if isGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the notification channel", err)
		return
	}
	state.set(ctx, &resp.Diagnostics, channel)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *metricAlertChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state metricAlertChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	recipients := plan.recipients(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	change := platform.MetricAlertChannelUpdate{Name: plan.Name.ValueStringPointer(), Enabled: plan.Enabled.ValueBoolPointer(), Recipients: recipients}
	if !plan.URL.Equal(state.URL) {
		change.URL = plan.URL.ValueStringPointer()
	}
	if !plan.Secret.Equal(state.Secret) {
		secret := plan.Secret.ValueString() // empty removes it
		change.Secret = &secret
	}
	updated, err := r.api.UpdateMetricAlertChannel(ctx, state.ID.ValueString(), change)
	if err != nil {
		apiError(&resp.Diagnostics, "update the notification channel", err)
		return
	}
	plan.Destination = types.StringPointerValue(updated.Destination)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *metricAlertChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state metricAlertChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.api.DeleteMetricAlertChannel(ctx, state.ID.ValueString()); err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "delete the notification channel", err)
	}
}

func (r *metricAlertChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

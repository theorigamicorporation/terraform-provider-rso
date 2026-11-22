// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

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

type queueWebhookResource struct{ api *platform.Client }

type queueWebhookModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Topic           types.String `tfsdk:"topic"`
	Filter          types.String `tfsdk:"filter"`
	Queue           types.String `tfsdk:"queue"`
	URL             types.String `tfsdk:"url"`
	Secret          types.String `tfsdk:"secret"`
	Headers         types.Map    `tfsdk:"headers"`
	Enabled         types.Bool   `tfsdk:"enabled"`
	DeadLetterQueue types.String `tfsdk:"dead_letter_queue"`
}

func NewQueueWebhookResource() resource.Resource { return &queueWebhookResource{} }

func (r *queueWebhookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_queue_webhook"
}

func (r *queueWebhookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Push delivery: every message of a topic (matching the filter) or of a queue is POSTed to a URL.\n\n" +
			"A 2xx answer is success; anything else is retried with growing pauses and finally moved to the webhook's " +
			"dead-letter queue. Delivery is at least once: the same message can arrive twice, with the same " +
			"`X-RSO-Delivery-Id`. With a `secret`, each request carries an HMAC-SHA256 signature over the timestamp and " +
			"the body.\n\n" +
			"Set exactly one of `topic` and `queue`. The URL must be `https` and resolve to a public address.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, MarkdownDescription: "Same as `name`.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "Webhook name, unique within the tenant, up to 38 characters.", PlanModifiers: replace},
			"topic": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Topic whose messages are delivered. `rso-events` carries the platform's events for the tenant."},
			"filter": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "With `topic`: pattern on the routing key (`*` one word, `#` any number). Every message when unset."},
			"queue": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Queue whose messages are delivered, as an alternative to `topic`. The webhook then consumes the queue."},
			"url": schema.StringAttribute{Required: true, MarkdownDescription: "Where to POST each message."},
			"secret": schema.StringAttribute{Optional: true, Sensitive: true,
				MarkdownDescription: "Signing secret. Never read back from the platform."},
			"headers": schema.MapAttribute{Optional: true, Sensitive: true, ElementType: types.StringType,
				MarkdownDescription: "Static headers sent with every request, for example an `Authorization` header. Never read back."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Set to `false` to stop delivery; messages wait in the meantime."},
			"dead_letter_queue": schema.StringAttribute{Computed: true,
				MarkdownDescription: "Queue that collects the messages that could not be delivered.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *queueWebhookResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *queueWebhookResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg queueWebhookModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Topic.IsUnknown() || cfg.Queue.IsUnknown() {
		return
	}
	if cfg.Topic.IsNull() == cfg.Queue.IsNull() {
		resp.Diagnostics.AddError("Invalid source", "Set exactly one of topic and queue.")
	}
	if !cfg.Filter.IsNull() && cfg.Topic.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("filter"), "Invalid filter", "filter only applies to a topic.")
	}
}

// webhookHeaders reads the headers map; nil when there are none.
func webhookHeaders(ctx context.Context, headers types.Map, diags *diag.Diagnostics) map[string]string {
	if headers.IsNull() || headers.IsUnknown() {
		return nil
	}
	values := map[string]string{}
	diags.Append(headers.ElementsAs(ctx, &values, false)...)
	return values
}

func (r *queueWebhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan queueWebhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	headers := webhookHeaders(ctx, plan.Headers, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	hook, err := r.api.CreateWebhook(ctx, platform.WebhookInput{
		Name: plan.Name.ValueString(), URL: plan.URL.ValueString(),
		Topic: plan.Topic.ValueString(), Filter: plan.Filter.ValueString(), Queue: plan.Queue.ValueString(),
		Secret: plan.Secret.ValueString(), Headers: headers,
	})
	if err != nil {
		apiError(&resp.Diagnostics, "create the webhook", err)
		return
	}
	plan.ID = plan.Name
	plan.DeadLetterQueue = types.StringValue(hook.DeadLetterQueue)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	// A webhook is created enabled; switch it off when asked to.
	if !plan.Enabled.ValueBool() {
		off := false
		if _, err := r.api.UpdateWebhook(ctx, plan.Name.ValueString(), platform.WebhookUpdate{Enabled: &off}); err != nil {
			apiError(&resp.Diagnostics, "disable the webhook", err)
		}
	}
}

func (r *queueWebhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state queueWebhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	w, err := r.api.GetWebhook(ctx, state.Name.ValueString())
	if platform.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the webhook", err)
		return
	}
	state.ID = state.Name
	state.Topic, state.Queue = stringOrNull(w.Topic), stringOrNull(w.Queue)
	// The platform reports "#" for an unset filter; keep an unset one unset.
	if !state.Filter.IsNull() || w.Filter != "#" {
		state.Filter = stringOrNull(w.Filter)
	}
	state.URL = types.StringValue(w.URL)
	state.Enabled = types.BoolValue(w.Enabled)
	state.DeadLetterQueue = types.StringValue(w.DeadLetterQueue)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *queueWebhookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan queueWebhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	headers := webhookHeaders(ctx, plan.Headers, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	// An empty secret removes it, and the header set is replaced as a whole.
	url, secret, enabled := plan.URL.ValueString(), plan.Secret.ValueString(), plan.Enabled.ValueBool()
	_, err := r.api.UpdateWebhook(ctx, plan.Name.ValueString(), platform.WebhookUpdate{
		URL: &url, Secret: &secret, Headers: headers, ReplaceHeaders: true, Enabled: &enabled,
	})
	if err != nil {
		apiError(&resp.Diagnostics, "update the webhook", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *queueWebhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state queueWebhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteWebhook(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the webhook", err)
	}
}

func (r *queueWebhookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type topicSubscriptionResource struct{ api *platform.Client }

type topicSubscriptionModel struct {
	ID     types.String `tfsdk:"id"`
	Topic  types.String `tfsdk:"topic"`
	Queue  types.String `tfsdk:"queue"`
	Filter types.String `tfsdk:"filter"`
}

func NewTopicSubscriptionResource() resource.Resource { return &topicSubscriptionResource{} }

func (r *topicSubscriptionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_topic_subscription"
}

func (r *topicSubscriptionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Delivers a topic's messages into a queue. Every argument forces a new subscription.\n\n" +
			"To push a topic's messages to a URL use `rso_queue_webhook`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Subscription id, derived from the topic, the queue and the filter.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"topic": schema.StringAttribute{Required: true, MarkdownDescription: "Topic to read from. `rso-events` carries the platform's events for the tenant.", PlanModifiers: replace},
			"queue": schema.StringAttribute{Required: true, MarkdownDescription: "Queue that receives the messages.", PlanModifiers: replace},
			"filter": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("#"),
				MarkdownDescription: "Pattern on the routing key a message was published with: dot-separated words, " +
					"`*` for exactly one word, `#` for any number. Defaults to `#`, every message.",
				PlanModifiers: replace,
			},
		},
	}
}

func (r *topicSubscriptionResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *topicSubscriptionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan topicSubscriptionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sub, err := r.api.SubscribeQueue(ctx, plan.Topic.ValueString(), plan.Queue.ValueString(), plan.Filter.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "create the subscription", err)
		return
	}
	plan.ID = types.StringValue(sub.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if err := r.api.WaitSubscriptionReady(ctx, plan.Topic.ValueString(), sub.ID, platform.WaitOptions{}); err != nil {
		apiError(&resp.Diagnostics, "wait for the subscription", err)
	}
}

func (r *topicSubscriptionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state topicSubscriptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// After an import only the id is known.
	sub, err := r.api.FindSubscription(ctx, state.Topic.ValueString(), state.ID.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the subscription", err)
		return
	}
	if sub == nil || sub.Queue == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	state.Topic = types.StringValue(sub.Topic)
	state.Queue = types.StringValue(sub.Queue)
	state.Filter = types.StringValue(sub.Filter)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is never called: every argument forces replacement.
func (r *topicSubscriptionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan topicSubscriptionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *topicSubscriptionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state topicSubscriptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteSubscription(ctx, state.ID.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the subscription", err)
	}
}

func (r *topicSubscriptionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	if strings.TrimSpace(req.ID) == "" {
		resp.Diagnostics.AddError("Missing id", "Import a subscription by its id, shown by the console and the API.")
	}
}

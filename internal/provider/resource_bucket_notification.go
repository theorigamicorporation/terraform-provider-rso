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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type bucketNotificationResource struct{ api *platform.Client }

type bucketNotificationModel struct {
	ID         types.String `tfsdk:"id"`
	Bucket     types.String `tfsdk:"bucket"`
	Events     types.Set    `tfsdk:"events"`
	KeyPrefix  types.String `tfsdk:"key_prefix"`
	KeySuffix  types.String `tfsdk:"key_suffix"`
	Queue      types.String `tfsdk:"queue"`
	Topic      types.String `tfsdk:"topic"`
	RoutingKey types.String `tfsdk:"routing_key"`
}

func NewBucketNotificationResource() resource.Resource { return &bucketNotificationResource{} }

func (r *bucketNotificationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bucket_notification"
}

func (r *bucketNotificationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sends a message to a queue or a topic when objects in a bucket are created or removed, " +
			"for example to process every upload.\n\n" +
			"The message has the S3 event notification shape (`Records[0].eventName` is `ObjectCreated:Put`, " +
			"`ObjectCreated:CompleteMultipartUpload` or `ObjectRemoved:Delete`). Delivery is at least once, and events " +
			"of different keys can arrive out of order. Objects that already exist are not announced.\n\n" +
			"Set exactly one of `queue` and `topic`. Every argument forces a new notification.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Notification id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"bucket": schema.StringAttribute{Required: true, MarkdownDescription: "Bucket name, as in `rso_bucket.name`.", PlanModifiers: replace},
			"events": schema.SetAttribute{Required: true, ElementType: types.StringType,
				MarkdownDescription: "Which changes to announce: `CREATED`, `REMOVED` or both.",
				PlanModifiers:       []planmodifier.Set{setplanmodifier.RequiresReplace()}},
			"key_prefix": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""),
				MarkdownDescription: "Only objects whose key starts with this.", PlanModifiers: replace},
			"key_suffix": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""),
				MarkdownDescription: "Only objects whose key ends with this, for example `.jpg`.", PlanModifiers: replace},
			"queue":       schema.StringAttribute{Optional: true, MarkdownDescription: "Queue that receives the messages.", PlanModifiers: replace},
			"topic":       schema.StringAttribute{Optional: true, MarkdownDescription: "Topic that receives the messages, as an alternative to `queue`.", PlanModifiers: replace},
			"routing_key": schema.StringAttribute{Optional: true, MarkdownDescription: "With `topic`: the routing key the messages are published with.", PlanModifiers: replace},
		},
	}
}

func (r *bucketNotificationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *bucketNotificationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg bucketNotificationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Topic.IsUnknown() || cfg.Queue.IsUnknown() {
		return
	}
	if cfg.Topic.IsNull() == cfg.Queue.IsNull() {
		resp.Diagnostics.AddError("Invalid target", "Set exactly one of queue and topic.")
	}
}

func (r *bucketNotificationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bucketNotificationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	var events []string
	resp.Diagnostics.Append(plan.Events.ElementsAs(ctx, &events, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateBucketNotification(ctx, platform.BucketNotificationInput{
		Bucket: plan.Bucket.ValueString(), Events: events,
		KeyPrefix: plan.KeyPrefix.ValueString(), KeySuffix: plan.KeySuffix.ValueString(),
		Queue: plan.Queue.ValueString(), Topic: plan.Topic.ValueString(), RoutingKey: plan.RoutingKey.ValueString(),
	})
	if err != nil {
		apiError(&resp.Diagnostics, "create the bucket notification", err)
		return
	}
	plan.ID = types.StringValue(created.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketNotificationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketNotificationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	n, err := r.api.FindBucketNotification(ctx, state.Bucket.ValueString(), state.ID.ValueString())
	if platform.IsNotFound(err) { // the bucket itself is gone
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the bucket notification", err)
		return
	}
	if n != nil {
		events, d := types.SetValueFrom(ctx, types.StringType, n.Events)
		resp.Diagnostics.Append(d...)
		state.Events = events
		state.KeyPrefix, state.KeySuffix = types.StringValue(n.KeyPrefix), types.StringValue(n.KeySuffix)
		state.Queue, state.Topic, state.RoutingKey = stringOrNull(n.Queue), stringOrNull(n.Topic), stringOrNull(n.RoutingKey)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}
	resp.State.RemoveResource(ctx)
}

// Update is never called: every argument forces replacement.
func (r *bucketNotificationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan bucketNotificationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketNotificationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state bucketNotificationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteBucketNotification(ctx, state.Bucket.ValueString(), state.ID.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the bucket notification", err)
	}
}

// ImportState takes "<bucket>/<id>".
func (r *bucketNotificationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	bucket, id, ok := strings.Cut(req.ID, "/")
	if !ok || bucket == "" || id == "" {
		resp.Diagnostics.AddError("Invalid import id", "Use <bucket>/<notification id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("bucket"), bucket)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

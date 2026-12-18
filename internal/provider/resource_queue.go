// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// queueLike is the shared implementation of rso_queue and rso_topic: both are
// a name, created and deleted by name, and listed with a status.
type queueLike struct {
	api *platform.Client
	// typeSuffix is "_queue" or "_topic"; noun is used in messages.
	typeSuffix, noun, description string
	topic                         bool
}

type queueLikeModel struct {
	ID     types.String `tfsdk:"id"`
	Name   types.String `tfsdk:"name"`
	Status types.String `tfsdk:"status"`
}

func NewQueueResource() resource.Resource {
	return &queueLike{
		typeSuffix: "_queue", noun: "queue",
		description: "A durable message queue in the tenant's own virtual host.\n\n" +
			"Publish and receive over HTTP with a console token, or over AMQP from inside the cluster with an " +
			"`rso_queue_credential`. Feed it from a topic with `rso_topic_subscription`, push its messages to a URL " +
			"with `rso_queue_webhook`.\n\n" +
			"~> Destroying a queue discards the messages in it.",
	}
}

func NewTopicResource() resource.Resource {
	return &queueLike{
		typeSuffix: "_topic", noun: "topic", topic: true,
		description: "A topic: a message published to it is copied to every subscription whose filter matches the " +
			"message's routing key. Subscribe queues with `rso_topic_subscription` and URLs with `rso_queue_webhook`.",
	}
}

func (r *queueLike) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.typeSuffix
}

func (r *queueLike) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: r.description,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Same as `name`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Name, unique within the tenant: lowercase letters, digits and single dashes, " +
					"up to 50 characters. Names starting with `rso-` are reserved for the platform.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "`READY` once the platform has created it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *queueLike) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

// find returns the object's status, and false when the tenant has no such object.
func (r *queueLike) find(ctx context.Context, name string) (platform.Status, bool, error) {
	if r.topic {
		t, err := r.api.FindTopic(ctx, name)
		if err != nil || t == nil {
			return "", false, err
		}
		return t.Status, true, nil
	}
	q, err := r.api.FindQueue(ctx, name)
	if err != nil || q == nil {
		return "", false, err
	}
	return q.Status, true, nil
}

func (r *queueLike) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan queueLikeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()
	var err error
	if r.topic {
		_, err = r.api.CreateTopic(ctx, name)
	} else {
		_, err = r.api.CreateQueue(ctx, name)
	}
	if err != nil {
		apiError(&resp.Diagnostics, "create the "+r.noun, err)
		return
	}
	plan.ID = types.StringValue(name)
	plan.Status = types.StringValue("READY")
	// Saved before the wait, so a queue that never becomes ready is still tracked.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if r.topic {
		err = r.api.WaitTopicReady(ctx, name, platform.WaitOptions{})
	} else {
		err = r.api.WaitQueueReady(ctx, name, platform.WaitOptions{})
	}
	if err != nil {
		apiError(&resp.Diagnostics, "wait for the "+r.noun, err)
	}
}

func (r *queueLike) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state queueLikeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	st, found, err := r.find(ctx, state.Name.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the "+r.noun, err)
		return
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	state.ID = state.Name
	state.Status = types.StringValue(string(st))
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is never called: the only argument forces replacement.
func (r *queueLike) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan queueLikeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *queueLike) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state queueLikeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var err error
	if r.topic {
		err = r.api.DeleteTopic(ctx, state.Name.ValueString())
	} else {
		err = r.api.DeleteQueue(ctx, state.Name.ValueString())
	}
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the "+r.noun, err)
	}
}

func (r *queueLike) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

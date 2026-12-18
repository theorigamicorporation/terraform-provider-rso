// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type scheduledMessageResource struct{ api *platform.Client }

type scheduledMessageModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Schedule    types.String `tfsdk:"schedule"`
	Queue       types.String `tfsdk:"queue"`
	Topic       types.String `tfsdk:"topic"`
	RoutingKey  types.String `tfsdk:"routing_key"`
	Body        types.String `tfsdk:"body"`
	ContentType types.String `tfsdk:"content_type"`
	Enabled     types.Bool   `tfsdk:"enabled"`
}

func NewScheduledMessageResource() resource.Resource { return &scheduledMessageResource{} }

func (r *scheduledMessageResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduled_message"
}

func (r *scheduledMessageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Publishes a fixed message to a queue or a topic on a cron schedule.\n\n" +
			"Each occurrence is published at least once; after downtime one late message is sent and the schedule " +
			"continues. Set exactly one of `queue` and `topic`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Same as `name`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "Name, unique within the tenant.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"schedule": schema.StringAttribute{Required: true,
				MarkdownDescription: "Five-field cron expression (minute hour day month weekday), in UTC."},
			"queue":        schema.StringAttribute{Optional: true, MarkdownDescription: "Queue to publish to."},
			"topic":        schema.StringAttribute{Optional: true, MarkdownDescription: "Topic to publish to, as an alternative to `queue`."},
			"routing_key":  schema.StringAttribute{Optional: true, MarkdownDescription: "With `topic`: the routing key subscriptions filter on."},
			"body":         schema.StringAttribute{Required: true, MarkdownDescription: "The message body."},
			"content_type": schema.StringAttribute{Optional: true, MarkdownDescription: "Content type of the body, for example `application/json`."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Set to `false` to pause the schedule."},
		},
	}
}

func (r *scheduledMessageResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *scheduledMessageResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg scheduledMessageModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Topic.IsUnknown() || cfg.Queue.IsUnknown() {
		return
	}
	if cfg.Topic.IsNull() == cfg.Queue.IsNull() {
		resp.Diagnostics.AddError("Invalid target", "Set exactly one of queue and topic.")
	}
}

func scheduledMessageInput(m scheduledMessageModel) platform.ScheduledMessageInput {
	return platform.ScheduledMessageInput{
		Name: m.Name.ValueString(), Schedule: m.Schedule.ValueString(), Body: m.Body.ValueString(),
		Queue: m.Queue.ValueString(), Topic: m.Topic.ValueString(), RoutingKey: m.RoutingKey.ValueString(),
		ContentType: m.ContentType.ValueString(), Enabled: m.Enabled.ValueBool(),
	}
}

func (r *scheduledMessageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan scheduledMessageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.CreateScheduledMessage(ctx, scheduledMessageInput(plan)); err != nil {
		apiError(&resp.Diagnostics, "create the scheduled message", err)
		return
	}
	plan.ID = plan.Name
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *scheduledMessageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state scheduledMessageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m, err := r.api.GetScheduledMessage(ctx, state.Name.ValueString())
	if platform.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the scheduled message", err)
		return
	}
	state.ID = state.Name
	state.Schedule, state.Body = types.StringValue(m.Schedule), types.StringValue(m.Body)
	state.Queue, state.Topic = stringOrNull(m.Queue), stringOrNull(m.Topic)
	state.RoutingKey, state.ContentType = stringOrNull(m.RoutingKey), stringOrNull(m.ContentType)
	state.Enabled = types.BoolValue(m.Enabled)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scheduledMessageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan scheduledMessageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.UpdateScheduledMessage(ctx, scheduledMessageInput(plan)); err != nil {
		apiError(&resp.Diagnostics, "update the scheduled message", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *scheduledMessageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state scheduledMessageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteScheduledMessage(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the scheduled message", err)
	}
}

func (r *scheduledMessageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

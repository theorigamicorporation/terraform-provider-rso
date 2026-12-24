// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// The platform's limits for a backup schedule.
const (
	backupGapMinutes = 60
	backupKeepMost   = 30
)

var backupScheduleName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9 ._-]{0,48}[A-Za-z0-9])?$`)

type instanceBackupScheduleResource struct{ api *platform.Client }

type instanceBackupScheduleModel struct {
	ID        types.String `tfsdk:"id"`
	VMID      types.Int64  `tfsdk:"vmid"`
	Name      types.String `tfsdk:"name"`
	Schedule  types.String `tfsdk:"schedule"`
	KeepLast  types.Int64  `tfsdk:"keep_last"`
	Enabled   types.Bool   `tfsdk:"enabled"`
	CreatedAt types.String `tfsdk:"created_at"`
}

func NewInstanceBackupScheduleResource() resource.Resource { return &instanceBackupScheduleResource{} }

func (r *instanceBackupScheduleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance_backup_schedule"
}

func (r *instanceBackupScheduleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Backs an instance up on a cron schedule and keeps the newest backups. A schedule counts and deletes only the backups it made itself: " +
			"those made by hand or by another schedule are left alone.\n\n" +
			"**Destroy** deletes the schedule and keeps the backups it made. No schedule deletes them after that, and they are billed until you delete them. " +
			"The same goes for a change of `vmid`, which creates a new schedule.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Id of the schedule."},
			"vmid": schema.Int64Attribute{
				Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				MarkdownDescription: "The instance to back up, `rso_instance.<name>.vmid`. Changing it creates a new schedule.",
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Name, unique among the instance's schedules: 1 to 50 letters, digits, spaces, dots, dashes and underscores, " +
					"starting and ending with a letter or a digit.",
			},
			"schedule": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Five-field cron expression (minute hour day month weekday), in UTC, such as `30 2 * * *`. Numbers only, and at most one backup an hour.",
			},
			"keep_last": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(7),
				MarkdownDescription: "How many of its backups are kept, 1 to 30: once a new one is made, older ones are deleted. Default `7`. A lower number takes effect with the next backup.",
			},
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Set to `false` to keep the schedule but make no backups. Default `true`.",
			},
			"created_at": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "When the schedule was created."},
		},
	}
}

func (r *instanceBackupScheduleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *instanceBackupScheduleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg instanceBackupScheduleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(cfg.Name) && !backupScheduleName.MatchString(cfg.Name.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid name",
			"name must be 1 to 50 letters, digits, spaces, dots, dashes and underscores, starting and ending with a letter or a digit.")
	}
	if known(cfg.Schedule) {
		if err := checkCron(cfg.Schedule.ValueString(), backupGapMinutes); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("schedule"), "Invalid schedule", fmt.Sprintf("%q: %s.", cfg.Schedule.ValueString(), err))
		}
	}
	checkRange(&resp.Diagnostics, path.Root("keep_last"), cfg.KeepLast, 1, backupKeepMost, "keep_last")
}

func (m *instanceBackupScheduleModel) input() platform.InstanceBackupScheduleInput {
	return platform.InstanceBackupScheduleInput{
		InstanceID: int(m.VMID.ValueInt64()), Name: m.Name.ValueString(), Schedule: m.Schedule.ValueString(),
		KeepLast: int(m.KeepLast.ValueInt64()), Enabled: m.Enabled.ValueBool(),
	}
}

func (m *instanceBackupScheduleModel) set(a *platform.InstanceBackupSchedule) {
	m.ID, m.Name = types.StringValue(a.ID), types.StringValue(a.Name)
	// The platform keeps the expression with single spaces: one that differs
	// in nothing else stays as it was written.
	if m.Schedule.IsNull() || cronText(m.Schedule.ValueString()) != a.Schedule {
		m.Schedule = types.StringValue(a.Schedule)
	}
	m.KeepLast, m.Enabled = types.Int64Value(int64(a.KeepLast)), types.BoolValue(a.Enabled)
	m.CreatedAt = types.StringValue(a.CreatedAt)
}

func (r *instanceBackupScheduleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan instanceBackupScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateInstanceBackupSchedule(ctx, plan.input())
	if err != nil {
		apiError(&resp.Diagnostics, "create the backup schedule", err)
		return
	}
	plan.set(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *instanceBackupScheduleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state instanceBackupScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	schedules, err := r.api.ListInstanceBackupSchedules(ctx, int(state.VMID.ValueInt64()))
	if isGone(err) { // the instance, and its schedules with it
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the backup schedule", err)
		return
	}
	if schedules.Limit == 0 {
		// The list is empty then whether or not the schedule exists.
		resp.Diagnostics.AddError("Feature not enabled on this platform",
			"Could not read the backup schedule: the platform this provider is configured for does not offer backup schedules (any more), so it cannot say whether this one exists. "+
				"Ask the platform's operator to enable them, or remove the resource from the state.")
		return
	}
	for i := range schedules.Items {
		// An import may name the schedule instead of giving its id.
		if schedules.Items[i].ID == state.ID.ValueString() || (state.Name.IsNull() && schedules.Items[i].Name == state.ID.ValueString()) {
			state.set(&schedules.Items[i])
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *instanceBackupScheduleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan instanceBackupScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.api.UpdateInstanceBackupSchedule(ctx, plan.ID.ValueString(), plan.input())
	if err != nil {
		apiError(&resp.Diagnostics, "update the backup schedule", err)
		return
	}
	plan.set(updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *instanceBackupScheduleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state instanceBackupScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteInstanceBackupSchedule(ctx, int(state.VMID.ValueInt64()), state.ID.ValueString())
	if err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "delete the backup schedule", err)
	}
}

func (r *instanceBackupScheduleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	vmid, schedule, found := strings.Cut(req.ID, "/")
	id, err := strconv.ParseInt(vmid, 10, 64)
	if !found || err != nil || schedule == "" {
		resp.Diagnostics.AddError("Invalid import id", "Import a backup schedule by the instance's vmid and the schedule's name or id, such as 1001/nightly.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vmid"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), schedule)...)
}

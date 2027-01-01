// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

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

// alertMetrics are the metrics a rule can watch, per kind of resource.
var alertMetrics = map[string][]string{
	platform.AlertKindApp: {platform.AlertCPUPercent, platform.AlertMemoryPercent, platform.AlertErrorRatePercent,
		platform.AlertLatencyP95Seconds, platform.AlertRestarts},
	platform.AlertKindInstance: {platform.AlertCPUPercent, platform.AlertMemoryPercent},
	platform.AlertKindPostgres: {platform.AlertCPUPercent, platform.AlertMemoryPercent, platform.AlertDiskPercent, platform.AlertRestarts},
	platform.AlertKindVolume:   {platform.AlertDiskPercent},
}

// alertThresholds are the lowest and the highest threshold of a metric.
var alertThresholds = map[string][2]float64{
	platform.AlertCPUPercent: {1, 100}, platform.AlertMemoryPercent: {1, 100}, platform.AlertErrorRatePercent: {0.1, 100},
	platform.AlertLatencyP95Seconds: {0.001, 600}, platform.AlertRestarts: {0, 1000}, platform.AlertDiskPercent: {1, 100},
}

const (
	alertMinutesMost = 60
	alertNameLongest = 100
)

var (
	alertInstanceID   = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
	alertResourceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

type metricAlertRuleResource struct{ api *platform.Client }

type metricAlertRuleModel struct {
	ID              types.String  `tfsdk:"id"`
	Name            types.String  `tfsdk:"name"`
	Kind            types.String  `tfsdk:"kind"`
	ResourceID      types.String  `tfsdk:"resource_id"`
	Metric          types.String  `tfsdk:"metric"`
	Threshold       types.Float64 `tfsdk:"threshold"`
	DurationMinutes types.Int64   `tfsdk:"duration_minutes"`
	Enabled         types.Bool    `tfsdk:"enabled"`
	ChannelIDs      types.Set     `tfsdk:"channel_ids"`
}

func NewMetricAlertRuleResource() resource.Resource { return &metricAlertRuleResource{} }

func (r *metricAlertRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_metric_alert_rule"
}

func (r *metricAlertRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A rule that watches a metric of one resource. It fires when the metric stays above `threshold` for `duration_minutes`, " +
			"and the platform publishes an event when it starts and when it stops firing. The channels in `channel_ids` are told too.\n\n" +
			"| `kind` | `resource_id` | `metric` |\n| --- | --- | --- |\n" +
			"| `APP` | app name | `CPU_PERCENT`, `MEMORY_PERCENT`, `ERROR_RATE_PERCENT`, `LATENCY_P95_SECONDS`, `RESTARTS` |\n" +
			"| `VM` | `vmid` of the instance | `CPU_PERCENT`, `MEMORY_PERCENT` |\n" +
			"| `POSTGRES` | cluster name | `CPU_PERCENT`, `MEMORY_PERCENT`, `DISK_PERCENT`, `RESTARTS` |\n" +
			"| `VOLUME` | volume name | `DISK_PERCENT` |\n\n" +
			"Every argument can be changed in place. A rule does not notice that the resource it watches is gone: it has no data then, and does not fire. " +
			"Refer to the resource (`rso_app.web.name`) so that Terraform creates it first.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Id of the rule."},
			"name": schema.StringAttribute{Required: true,
				MarkdownDescription: "Name shown with the alert, at most 100 characters. It does not have to be unique."},
			"kind":        schema.StringAttribute{Required: true, MarkdownDescription: "What is watched: `APP`, `VM`, `POSTGRES` or `VOLUME`."},
			"resource_id": schema.StringAttribute{Required: true, MarkdownDescription: "Which one: the name of the app, PostgreSQL cluster or volume, or the `vmid` of the instance."},
			"metric":      schema.StringAttribute{Required: true, MarkdownDescription: "The metric; see the table above for what each kind has."},
			"threshold": schema.Float64Attribute{Required: true,
				MarkdownDescription: "The rule fires above this value: 1 to 100 for CPU, memory and disk, 0.1 to 100 for `ERROR_RATE_PERCENT`, " +
					"0.001 to 600 for `LATENCY_P95_SECONDS`, 0 to 1000 for `RESTARTS`."},
			"duration_minutes": schema.Int64Attribute{Required: true,
				MarkdownDescription: "How long the metric has to stay above the threshold, 1 to 60 minutes. For `RESTARTS`, the time in which the restarts are counted."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Set to `false` to keep the rule but stop evaluating it. Default `true`."},
			"channel_ids": schema.SetAttribute{Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Ids of the channels (`rso_metric_alert_channel`) that are told when the rule starts and stops firing. " +
					"Left out, channels chosen in the console are left alone; `[]` keeps the rule without any."},
		},
	}
}

func (r *metricAlertRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *metricAlertRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg metricAlertRuleModel
	diags := &resp.Diagnostics
	diags.Append(req.Config.Get(ctx, &cfg)...)
	if diags.HasError() {
		return
	}
	if known(cfg.Name) {
		name := cfg.Name.ValueString()
		if name == "" || strings.TrimSpace(name) != name || strings.ContainsFunc(name, unicode.IsControl) || len(utf16.Encode([]rune(name))) > alertNameLongest {
			diags.AddAttributeError(path.Root("name"), "Invalid name", "name must be 1 to 100 characters on one line, without a space at either end.")
		}
	}
	checkOneOf(diags, path.Root("kind"), cfg.Kind, platform.AlertKindApp, platform.AlertKindInstance, platform.AlertKindPostgres, platform.AlertKindVolume)
	metrics, kindKnown := alertMetrics[cfg.Kind.ValueString()]
	if kindKnown && known(cfg.Metric) && !slices.Contains(metrics, cfg.Metric.ValueString()) {
		diags.AddAttributeError(path.Root("metric"), "Metric not available",
			fmt.Sprintf("%q is not a metric of the kind %s. It has %s.", cfg.Metric.ValueString(), cfg.Kind.ValueString(), strings.Join(metrics, ", ")))
	}
	if kindKnown && known(cfg.ResourceID) {
		form, what := alertResourceName, "the name of the resource: lower-case letters, digits and dashes"
		if cfg.Kind.ValueString() == platform.AlertKindInstance {
			form, what = alertInstanceID, "the vmid of the instance"
		}
		if !form.MatchString(cfg.ResourceID.ValueString()) {
			diags.AddAttributeError(path.Root("resource_id"), "Invalid resource_id", fmt.Sprintf("%q is not %s.", cfg.ResourceID.ValueString(), what))
		}
	}
	if limits, ok := alertThresholds[cfg.Metric.ValueString()]; ok && known(cfg.Threshold) {
		if v := cfg.Threshold.ValueFloat64(); v < limits[0] || v > limits[1] {
			diags.AddAttributeError(path.Root("threshold"), "Value out of range",
				fmt.Sprintf("The threshold of %s is %g to %g, not %g.", cfg.Metric.ValueString(), limits[0], limits[1], v))
		}
	}
	checkRange(diags, path.Root("duration_minutes"), cfg.DurationMinutes, 1, alertMinutesMost, "duration_minutes")
}

func (m *metricAlertRuleModel) input() platform.MetricAlertRuleInput {
	return platform.MetricAlertRuleInput{
		Name: m.Name.ValueString(), Kind: m.Kind.ValueString(), ResourceID: m.ResourceID.ValueString(), Metric: m.Metric.ValueString(),
		Threshold: m.Threshold.ValueFloat64(), DurationMinutes: int(m.DurationMinutes.ValueInt64()), Enabled: m.Enabled.ValueBool(),
	}
}

// channels are the channels to send: nil leaves those of the rule as they are.
// before is null unless the configuration named them until now.
func (m *metricAlertRuleModel) channels(ctx context.Context, before types.Set, diags *diag.Diagnostics) []string {
	if m.ChannelIDs.IsNull() && before.IsNull() {
		return nil
	}
	ids := []string{}
	if known(m.ChannelIDs) {
		diags.Append(m.ChannelIDs.ElementsAs(ctx, &ids, false)...)
	}
	return ids
}

// readChannels takes over the channels of the rule, when the configuration
// names them or the rule is being imported.
func (m *metricAlertRuleModel) readChannels(ctx context.Context, a *platform.MetricAlertRule, importing bool, diags *diag.Diagnostics) {
	if m.ChannelIDs.IsNull() && (!importing || len(a.ChannelIDs) == 0) {
		return
	}
	ids, d := types.SetValueFrom(ctx, types.StringType, append([]string{}, a.ChannelIDs...))
	diags.Append(d...)
	m.ChannelIDs = ids
}

func (m *metricAlertRuleModel) set(a *platform.MetricAlertRule) {
	m.ID, m.Name, m.Kind = types.StringValue(a.ID), types.StringValue(a.Name), types.StringValue(a.Kind)
	m.ResourceID, m.Metric = types.StringValue(a.ResourceID), types.StringValue(a.Metric)
	m.Threshold, m.DurationMinutes = types.Float64Value(a.Threshold), types.Int64Value(int64(a.DurationMinutes))
	m.Enabled = types.BoolValue(a.Enabled)
}

func (r *metricAlertRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan metricAlertRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := plan.input()
	in.ChannelIDs = plan.channels(ctx, types.SetNull(types.StringType), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateMetricAlertRule(ctx, in)
	if err != nil {
		apiError(&resp.Diagnostics, "create the metric alert rule", err)
		return
	}
	plan.set(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *metricAlertRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state metricAlertRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.api.GetMetricAlertRule(ctx, state.ID.ValueString())
	if isGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the metric alert rule", err)
		return
	}
	state.readChannels(ctx, rule, state.Name.IsNull(), &resp.Diagnostics)
	state.set(rule)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *metricAlertRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state metricAlertRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	in := plan.input()
	in.ChannelIDs = plan.channels(ctx, state.ChannelIDs, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.api.UpdateMetricAlertRule(ctx, plan.ID.ValueString(), in)
	if err != nil {
		apiError(&resp.Diagnostics, "update the metric alert rule", err)
		return
	}
	plan.set(updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *metricAlertRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state metricAlertRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteMetricAlertRule(ctx, state.ID.ValueString())
	if err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "delete the metric alert rule", err)
	}
}

func (r *metricAlertRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type scheduledJobResource struct{ api *platform.Client }

type scheduledJobEnv struct {
	Name       types.String `tfsdk:"name"`
	Value      types.String `tfsdk:"value"`
	SecretName types.String `tfsdk:"secret_name"`
	SecretKey  types.String `tfsdk:"secret_key"`
}

type scheduledJobModel struct {
	ID               types.String      `tfsdk:"id"`
	Name             types.String      `tfsdk:"name"`
	Image            types.String      `tfsdk:"image"`
	Command          types.List        `tfsdk:"command"`
	Args             types.List        `tfsdk:"args"`
	Env              []scheduledJobEnv `tfsdk:"env"`
	ImagePullSecrets types.List        `tfsdk:"image_pull_secrets"`
	CPU              types.Float64     `tfsdk:"cpu"`
	MemoryMB         types.Int64       `tfsdk:"memory_mb"`
	Schedule         types.String      `tfsdk:"schedule"`
	Concurrency      types.String      `tfsdk:"concurrency"`
	TimeoutSeconds   types.Int64       `tfsdk:"timeout_seconds"`
	Retries          types.Int64       `tfsdk:"retries"`
	Suspended        types.Bool        `tfsdk:"suspended"`
}

func NewScheduledJobResource() resource.Resource { return &scheduledJobResource{} }

func (r *scheduledJobResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scheduled_job"
}

func (r *scheduledJobResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepInt := []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A container that runs on a cron schedule: reports, cleanups, syncs. A job starts, does its " +
			"work and stops.\n\n" +
			"The job gets the CPU and memory it asks for and nothing else from the platform: no volumes and no " +
			"identity in the cluster. Pass configuration through `env`, secrets through `secret_name` and `secret_key`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Same as `name`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "Job name, unique within the tenant.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"image":   schema.StringAttribute{Required: true, MarkdownDescription: "Container image to run."},
			"command": schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Overrides the image's entrypoint."},
			"args":    schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Arguments to the entrypoint."},
			"env": schema.ListNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Environment variables. Each has either a `value` or a reference to a key of an `rso_secret`.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":        schema.StringAttribute{Required: true, MarkdownDescription: "Variable name."},
					"value":       schema.StringAttribute{Optional: true, MarkdownDescription: "Literal value."},
					"secret_name": schema.StringAttribute{Optional: true, MarkdownDescription: "Secret to read the value from."},
					"secret_key":  schema.StringAttribute{Optional: true, MarkdownDescription: "Key within the secret."},
				}},
			},
			"image_pull_secrets": schema.ListAttribute{Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Names of pull secrets for a private registry."},
			"cpu":       schema.Float64Attribute{Required: true, MarkdownDescription: "vCPU for each run, for example `0.25`."},
			"memory_mb": schema.Int64Attribute{Required: true, MarkdownDescription: "Memory for each run, in MiB."},
			"schedule": schema.StringAttribute{Required: true,
				MarkdownDescription: "Five-field cron expression (minute hour day month weekday), in UTC. The platform sets a minimum interval between runs."},
			"concurrency": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("FORBID"),
				MarkdownDescription: "What happens when a run is due while the previous one is still going: `FORBID` skips it " +
					"(the default), `ALLOW` runs both, `REPLACE` stops the old one."},
			"timeout_seconds": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepInt,
				MarkdownDescription: "Longest a run may take, retries included. Defaults to the platform's default."},
			"retries": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepInt,
				MarkdownDescription: "How often a failed run is retried. Defaults to the platform's default."},
			"suspended": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Set to `true` to keep the job but stop scheduling it."},
		},
	}
}

func (r *scheduledJobResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func stringList(ctx context.Context, l types.List, diags *diag.Diagnostics) []string {
	out := []string{}
	if !l.IsNull() && !l.IsUnknown() {
		diags.Append(l.ElementsAs(ctx, &out, false)...)
	}
	return out
}

// listOrNull keeps an attribute that was left out null when the API reports
// an empty list for it.
func listOrNull(ctx context.Context, current types.List, values []string, diags *diag.Diagnostics) types.List {
	if len(values) == 0 && current.IsNull() {
		return current
	}
	l, d := types.ListValueFrom(ctx, types.StringType, values)
	diags.Append(d...)
	return l
}

func scheduledJobInput(ctx context.Context, m scheduledJobModel, diags *diag.Diagnostics) platform.ScheduledJobInput {
	env := make([]platform.JobEnv, 0, len(m.Env))
	for _, e := range m.Env {
		env = append(env, platform.JobEnv{
			Name: e.Name.ValueString(), Value: e.Value.ValueString(),
			SecretName: e.SecretName.ValueString(), SecretKey: e.SecretKey.ValueString(),
		})
	}
	in := platform.ScheduledJobInput{
		Name: m.Name.ValueString(), Image: m.Image.ValueString(),
		Command: stringList(ctx, m.Command, diags), Args: stringList(ctx, m.Args, diags),
		Env: env, ImagePullSecrets: stringList(ctx, m.ImagePullSecrets, diags),
		CPU: m.CPU.ValueFloat64(), MemoryMB: int(m.MemoryMB.ValueInt64()),
		Schedule: m.Schedule.ValueString(), Concurrency: m.Concurrency.ValueString(),
		Suspended: m.Suspended.ValueBool(),
	}
	if !m.TimeoutSeconds.IsNull() && !m.TimeoutSeconds.IsUnknown() {
		v := int(m.TimeoutSeconds.ValueInt64())
		in.TimeoutSeconds = &v
	}
	if !m.Retries.IsNull() && !m.Retries.IsUnknown() {
		v := int(m.Retries.ValueInt64())
		in.Retries = &v
	}
	return in
}

// jobInto copies what the platform reports into the model.
func jobInto(ctx context.Context, o *platform.ScheduledJob, m *scheduledJobModel, diags *diag.Diagnostics) {
	m.ID = m.Name
	m.Image = types.StringValue(o.Image)
	m.Command = listOrNull(ctx, m.Command, o.Command, diags)
	m.Args = listOrNull(ctx, m.Args, o.Args, diags)
	m.ImagePullSecrets = listOrNull(ctx, m.ImagePullSecrets, o.ImagePullSecrets, diags)
	if len(o.Env) > 0 || m.Env != nil {
		// The platform reports a variable without a value as an empty one. It
		// stays null where the configuration gives none.
		without := map[string]bool{}
		for _, e := range m.Env {
			without[e.Name.ValueString()] = e.Value.IsNull()
		}
		env := make([]scheduledJobEnv, 0, len(o.Env))
		for _, e := range o.Env {
			value := types.StringValue(e.Value)
			if e.SecretName != "" || (e.Value == "" && without[e.Name]) {
				value = types.StringNull()
			}
			env = append(env, scheduledJobEnv{
				Name: types.StringValue(e.Name), Value: value,
				SecretName: stringOrNull(e.SecretName), SecretKey: stringOrNull(e.SecretKey),
			})
		}
		m.Env = env
	}
	m.CPU, m.MemoryMB = types.Float64Value(o.CPU), types.Int64Value(int64(o.MemoryMB))
	m.Schedule, m.Concurrency = types.StringValue(o.Schedule), types.StringValue(o.Concurrency)
	m.TimeoutSeconds, m.Retries = types.Int64Value(int64(o.TimeoutSeconds)), types.Int64Value(int64(o.Retries))
	m.Suspended = types.BoolValue(o.Suspended)
}

// save creates or updates the job. Only what the platform decides is taken
// from the answer; the rest stays as planned.
func (r *scheduledJobResource) save(ctx context.Context, create bool, plan *scheduledJobModel, diags *diag.Diagnostics) bool {
	input := scheduledJobInput(ctx, *plan, diags)
	if diags.HasError() {
		return false
	}
	var job *platform.ScheduledJob
	var err error
	if create {
		job, err = r.api.CreateScheduledJob(ctx, input)
	} else {
		job, err = r.api.UpdateScheduledJob(ctx, input)
	}
	if err != nil {
		apiError(diags, "save the scheduled job", err)
		return false
	}
	plan.ID = plan.Name
	plan.TimeoutSeconds, plan.Retries = types.Int64Value(int64(job.TimeoutSeconds)), types.Int64Value(int64(job.Retries))
	return true
}

func (r *scheduledJobResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan scheduledJobModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.save(ctx, true, &plan, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *scheduledJobResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state scheduledJobModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	job, err := r.api.GetScheduledJob(ctx, state.Name.ValueString())
	if platform.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the scheduled job", err)
		return
	}
	jobInto(ctx, job, &state, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scheduledJobResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan scheduledJobModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.save(ctx, false, &plan, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *scheduledJobResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state scheduledJobModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteScheduledJob(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the scheduled job", err)
	}
}

func (r *scheduledJobResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

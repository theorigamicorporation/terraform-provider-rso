// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// workerPollInterval is how often a worker that is being deleted is looked at.
var workerPollInterval = 2 * time.Second

// workerDeleteTimeout is how long a worker may take to go. Its replicas have
// half a minute to stop.
const workerDeleteTimeout = 5 * time.Minute

// What a health check has when the configuration does not say. They are sent,
// so that a change of the platform's own defaults changes no worker.
const (
	healthIntervalStandard = 30
	healthTimeoutStandard  = 5
	healthFailuresStandard = 3
	healthDelayStandard    = 10
)

// workloadName is the form of the name of a worker or a cache.
var workloadName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}[a-z0-9]$`)

func checkWorkloadName(diags *diag.Diagnostics, name types.String) {
	if known(name) && !workloadName.MatchString(name.ValueString()) {
		diags.AddAttributeError(path.Root("name"), "Invalid name",
			"name must be 3 to 40 lower-case letters, digits and hyphens, starting with a letter and not ending with a hyphen.")
	}
}

type workerResource struct{ api *platform.Client }

type workerModel struct {
	ID               types.String  `tfsdk:"id"`
	Name             types.String  `tfsdk:"name"`
	Image            types.String  `tfsdk:"image"`
	Command          types.List    `tfsdk:"command"`
	Args             types.List    `tfsdk:"args"`
	Env              types.List    `tfsdk:"env"`
	ImagePullSecrets types.List    `tfsdk:"image_pull_secrets"`
	CPU              types.Float64 `tfsdk:"cpu"`
	MemoryMB         types.Int64   `tfsdk:"memory_mb"`
	Replicas         types.Int64   `tfsdk:"replicas"`
	HealthCheck      types.Object  `tfsdk:"health_check"`
	Paused           types.Bool    `tfsdk:"paused"`
}

type workerEnvModel struct {
	Name       types.String `tfsdk:"name"`
	Value      types.String `tfsdk:"value"`
	SecretName types.String `tfsdk:"secret_name"`
	SecretKey  types.String `tfsdk:"secret_key"`
}

type workerHealthModel struct {
	Command           types.List  `tfsdk:"command"`
	IntervalSeconds   types.Int64 `tfsdk:"interval_seconds"`
	TimeoutSeconds    types.Int64 `tfsdk:"timeout_seconds"`
	FailureThreshold  types.Int64 `tfsdk:"failure_threshold"`
	StartDelaySeconds types.Int64 `tfsdk:"start_delay_seconds"`
}

func NewWorkerResource() resource.Resource { return &workerResource{} }

func (r *workerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_worker"
}

func (r *workerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	number := func(standard int64, description string) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(standard),
			MarkdownDescription: fmt.Sprintf("%s Default `%d`.", description, standard)}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A container that runs all the time and serves no requests, for example one that reads messages from a queue. " +
			"Use `rso_app` for what answers requests and `rso_scheduled_job` for work that ends.\n\n" +
			"**The configuration is the whole worker.** An update sends all of it: what was added in the console and is not in the configuration " +
			"shows in the plan as a change, and is removed or reset by the apply.\n\n" +
			"**A change replaces the replicas.** A single replica is stopped completely before its successor starts: the worker is away for up to 30 seconds, plus the start. " +
			"Several are replaced in turn, and the old and the new version run side by side meanwhile. Pausing alone sends nothing but the pause.\n\n" +
			"**Expect a message twice.** No worker is strictly exclusive: even one with a single replica can run twice for a moment, when its machine is lost. " +
			"Handling the same message again must do no harm.\n\n" +
			"Terraform does not wait until the replicas run, and does not report a worker that keeps failing: the console and its logs do. " +
			"A new value in a secret reaches a worker when its replicas start again; restart it in the console.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Same as `name`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Name, unique among the tenant's workers: 3 to 40 lower-case letters, digits and hyphens, starting with a letter. Changing it creates a new worker."},
			"image": schema.StringAttribute{Required: true,
				MarkdownDescription: "Container image. It is pulled each time a replica starts, so a tag that was pushed again is picked up then, and not by an apply."},
			"command": schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Replaces the image's entrypoint."},
			"args":    schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "Arguments to the entrypoint."},
			"env": schema.ListNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Environment variables. Each has either a `value`, or `secret_name` and `secret_key`.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":        schema.StringAttribute{Required: true, MarkdownDescription: "Variable name."},
					"value":       schema.StringAttribute{Optional: true, MarkdownDescription: "Literal value."},
					"secret_name": schema.StringAttribute{Optional: true, MarkdownDescription: "Secret to read the value from, such as `rso_secret.example.name` or `rso_cache.example.secret_name`."},
					"secret_key":  schema.StringAttribute{Optional: true, MarkdownDescription: "Key within the secret."},
				}},
			},
			"image_pull_secrets": schema.ListAttribute{Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Names of registry credentials in the tenant, for a private image."},
			"cpu": schema.Float64Attribute{Required: true, MarkdownDescription: "vCPU of one replica, for example `0.25`, in steps of 0.001."},
			"memory_mb": schema.Int64Attribute{Required: true,
				MarkdownDescription: "Memory of one replica, in MiB. A replica that needs more is restarted."},
			"replicas": number(1, "How many replicas run while the worker is not paused. To run none, set `paused`."),
			"health_check": schema.SingleNestedAttribute{
				Optional: true,
				MarkdownDescription: "A command run inside the container again and again. The container is restarted when it keeps failing. " +
					"A worker whose process ends is restarted without it; the check is for one that hangs.",
				Attributes: map[string]schema.Attribute{
					"command": schema.ListAttribute{Required: true, ElementType: types.StringType,
						MarkdownDescription: "The program and its arguments; exit code 0 is healthy. It is not run in a shell: use `[\"sh\", \"-c\", \"...\"]` for one."},
					"interval_seconds":    number(healthIntervalStandard, "Seconds between two checks, 5 to 3600."),
					"timeout_seconds":     number(healthTimeoutStandard, "Seconds a check may take, 1 to 300 and at most the interval."),
					"failure_threshold":   number(healthFailuresStandard, "Failures in a row after which the container is restarted, 1 to 20."),
					"start_delay_seconds": number(healthDelayStandard, "Seconds after its start before a container is first checked, 0 to 3600."),
				},
			},
			"paused": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Set to `true` to stop every replica and keep the definition. A worker created with it is started first and paused right after. Default `false`."},
		},
	}
}

func (r *workerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *workerResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg workerModel
	diags := &resp.Diagnostics
	diags.Append(req.Config.Get(ctx, &cfg)...)
	if diags.HasError() {
		return
	}
	checkWorkloadName(diags, cfg.Name)
	if image := cfg.Image.ValueString(); known(cfg.Image) && (image == "" || strings.ContainsAny(image, " \t\r\n")) {
		diags.AddAttributeError(path.Root("image"), "Invalid image", "image must be the name of a container image, without spaces.")
	}
	// The platform keeps thousandths: anything finer would read back as another number.
	if cpu := cfg.CPU.ValueFloat64() * 1000; known(cfg.CPU) && math.Abs(cpu-math.Round(cpu)) > 1e-6 {
		diags.AddAttributeError(path.Root("cpu"), "Too precise", fmt.Sprintf("cpu is given in steps of 0.001, not as %g.", cfg.CPU.ValueFloat64()))
	}
	if known(cfg.Replicas) && cfg.Replicas.ValueInt64() < 1 {
		diags.AddAttributeError(path.Root("replicas"), "Value out of range", "A worker has at least 1 replica. To run none, set paused = true.")
	}
	checkWorkerEnv(ctx, cfg.Env, diags)
	checkPullSecrets(cfg.ImagePullSecrets, diags)
	if known(cfg.HealthCheck) {
		checkHealth(ctx, cfg.HealthCheck, diags)
	}
}

func checkWorkerEnv(ctx context.Context, env types.List, diags *diag.Diagnostics) {
	seen := map[string]bool{}
	for i, element := range env.Elements() {
		object, ok := element.(types.Object)
		if !ok || !known(object) {
			continue
		}
		var e workerEnvModel
		diags.Append(object.As(ctx, &e, basetypes.ObjectAsOptions{})...)
		at := path.Root("env").AtListIndex(i)
		if known(e.Name) {
			if seen[e.Name.ValueString()] {
				diags.AddAttributeError(at.AtName("name"), "Variable set twice", fmt.Sprintf("%q is in env more than once.", e.Name.ValueString()))
			}
			seen[e.Name.ValueString()] = true
		}
		if e.Value.IsUnknown() || e.SecretName.IsUnknown() || e.SecretKey.IsUnknown() {
			continue
		}
		literal, secret, key := !e.Value.IsNull(), e.SecretName.ValueString() != "", e.SecretKey.ValueString() != ""
		if secret != key || literal == secret {
			diags.AddAttributeError(at, "Value or secret", "A variable has either a value, or a secret_name and a secret_key.")
		}
	}
}

// checkPullSecrets refuses names the platform would clean up: they would read
// back differently.
func checkPullSecrets(names types.List, diags *diag.Diagnostics) {
	seen := map[string]bool{}
	for i, element := range names.Elements() {
		name, ok := element.(types.String)
		if !ok || !known(name) {
			continue
		}
		text := name.ValueString()
		if text == "" || strings.TrimSpace(text) != text || seen[text] {
			diags.AddAttributeError(path.Root("image_pull_secrets").AtListIndex(i), "Invalid name", fmt.Sprintf("%q is empty, has spaces around it or is there twice.", text))
		}
		seen[text] = true
	}
}

func checkHealth(ctx context.Context, check types.Object, diags *diag.Diagnostics) {
	var h workerHealthModel
	diags.Append(check.As(ctx, &h, basetypes.ObjectAsOptions{})...)
	at := path.Root("health_check")
	if known(h.Command) {
		words := h.Command.Elements()
		first, _ := append(words, types.StringNull())[0].(types.String)
		if !first.IsUnknown() && strings.TrimSpace(first.ValueString()) == "" {
			diags.AddAttributeError(at.AtName("command"), "Command missing", "Give the program that checks the worker, and its arguments.")
		}
	}
	checkRange(diags, at.AtName("interval_seconds"), h.IntervalSeconds, 5, 3600, "interval_seconds")
	checkRange(diags, at.AtName("timeout_seconds"), h.TimeoutSeconds, 1, 300, "timeout_seconds")
	checkRange(diags, at.AtName("failure_threshold"), h.FailureThreshold, 1, 20, "failure_threshold")
	checkRange(diags, at.AtName("start_delay_seconds"), h.StartDelaySeconds, 0, 3600, "start_delay_seconds")
	interval := h.IntervalSeconds
	if interval.IsNull() {
		interval = types.Int64Value(healthIntervalStandard)
	}
	if known(h.TimeoutSeconds) && known(interval) && h.TimeoutSeconds.ValueInt64() > interval.ValueInt64() {
		diags.AddAttributeError(at.AtName("timeout_seconds"), "Value out of range", "A check may not take longer than the time between two checks (interval_seconds).")
	}
}

// ModifyPlan compares a new size with what the region offers, so that one it
// does not have fails the plan and not the apply.
func (r *workerResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.api == nil {
		return
	}
	var plan, state workerModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		diags.Append(req.State.Get(ctx, &state)...)
	}
	if diags.HasError() || (plan.CPU.Equal(state.CPU) && plan.MemoryMB.Equal(state.MemoryMB) && plan.Replicas.Equal(state.Replicas)) {
		return
	}
	options, err := r.api.GetWorkerOptions(ctx)
	if err != nil || !options.Available {
		return // the platform says so itself when the change is made
	}
	if cpu := plan.CPU.ValueFloat64(); known(plan.CPU) && (cpu < options.MinCPU || cpu > options.MaxCPU) {
		diags.AddAttributeError(path.Root("cpu"), "Size not offered", fmt.Sprintf("A replica has %g to %g vCPU here, not %g.", options.MinCPU, options.MaxCPU, cpu))
	}
	checkRange(diags, path.Root("memory_mb"), plan.MemoryMB, int64(options.MinMemoryMB), int64(options.MaxMemoryMB), "memory_mb")
	checkRange(diags, path.Root("replicas"), plan.Replicas, 1, int64(options.MaxReplicas), "replicas")
}

func intPtr(v types.Int64) *int {
	if !known(v) {
		return nil
	}
	n := int(v.ValueInt64())
	return &n
}

func (m *workerModel) input(ctx context.Context, diags *diag.Diagnostics) platform.WorkerInput {
	in := platform.WorkerInput{
		Name: m.Name.ValueString(), Image: m.Image.ValueString(), Command: stringList(ctx, m.Command, diags), Args: stringList(ctx, m.Args, diags),
		ImagePullSecrets: stringList(ctx, m.ImagePullSecrets, diags), CPU: m.CPU.ValueFloat64(), MemoryMB: int(m.MemoryMB.ValueInt64()), Replicas: intPtr(m.Replicas),
	}
	var env []workerEnvModel
	if known(m.Env) {
		diags.Append(m.Env.ElementsAs(ctx, &env, false)...)
	}
	for _, e := range env {
		in.Env = append(in.Env, platform.WorkerEnv{Name: e.Name.ValueString(), Value: e.Value.ValueStringPointer(),
			SecretName: e.SecretName.ValueString(), SecretKey: e.SecretKey.ValueString()})
	}
	if known(m.HealthCheck) {
		var h workerHealthModel
		diags.Append(m.HealthCheck.As(ctx, &h, basetypes.ObjectAsOptions{})...)
		in.HealthCheck = &platform.WorkerHealthCheckInput{Command: stringList(ctx, h.Command, diags), IntervalSeconds: intPtr(h.IntervalSeconds),
			TimeoutSeconds: intPtr(h.TimeoutSeconds), FailureThreshold: intPtr(h.FailureThreshold), StartDelaySeconds: intPtr(h.StartDelaySeconds)}
	}
	return in
}

// set copies what the platform reports into the model.
func (m *workerModel) set(ctx context.Context, w *platform.Worker, diags *diag.Diagnostics) {
	m.ID, m.Name, m.Image = types.StringValue(w.Name), types.StringValue(w.Name), types.StringValue(w.Image)
	m.Command = listOrNull(ctx, m.Command, w.Command, diags)
	m.Args = listOrNull(ctx, m.Args, w.Args, diags)
	m.ImagePullSecrets = listOrNull(ctx, m.ImagePullSecrets, w.ImagePullSecrets, diags)
	if len(w.Env) > 0 || !m.Env.IsNull() {
		env := make([]workerEnvModel, 0, len(w.Env))
		for _, e := range w.Env {
			env = append(env, workerEnvModel{Name: types.StringValue(e.Name), Value: types.StringPointerValue(e.Value),
				SecretName: stringOrNull(e.SecretName), SecretKey: stringOrNull(e.SecretKey)})
		}
		list, d := types.ListValueFrom(ctx, m.Env.ElementType(ctx), env)
		diags.Append(d...)
		m.Env = list
	}
	m.CPU, m.MemoryMB, m.Replicas = types.Float64Value(w.CPU), types.Int64Value(int64(w.MemoryMB)), types.Int64Value(int64(w.Replicas))
	if h := w.HealthCheck; h == nil {
		m.HealthCheck = types.ObjectNull(m.HealthCheck.AttributeTypes(ctx))
	} else {
		command, d := types.ListValueFrom(ctx, types.StringType, h.Command)
		diags.Append(d...)
		object, d := types.ObjectValueFrom(ctx, m.HealthCheck.AttributeTypes(ctx), workerHealthModel{Command: command,
			IntervalSeconds: types.Int64Value(int64(h.IntervalSeconds)), TimeoutSeconds: types.Int64Value(int64(h.TimeoutSeconds)),
			FailureThreshold: types.Int64Value(int64(h.FailureThreshold)), StartDelaySeconds: types.Int64Value(int64(h.StartDelaySeconds))})
		diags.Append(d...)
		m.HealthCheck = object
	}
	m.Paused = types.BoolValue(w.Paused)
}

// warnDroppedPullSecrets tells about pull secrets the platform did not take:
// it leaves out its own where it pulls from its registries without them.
func warnDroppedPullSecrets(diags *diag.Diagnostics, sent []string, w *platform.Worker) {
	dropped := []string{}
	for _, name := range sent {
		if !slices.Contains(w.ImagePullSecrets, name) {
			dropped = append(dropped, name)
		}
	}
	if len(dropped) > 0 {
		diags.AddAttributeWarning(path.Root("image_pull_secrets"), "Pull secret not needed", fmt.Sprintf(
			"The platform left out %s: it pulls from its own registries without a pull secret. Remove it from image_pull_secrets, or every plan shows it as a change.",
			strings.Join(dropped, ", ")))
	}
}

func (r *workerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan workerModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	in := plan.input(ctx, diags)
	if diags.HasError() {
		return
	}
	created, err := r.api.CreateWorker(ctx, in)
	if err != nil {
		apiError(diags, "create the worker", err)
		return
	}
	warnDroppedPullSecrets(diags, in.ImagePullSecrets, created)
	plan.ID = plan.Name
	paused := plan.Paused
	// It runs from here on, whatever happens to the pause.
	plan.Paused = types.BoolValue(false)
	if paused.ValueBool() {
		if _, err := r.api.SetWorkerPaused(ctx, in.Name, true); err != nil {
			diags.Append(resp.State.Set(ctx, &plan)...)
			apiError(diags, fmt.Sprintf("pause the worker %s, which was created and is running (the next apply replaces it)", in.Name), err)
			return
		}
	}
	plan.Paused = paused
	diags.Append(resp.State.Set(ctx, &plan)...)
}

func (r *workerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state workerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	worker, err := r.api.GetWorker(ctx, state.Name.ValueString())
	if isGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the worker", err)
		return
	}
	state.set(ctx, worker, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update sends the definition when it changed and the pause when that did. A
// worker that is to be paused is paused first, and one that is to run again is
// started last: no replica of a definition runs that nobody asked to run.
func (r *workerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state workerModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	diags.Append(req.State.Get(ctx, &state)...)
	in, held := plan.input(ctx, diags), state.input(ctx, diags)
	if diags.HasError() {
		return
	}
	name, pause := plan.Name.ValueString(), plan.Paused.ValueBool()
	setPaused := func() bool {
		if _, err := r.api.SetWorkerPaused(ctx, name, pause); err != nil {
			action := "resume the worker"
			if pause {
				action = "pause the worker"
			}
			apiError(diags, action, err)
			return false
		}
		state.Paused = plan.Paused
		diags.Append(resp.State.Set(ctx, &state)...)
		return true
	}
	changesPause := pause != state.Paused.ValueBool()
	if changesPause && pause && !setPaused() {
		return
	}
	if !reflect.DeepEqual(in, held) {
		updated, err := r.api.UpdateWorker(ctx, in)
		if err != nil {
			apiError(diags, "update the worker", err)
			return
		}
		warnDroppedPullSecrets(diags, in.ImagePullSecrets, updated)
		paused := state.Paused
		state = plan
		state.Paused = paused
		diags.Append(resp.State.Set(ctx, &state)...)
	}
	if changesPause && !pause && !setPaused() {
		return
	}
	diags.Append(resp.State.Set(ctx, &plan)...)
}

func (r *workerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state workerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, workerDeleteTimeout)
	defer cancel()
	name := state.Name.ValueString()
	err := r.api.DeleteWorker(ctx, name)
	if err == nil {
		// Its name is free only once it is gone.
		err = waitUntil(ctx, workerPollInterval, func(ctx context.Context) (bool, error) {
			_, err := r.api.GetWorker(ctx, name)
			if isGone(err) {
				return true, nil
			}
			return false, err
		})
	}
	if err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "delete the worker", err)
	}
}

func (r *workerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type appResource struct{ api *platform.Client }

type appModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Image           types.String `tfsdk:"image"`
	Port            types.Int64  `tfsdk:"port"`
	Env             types.Map    `tfsdk:"env"`
	SecretEnv       types.List   `tfsdk:"secret_env"`
	CPURequest      types.String `tfsdk:"cpu_request"`
	MemoryRequest   types.String `tfsdk:"memory_request"`
	CPULimit        types.String `tfsdk:"cpu_limit"`
	MemoryLimit     types.String `tfsdk:"memory_limit"`
	MinScale        types.Int64  `tfsdk:"min_scale"`
	MaxScale        types.Int64  `tfsdk:"max_scale"`
	ImagePullSecret types.String `tfsdk:"image_pull_secret"`
	URL             types.String `tfsdk:"url"`
	InternalURL     types.String `tfsdk:"internal_url"`
	Visibility      types.String `tfsdk:"visibility"`
	Command         types.List   `tfsdk:"command"`
	Args            types.List   `tfsdk:"args"`
	ReadinessProbe  types.Object `tfsdk:"readiness_probe"`
	LivenessProbe   types.Object `tfsdk:"liveness_probe"`
}

// appSecretEnv is a variable whose value is a key of a secret.
type appSecretEnv struct {
	Name       types.String `tfsdk:"name"`
	SecretName types.String `tfsdk:"secret_name"`
	SecretKey  types.String `tfsdk:"secret_key"`
}

func NewAppResource() resource.Resource { return &appResource{} }

func (r *appResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app"
}

func (r *appResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A serverless app: one container image served over HTTPS, scaled by request load. " +
			"Billed on the CPU and memory it actually uses.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "App name, unique within the tenant; becomes part of its URL. Changing it creates a new app.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"image": schema.StringAttribute{Required: true, MarkdownDescription: "Container image reference, e.g. `ghcr.io/acme/web:1.4.2`."},
			"port": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(8080),
				MarkdownDescription: "Port the container listens on. Default `8080`.",
			},
			"env": schema.MapAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Environment variables as a map of name to value. For a value from a secret use `secret_env`. " +
					"Values are not read back. The plan warns, by name, of variables set in the console that the apply would remove.",
			},
			"secret_env": schema.ListNestedAttribute{
				Optional: true,
				MarkdownDescription: "Environment variables whose value is a key of a secret. The app reads them when an instance starts. " +
					"Unlike `env` they are read back: one that was set in the console and is not in the configuration shows in the plan, and the apply removes it.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":        schema.StringAttribute{Required: true, MarkdownDescription: "Variable name. It cannot be in `env` too."},
					"secret_name": schema.StringAttribute{Required: true, MarkdownDescription: "Secret to read the value from, such as `rso_secret.example.name`."},
					"secret_key":  schema.StringAttribute{Required: true, MarkdownDescription: "Key within the secret."},
				}},
			},
			"cpu_request":    schema.StringAttribute{Optional: true, MarkdownDescription: "CPU request, e.g. `100m`."},
			"memory_request": schema.StringAttribute{Optional: true, MarkdownDescription: "Memory request, e.g. `128Mi`."},
			"cpu_limit":      schema.StringAttribute{Optional: true, MarkdownDescription: "CPU limit, e.g. `500m`."},
			"memory_limit":   schema.StringAttribute{Optional: true, MarkdownDescription: "Memory limit, e.g. `256Mi`."},
			"min_scale": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(0),
				MarkdownDescription: "Minimum number of running instances. `0` (default) lets the app scale to zero when idle.",
			},
			"max_scale": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "Maximum number of instances. Unset means no explicit cap.",
			},
			"image_pull_secret": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Name of a registry credentials secret in the tenant, for private images.",
			},
			"visibility": schema.StringAttribute{
				Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "`PUBLIC`: the app has a public address, `url`. `PRIVATE`: it answers only inside the platform's own network, at `internal_url`; " +
					"that is not a sign-in, and what runs there can reach it. Left out: `PUBLIC` for a new app, and then as it is.",
			},
			"command": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Command to run in place of the image's entrypoint, one element per word. " + appUnmanaged,
			},
			"args": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Arguments in place of the image's own. " + appUnmanaged,
			},
			"readiness_probe": probeAttribute("When an instance may get requests. With a timeout or a failure threshold it needs `period_seconds`."),
			"liveness_probe":  probeAttribute("When an instance is restarted."),
			"url":             schema.StringAttribute{Computed: true, MarkdownDescription: "Public HTTPS URL of the app; empty for a private one."},
			"internal_url":    schema.StringAttribute{Computed: true, MarkdownDescription: "Where a private app answers; null for a public one."},
		},
	}
}

func (r *appResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig refuses a variable that is set twice: only one of the two
// would count.
func (r *appResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg appModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkOneOf(&resp.Diagnostics, path.Root("visibility"), cfg.Visibility, platform.AppPublic, platform.AppPrivate)
	checkProbe(ctx, &resp.Diagnostics, path.Root("readiness_probe"), cfg.ReadinessProbe)
	checkProbe(ctx, &resp.Diagnostics, path.Root("liveness_probe"), cfg.LivenessProbe)
	seen := map[string]bool{}
	for name := range cfg.Env.Elements() {
		seen[name] = true
	}
	for i, element := range cfg.SecretEnv.Elements() {
		object, ok := element.(types.Object)
		if !ok || !known(object) {
			continue
		}
		var e appSecretEnv
		resp.Diagnostics.Append(object.As(ctx, &e, basetypes.ObjectAsOptions{})...)
		at := path.Root("secret_env").AtListIndex(i)
		if known(e.Name) {
			if name := e.Name.ValueString(); seen[name] {
				resp.Diagnostics.AddAttributeError(at.AtName("name"), "Variable set twice", fmt.Sprintf("%q is in env and secret_env, or in secret_env more than once.", name))
			}
			seen[e.Name.ValueString()] = true
		}
		for name, value := range map[string]types.String{"name": e.Name, "secret_name": e.SecretName, "secret_key": e.SecretKey} {
			if known(value) && value.ValueString() == "" {
				resp.Diagnostics.AddAttributeError(at.AtName(name), "Value missing", name+" must not be empty.")
			}
		}
	}
}

// ModifyPlan names the variables an apply would remove without the plan showing
// it: those with a value that were set outside Terraform. They are not read
// back, so nothing else tells of them. Only their names are used: a value may
// be a password.
func (r *appResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.api == nil || req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.Plan.Raw.Equal(req.State.Raw) {
		return
	}
	var plan, state appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	kept, all := plan.envNames(ctx)
	if resp.Diagnostics.HasError() || !all {
		return // some names are not known before the apply
	}
	// Another name is a new app: it gets the configuration's variables only.
	replaced := !plan.Name.Equal(state.Name)
	if !replaced && !plan.hasEnv() && !state.hasEnv() {
		return // the update names no variables, and the app keeps its own
	}
	app, err := r.api.FindApp(ctx, state.Name.ValueString())
	if err != nil {
		resp.Diagnostics.AddWarning("Variables not checked", fmt.Sprintf(
			"The app %s could not be read to see whether it has variables that are not in the configuration. The apply removes such variables.", state.Name.ValueString()))
		return
	}
	if app == nil || len(app.Template.Spec.Containers) == 0 {
		return
	}
	// Those in the state show in the plan already.
	shown, _ := state.envNames(ctx)
	lost := []string{}
	for _, e := range app.Template.Spec.Containers[0].Env {
		if !kept[e.Name] && !shown[e.Name] && !slices.Contains(lost, e.Name) {
			lost = append(lost, e.Name)
		}
	}
	if len(lost) > 0 {
		sort.Strings(lost)
		resp.Diagnostics.AddAttributeWarning(path.Root("env"), "Variables will be removed", fmt.Sprintf(
			"The app %s has variables that were set outside Terraform and are not in the configuration: %s. The apply removes them. To keep them, add them to env.",
			state.Name.ValueString(), strings.Join(lost, ", ")))
	}
}

// envNames are the names of the variables in the model, of both kinds. The
// second result is false when some are not known yet.
func (m *appModel) envNames(ctx context.Context) (map[string]bool, bool) {
	names := map[string]bool{}
	for name, value := range m.Env.Elements() {
		names[name] = !value.IsNull()
	}
	all := !m.Env.IsUnknown() && !m.SecretEnv.IsUnknown()
	for _, element := range m.SecretEnv.Elements() {
		var e appSecretEnv
		object, ok := element.(types.Object)
		if !ok || object.As(ctx, &e, basetypes.ObjectAsOptions{}).HasError() || e.Name.IsUnknown() {
			all = false
			continue
		}
		names[e.Name.ValueString()] = true
	}
	return names, all
}

// secretEnv are the variables from secrets, as the platform takes them.
func (m *appModel) secretEnv(ctx context.Context, diags *diag.Diagnostics) []platform.EnvVar {
	var entries []appSecretEnv
	if known(m.SecretEnv) {
		diags.Append(m.SecretEnv.ElementsAs(ctx, &entries, false)...)
	}
	env := make([]platform.EnvVar, 0, len(entries))
	for _, e := range entries {
		env = append(env, platform.EnvVar{Name: e.Name.ValueString(), ValueFrom: &platform.EnvSource{
			SecretKeyRef: &platform.SecretKeyRef{Name: e.SecretName.ValueString(), Key: e.SecretKey.ValueString()}}})
	}
	return env
}

// hasEnv tells whether the model sets variables of any kind.
func (m *appModel) hasEnv() bool { return len(m.Env.Elements())+len(m.SecretEnv.Elements()) > 0 }

func (m *appModel) input(ctx context.Context, diags *diag.Diagnostics) platform.AppInput {
	env := m.secretEnv(ctx, diags)
	if !m.Env.IsNull() && !m.Env.IsUnknown() {
		values := map[string]*string{}
		diags.Append(m.Env.ElementsAs(ctx, &values, false)...)
		names := make([]string, 0, len(values))
		for name := range values {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if value := values[name]; value != nil {
				env = append(env, platform.EnvVar{Name: name, Value: value})
			}
		}
	}
	annotations := []platform.KeyValue{{Key: annMinScale, Value: strconv.FormatInt(m.MinScale.ValueInt64(), 10)}}
	if !m.MaxScale.IsNull() && !m.MaxScale.IsUnknown() {
		annotations = append(annotations, platform.KeyValue{Key: annMaxScale, Value: strconv.FormatInt(m.MaxScale.ValueInt64(), 10)})
	}
	spec := platform.AppSpec{Containers: []platform.AppContainer{{
		Image:     m.Image.ValueString(),
		Env:       env,
		Ports:     []platform.ContainerPort{{ContainerPort: int(m.Port.ValueInt64())}},
		Resources: resourcesOf(m.CPURequest, m.MemoryRequest, m.CPULimit, m.MemoryLimit),
	}}}
	if s := textPtr(m.ImagePullSecret); s != nil {
		spec.ImagePullSecrets = []platform.PullSecret{{Name: *s}}
	}
	return platform.AppInput{
		Name:       m.Name.ValueString(),
		Visibility: m.Visibility.ValueString(), // empty when it is not known: a new app is public
		Template: platform.AppTemplate{
			Metadata: &platform.AppTemplateMetadata{Annotations: annotations},
			Spec:     spec,
		},
	}
}

// readSecretEnv takes over which variables come from secrets. Literal values
// are not read: one may be a password, and would end in the state and the plan.
func (m *appModel) readSecretEnv(ctx context.Context, a *platform.App, diags *diag.Diagnostics) {
	entries := []appSecretEnv{}
	if len(a.Template.Spec.Containers) > 0 {
		for _, e := range a.Template.Spec.Containers[0].Env {
			if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
				ref := e.ValueFrom.SecretKeyRef
				entries = append(entries, appSecretEnv{Name: types.StringValue(e.Name), SecretName: types.StringValue(ref.Name), SecretKey: types.StringValue(ref.Key)})
			}
		}
	}
	if len(entries) == 0 && m.SecretEnv.IsNull() {
		return
	}
	list, d := types.ListValueFrom(ctx, m.SecretEnv.ElementType(ctx), entries)
	diags.Append(d...)
	m.SecretEnv = list
}

func (m *appModel) set(a *platform.App) {
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	if a.Status.URL != nil {
		m.URL = types.StringValue(*a.Status.URL)
	} else {
		m.URL = types.StringValue("")
	}
	m.InternalURL, m.Visibility = types.StringPointerValue(a.Status.InternalURL), types.StringValue(a.Visibility)
	if len(a.Template.Spec.Containers) > 0 {
		m.Image = types.StringValue(a.Template.Spec.Containers[0].Image)
	}
}

// reachable tells whether the address of the app is known: the public one, or
// that of a private app.
func reachable(a *platform.App) bool {
	address := a.Status.URL
	if a.Visibility == platform.AppPrivate {
		address = a.Status.InternalURL
	}
	return address != nil && *address != ""
}

// waitReady polls until the platform reports the app's URL: the status is
// filled a moment after the create or update call returns.
func (r *appResource) waitReady(ctx context.Context, name string, first *platform.App) (*platform.App, error) {
	current := first
	deadline := time.Now().Add(3 * time.Minute)
	for !reachable(current) {
		if time.Now().After(deadline) {
			return current, nil // created; the URL appears on the next refresh
		}
		select {
		case <-ctx.Done():
			return current, ctx.Err()
		case <-time.After(3 * time.Second):
		}
		app, err := r.api.FindApp(ctx, name)
		if err != nil {
			return current, err
		}
		if app != nil {
			current = app
		}
	}
	return current, nil
}

func (r *appResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in := plan.input(ctx, &resp.Diagnostics)
	plan.process(ctx, &resp.Diagnostics, &in.Template.Spec.Containers[0], nil)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateApp(ctx, in)
	if err != nil {
		apiError(&resp.Diagnostics, "create the app", err)
		return
	}
	ready, err := r.waitReady(ctx, plan.Name.ValueString(), created)
	if err != nil {
		apiError(&resp.Diagnostics, "wait for the app to become ready", err)
		return
	}
	image := plan.Image
	plan.set(ready)
	plan.Image = image
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, err := r.api.FindApp(ctx, state.Name.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the app", err)
		return
	}
	if app == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(app)
	state.readSecretEnv(ctx, app, &resp.Diagnostics)
	state.readProcess(ctx, app, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *appResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	in := plan.input(ctx, &resp.Diagnostics)
	plan.process(ctx, &resp.Diagnostics, &in.Template.Spec.Containers[0], &state)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.hasEnv() && !state.hasEnv() {
		// Nothing here is about variables. Without a list the platform keeps
		// those it has, which may have been set in the console and were in no plan.
		in.Template.Spec.Containers[0].Env = nil
	}
	if plan.ImagePullSecret.IsNull() && !state.ImagePullSecret.IsNull() {
		in.Template.Spec.ImagePullSecrets = []platform.PullSecret{} // it goes; left out it would stay
	}
	updated, err := r.api.UpdateApp(ctx, in)
	if err != nil {
		apiError(&resp.Diagnostics, "update the app", err)
		return
	}
	ready, err := r.waitReady(ctx, plan.Name.ValueString(), updated)
	if err != nil {
		apiError(&resp.Diagnostics, "wait for the app to become ready", err)
		return
	}
	image := plan.Image
	plan.set(ready)
	plan.Image = image
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteApp(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the app", err)
	}
}

func (r *appResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

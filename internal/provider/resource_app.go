// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"sort"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

const (
	annMinScale = "autoscaling.knative.dev/minScale"
	annMaxScale = "autoscaling.knative.dev/maxScale"
)

type appResource struct{ api *platform.Client }

type appModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Image           types.String `tfsdk:"image"`
	Port            types.Int64  `tfsdk:"port"`
	Env             types.Map    `tfsdk:"env"`
	CPURequest      types.String `tfsdk:"cpu_request"`
	MemoryRequest   types.String `tfsdk:"memory_request"`
	CPULimit        types.String `tfsdk:"cpu_limit"`
	MemoryLimit     types.String `tfsdk:"memory_limit"`
	MinScale        types.Int64  `tfsdk:"min_scale"`
	MaxScale        types.Int64  `tfsdk:"max_scale"`
	ImagePullSecret types.String `tfsdk:"image_pull_secret"`
	URL             types.String `tfsdk:"url"`
}

func NewAppResource() resource.Resource { return &appResource{} }

func (r *appResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_app"
}

func (r *appResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A serverless app: one container image served over HTTPS, scaled by request load (Knative). " +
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
				MarkdownDescription: "Environment variables as a map of name to value.",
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
			"url": schema.StringAttribute{Computed: true, MarkdownDescription: "Public HTTPS URL of the app."},
		},
	}
}

func (r *appResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func resourceList(cpu, memory types.String) any {
	c, m := strPtr(cpu), strPtr(memory)
	if c == nil && m == nil {
		return nil
	}
	return map[string]any{"cpu": c, "memory": m}
}

func (m *appModel) input(ctx context.Context) map[string]any {
	env := []map[string]any{}
	if !m.Env.IsNull() && !m.Env.IsUnknown() {
		values := map[string]string{}
		_ = m.Env.ElementsAs(ctx, &values, false)
		names := make([]string, 0, len(values))
		for name := range values {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			env = append(env, map[string]any{"name": name, "value": values[name]})
		}
	}
	annotations := []map[string]any{{"key": annMinScale, "value": strconv.FormatInt(m.MinScale.ValueInt64(), 10)}}
	if !m.MaxScale.IsNull() && !m.MaxScale.IsUnknown() {
		annotations = append(annotations, map[string]any{"key": annMaxScale, "value": strconv.FormatInt(m.MaxScale.ValueInt64(), 10)})
	}
	container := map[string]any{
		"image": m.Image.ValueString(),
		"env":   env,
		"ports": []map[string]any{{"containerPort": m.Port.ValueInt64()}},
	}
	resources := map[string]any{}
	if v := resourceList(m.CPURequest, m.MemoryRequest); v != nil {
		resources["requests"] = v
	}
	if v := resourceList(m.CPULimit, m.MemoryLimit); v != nil {
		resources["limits"] = v
	}
	if len(resources) > 0 {
		container["resources"] = resources
	}
	spec := map[string]any{"containers": []map[string]any{container}}
	if s := strPtr(m.ImagePullSecret); s != nil {
		spec["imagePullSecrets"] = []map[string]any{{"name": s}}
	}
	return map[string]any{
		"name": m.Name.ValueString(),
		"template": map[string]any{
			"metadata": map[string]any{"annotations": annotations},
			"spec":     spec,
		},
	}
}

const appFields = `name namespace status { url latestReadyRevisionName } template { spec { containers { image } } }`

type appAPI struct {
	Name   string `json:"name"`
	Status struct {
		URL *string `json:"url"`
	} `json:"status"`
	Template struct {
		Spec struct {
			Containers []struct {
				Image string `json:"image"`
			} `json:"containers"`
		} `json:"spec"`
	} `json:"template"`
}

func (m *appModel) set(a appAPI) {
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	if a.Status.URL != nil {
		m.URL = types.StringValue(*a.Status.URL)
	} else {
		m.URL = types.StringValue("")
	}
	if len(a.Template.Spec.Containers) > 0 {
		m.Image = types.StringValue(a.Template.Spec.Containers[0].Image)
	}
}

func (r *appResource) read(ctx context.Context, name string) (*appAPI, error) {
	var out struct {
		App *appAPI `json:"knativeServiceByCluster"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		return nil, err
	}
	err = r.api.Do(ctx, `query($c: ID!, $n: String!, $ns: String) { knativeServiceByCluster(clusterId: $c, name: $n, namespace: $ns) { `+appFields+` } }`,
		map[string]any{"c": cluster, "n": name, "ns": r.api.Tenant()}, &out)
	if err != nil {
		if platform.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return out.App, nil
}

// waitReady polls until the platform reports the app's URL: Knative fills the
// status a moment after the create or update call returns.
func (r *appResource) waitReady(ctx context.Context, name string, first appAPI) (appAPI, error) {
	current := first
	deadline := time.Now().Add(3 * time.Minute)
	for current.Status.URL == nil || *current.Status.URL == "" {
		if time.Now().After(deadline) {
			return current, nil // created; the URL appears on the next refresh
		}
		select {
		case <-ctx.Done():
			return current, ctx.Err()
		case <-time.After(3 * time.Second):
		}
		app, err := r.read(ctx, name)
		if err != nil {
			return current, err
		}
		if app != nil {
			current = *app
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
	var out struct {
		App appAPI `json:"createKnativeService"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $input: KnativeServiceInput!) { createKnativeService(clusterId: $c, input: $input) { `+appFields+` } }`,
		map[string]any{"c": cluster, "input": plan.input(ctx)}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the app", err)
		return
	}
	ready, err := r.waitReady(ctx, plan.Name.ValueString(), out.App)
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
	app, err := r.read(ctx, state.Name.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the app", err)
		return
	}
	if app == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(*app)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *appResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan appModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		App appAPI `json:"updateKnativeService"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $input: KnativeServiceInput!) { updateKnativeService(clusterId: $c, input: $input) { `+appFields+` } }`,
		map[string]any{"c": cluster, "input": plan.input(ctx)}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "update the app", err)
		return
	}
	ready, err := r.waitReady(ctx, plan.Name.ValueString(), out.App)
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
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $n: String!, $ns: String!) { deleteKnativeService(clusterId: $c, name: $n, namespace: $ns) }`,
		map[string]any{"c": cluster, "n": state.Name.ValueString(), "ns": r.api.Tenant()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the app", err)
	}
}

func (r *appResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type postgresClusterResource struct{ api *platform.Client }

type postgresClusterModel struct {
	ID            types.String `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	Instances     types.Int64  `tfsdk:"instances"`
	StorageSize   types.String `tfsdk:"storage_size"`
	CPURequest    types.String `tfsdk:"cpu_request"`
	MemoryRequest types.String `tfsdk:"memory_request"`
	CPULimit      types.String `tfsdk:"cpu_limit"`
	MemoryLimit   types.String `tfsdk:"memory_limit"`
	Phase         types.String `tfsdk:"phase"`
	Host          types.String `tfsdk:"host"`
}

func NewPostgresClusterResource() resource.Resource { return &postgresClusterResource{} }

func (r *postgresClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_postgres_cluster"
}

func (r *postgresClusterResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A managed PostgreSQL cluster (CloudNativePG) with one primary and optional replicas.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Cluster name, unique within the tenant. Changing it creates a new cluster.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"instances": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(1),
				MarkdownDescription: "Number of instances (1 primary + replicas). Default `1`.",
			},
			"storage_size": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Storage per instance, e.g. `10Gi`. Can be increased, never decreased.",
			},
			"cpu_request":    schema.StringAttribute{Optional: true, MarkdownDescription: "CPU request per instance, e.g. `250m`."},
			"memory_request": schema.StringAttribute{Optional: true, MarkdownDescription: "Memory request per instance, e.g. `512Mi`."},
			"cpu_limit":      schema.StringAttribute{Optional: true, MarkdownDescription: "CPU limit per instance, e.g. `1`."},
			"memory_limit":   schema.StringAttribute{Optional: true, MarkdownDescription: "Memory limit per instance, e.g. `1Gi`."},
			"phase":          schema.StringAttribute{Computed: true, MarkdownDescription: "Cluster phase reported by the operator."},
			"host":           schema.StringAttribute{Computed: true, MarkdownDescription: "In-cluster host name of the read-write service."},
		},
	}
}

func (r *postgresClusterResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (m *postgresClusterModel) input(namespace string) map[string]any {
	spec := map[string]any{
		"instances": m.Instances.ValueInt64(),
		"storage":   map[string]any{"size": m.StorageSize.ValueString()},
	}
	resources := map[string]any{}
	if v := resourceList(m.CPURequest, m.MemoryRequest); v != nil {
		resources["requests"] = v
	}
	if v := resourceList(m.CPULimit, m.MemoryLimit); v != nil {
		resources["limits"] = v
	}
	if len(resources) > 0 {
		spec["resources"] = resources
	}
	return map[string]any{"name": m.Name.ValueString(), "namespace": namespace, "spec": spec}
}

const postgresFields = `name namespace spec { instances storage { size } } status { phase url }`

type postgresAPI struct {
	Name string `json:"name"`
	Spec struct {
		Instances int64 `json:"instances"`
		Storage   struct {
			Size string `json:"size"`
		} `json:"storage"`
	} `json:"spec"`
	Status *struct {
		Phase *string `json:"phase"`
		URL   *string `json:"url"`
	} `json:"status"`
}

func (m *postgresClusterModel) set(a postgresAPI, tenant string) {
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	m.Instances = types.Int64Value(a.Spec.Instances)
	if a.Spec.Storage.Size != "" {
		m.StorageSize = types.StringValue(a.Spec.Storage.Size)
	}
	phase := ""
	if a.Status != nil && a.Status.Phase != nil {
		phase = *a.Status.Phase
	}
	m.Phase = types.StringValue(phase)
	m.Host = types.StringValue(a.Name + "-rw." + tenant + ".svc.cluster.local")
}

func (r *postgresClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan postgresClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		PG postgresAPI `json:"createPostgresCluster"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $input: PostgresClusterInput!) { createPostgresCluster(clusterId: $c, input: $input) { `+postgresFields+` } }`,
		map[string]any{"c": cluster, "input": plan.input(r.api.Tenant())}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the PostgreSQL cluster", err)
		return
	}
	plan.set(out.PG, r.api.Tenant())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *postgresClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state postgresClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		PG *postgresAPI `json:"postgresClusterByCluster"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `query($c: ID!, $n: String!, $ns: String) { postgresClusterByCluster(clusterId: $c, name: $n, namespace: $ns) { `+postgresFields+` } }`,
		map[string]any{"c": cluster, "n": state.Name.ValueString(), "ns": r.api.Tenant()}, &out)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "read the PostgreSQL cluster", err)
		return
	}
	if out.PG == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(*out.PG, r.api.Tenant())
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *postgresClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan postgresClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		PG postgresAPI `json:"updatePostgresCluster"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $input: PostgresClusterInput!) { updatePostgresCluster(clusterId: $c, input: $input) { `+postgresFields+` } }`,
		map[string]any{"c": cluster, "input": plan.input(r.api.Tenant())}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "update the PostgreSQL cluster", err)
		return
	}
	plan.set(out.PG, r.api.Tenant())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *postgresClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state postgresClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $n: String!, $ns: String!) { deletePostgresCluster(clusterId: $c, name: $n, namespace: $ns) }`,
		map[string]any{"c": cluster, "n": state.Name.ValueString(), "ns": r.api.Tenant()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the PostgreSQL cluster", err)
	}
}

func (r *postgresClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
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
	ReadOnlyHost  types.String `tfsdk:"read_only_host"`
	Port          types.Int64  `tfsdk:"port"`
	MajorVersion  types.Int64  `tfsdk:"major_version"`
	Version       types.String `tfsdk:"version"`
}

func NewPostgresClusterResource() resource.Resource { return &postgresClusterResource{} }

func (r *postgresClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_postgres_cluster"
}

func (r *postgresClusterResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A managed PostgreSQL cluster with one primary and optional replicas.",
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
			"read_only_host": schema.StringAttribute{Computed: true, MarkdownDescription: "In-cluster host name of the replicas, for reading. Null for a cluster of one instance."},
			"port":           schema.Int64Attribute{Computed: true, MarkdownDescription: "Port of both hosts."},
			"major_version": schema.Int64Attribute{
				Optional: true, Computed: true,
				// A cluster of a state that does not have the version yet is not
				// replaced for it: the platform refuses another version itself.
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIf(
					func(_ context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = !req.StateValue.IsNull()
					}, "Another version is a new cluster.", "Another version is a new cluster.")},
				MarkdownDescription: "Major version of PostgreSQL, such as `18`. Omit for the platform's default. " +
					"The version of a cluster cannot be changed: **changing it destroys the cluster with its data and creates an empty one.** " +
					"To move to another version, create a second cluster and copy the data.",
			},
			"version": schema.StringAttribute{Computed: true, MarkdownDescription: "The release the cluster runs, such as `18.7`. Null while it is not known, shortly after the create."},
		},
	}
}

func (r *postgresClusterResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (m *postgresClusterModel) input() platform.PostgresClusterInput {
	return platform.PostgresClusterInput{
		Name: m.Name.ValueString(),
		Spec: platform.PostgresSpec{
			Instances: int(m.Instances.ValueInt64()),
			Storage:   platform.PostgresStorage{Size: m.StorageSize.ValueString()},
			Resources: resourcesOf(m.CPURequest, m.MemoryRequest, m.CPULimit, m.MemoryLimit),
		},
	}
}

func (m *postgresClusterModel) set(a *platform.PostgresCluster, tenant string) {
	m.ReadOnlyHost, m.Port = types.StringPointerValue(a.Endpoints.ReadOnlyHost), types.Int64Value(int64(a.Endpoints.Port))
	m.Version = types.StringNull()
	if a.Status != nil && a.Status.Version != nil {
		m.Version = types.StringValue(*a.Status.Version)
	}
	switch {
	case a.Spec.MajorVersion != nil:
		m.MajorVersion = types.Int64Value(int64(*a.Spec.MajorVersion))
	case m.MajorVersion.IsUnknown():
		m.MajorVersion = types.Int64Null() // not known yet; a later refresh has it
	}
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	m.Instances = types.Int64Value(int64(a.Spec.Instances))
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
	in := plan.input()
	if known(plan.MajorVersion) {
		major := int(plan.MajorVersion.ValueInt64())
		in.Spec.MajorVersion = &major
	}
	created, err := r.api.CreatePostgresCluster(ctx, in)
	if err != nil {
		apiError(&resp.Diagnostics, "create the PostgreSQL cluster", err)
		return
	}
	plan.set(created, r.api.Tenant())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *postgresClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state postgresClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cluster, err := r.api.GetPostgresCluster(ctx, state.Name.ValueString())
	if platform.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the PostgreSQL cluster", err)
		return
	}
	state.set(cluster, r.api.Tenant())
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *postgresClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan postgresClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.api.UpdatePostgresCluster(ctx, plan.input())
	if err != nil {
		apiError(&resp.Diagnostics, "update the PostgreSQL cluster", err)
		return
	}
	plan.set(updated, r.api.Tenant())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *postgresClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state postgresClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeletePostgresCluster(ctx, state.Name.ValueString(), false)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the PostgreSQL cluster", err)
	}
}

func (r *postgresClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// poolerInstancesMost is how many instances a pooler can have.
const poolerInstancesMost = 5

type postgresPoolerResource struct{ api *platform.Client }

type postgresPoolerModel struct {
	ID                   types.String `tfsdk:"id"`
	Cluster              types.String `tfsdk:"cluster"`
	Type                 types.String `tfsdk:"type"`
	PoolMode             types.String `tfsdk:"pool_mode"`
	PoolSize             types.Int64  `tfsdk:"pool_size"`
	Instances            types.Int64  `tfsdk:"instances"`
	Host                 types.String `tfsdk:"host"`
	Port                 types.Int64  `tfsdk:"port"`
	MaxClientConnections types.Int64  `tfsdk:"max_client_connections"`
}

func NewPostgresPoolerResource() resource.Resource { return &postgresPoolerResource{} }

func (r *postgresPoolerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_postgres_pooler"
}

func (r *postgresPoolerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	keepNumber := []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A connection pooler (PgBouncer) in front of an `rso_postgres_cluster`, for applications that open many connections. " +
			"They connect to its `host` in place of the cluster's, with the same database, user and password. A cluster has at most one of each `type`.\n\n" +
			"The database is not touched when a pooler is created, changed or destroyed. Destroying it ends the connections through it. " +
			"Each instance counts towards the quota and the bill like a small PostgreSQL instance. Creating it where the cluster has a pooler of that type already takes that one over.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`cluster/type`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Name of the PostgreSQL cluster. Changing it creates a new pooler."},
			"type": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(platform.PoolerReadWrite),
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "`RW` (default) for the primary, or `RO` for the replicas, which needs a cluster of at least 2 instances. Changing it creates a new pooler."},
			"pool_mode": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keep,
				MarkdownDescription: "`SESSION`: a client keeps its database connection until it disconnects, which works with every application. " +
					"`TRANSACTION`: only during a transaction, which serves many more clients, but `SET`, `LISTEN`, temporary tables and advisory locks held across transactions do not work. " +
					"Left out: `SESSION` for a new pooler, and then as it is."},
			"pool_size": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepNumber,
				MarkdownDescription: "Database connections each instance keeps for each pair of user and database. Left out: 20 for a new pooler, and then as it is."},
			"instances": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: keepNumber,
				MarkdownDescription: "Number of pooler instances, 1 to 5. Left out: 1 for a new pooler, and then as it is."},
			"host":                   schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "In-cluster host name to connect to."},
			"port":                   schema.Int64Attribute{Computed: true, PlanModifiers: keepNumber, MarkdownDescription: "Port to connect to."},
			"max_client_connections": schema.Int64Attribute{Computed: true, MarkdownDescription: "Clients each instance accepts at the same time."},
		},
	}
}

func (r *postgresPoolerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *postgresPoolerResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg postgresPoolerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkOneOf(&resp.Diagnostics, path.Root("type"), cfg.Type, platform.PoolerReadWrite, platform.PoolerReadOnly)
	checkOneOf(&resp.Diagnostics, path.Root("pool_mode"), cfg.PoolMode, platform.PoolSession, platform.PoolTransaction)
	checkRange(&resp.Diagnostics, path.Root("instances"), cfg.Instances, 1, poolerInstancesMost, "instances")
	if known(cfg.PoolSize) && cfg.PoolSize.ValueInt64() < 1 {
		resp.Diagnostics.AddAttributeError(path.Root("pool_size"), "Value out of range", "pool_size is at least 1.")
	}
}

// input leaves what is unknown at zero, which leaves it to the platform.
func (m *postgresPoolerModel) input() platform.PostgresPoolerInput {
	return platform.PostgresPoolerInput{
		Cluster: m.Cluster.ValueString(), Type: m.Type.ValueString(), PoolMode: m.PoolMode.ValueString(),
		PoolSize: int(m.PoolSize.ValueInt64()), Instances: int(m.Instances.ValueInt64()),
	}
}

func (m *postgresPoolerModel) set(p *platform.PostgresPooler) {
	m.ID = types.StringValue(m.Cluster.ValueString() + "/" + p.Type)
	m.Type, m.PoolMode = types.StringValue(p.Type), types.StringValue(p.PoolMode)
	m.PoolSize, m.Instances = types.Int64Value(int64(p.PoolSize)), types.Int64Value(int64(p.Instances))
	m.Host, m.Port = types.StringValue(p.Host), types.Int64Value(int64(p.Port))
	m.MaxClientConnections = types.Int64Value(int64(p.MaxClientConnections))
}

func (r *postgresPoolerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan postgresPoolerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pooler, err := r.api.SetPostgresPooler(ctx, plan.input())
	if err != nil {
		apiError(&resp.Diagnostics, "create the connection pooler", err)
		return
	}
	plan.set(pooler)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *postgresPoolerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state postgresPoolerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pooling, err := r.api.GetPostgresPooling(ctx, state.Cluster.ValueString())
	if isGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the connection pooler", err)
		return
	}
	for i := range pooling.Poolers {
		if pooling.Poolers[i].Type == state.Type.ValueString() {
			state.set(&pooling.Poolers[i])
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *postgresPoolerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan postgresPoolerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pooler, err := r.api.SetPostgresPooler(ctx, plan.input())
	if err != nil {
		apiError(&resp.Diagnostics, "change the connection pooler", err)
		return
	}
	plan.set(pooler)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *postgresPoolerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state postgresPoolerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.api.RemovePostgresPooler(ctx, state.Cluster.ValueString(), state.Type.ValueString()); err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "remove the connection pooler", err)
	}
}

func (r *postgresPoolerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, kind, ok := strings.Cut(req.ID, "/")
	if !ok || cluster == "" || (kind != platform.PoolerReadWrite && kind != platform.PoolerReadOnly) {
		resp.Diagnostics.AddError("Invalid import id", "Import a connection pooler as cluster/type, such as shop/RW. The types are RW and RO.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("type"), kind)...)
}

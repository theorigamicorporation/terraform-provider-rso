// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type postgresDatabaseResource struct{ api *platform.Client }

type postgresDatabaseModel struct {
	ID            types.String `tfsdk:"id"`
	Cluster       types.String `tfsdk:"cluster"`
	Name          types.String `tfsdk:"name"`
	Owner         types.String `tfsdk:"owner"`
	ReclaimPolicy types.String `tfsdk:"reclaim_policy"`
}

func NewPostgresDatabaseResource() resource.Resource { return &postgresDatabaseResource{} }

func (r *postgresDatabaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_postgres_database"
}

func (r *postgresDatabaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An additional database inside an `rso_postgres_cluster`. The cluster already comes with a database " +
			"`app` owned by the role `app`; this adds more.\n\n" +
			"`owner` and `reclaim_policy` change in place. Destroying the resource removes the database from the platform's " +
			"management; PostgreSQL drops it and its data only when `reclaim_policy` is `delete`. With `retain` (the default) " +
			"the data stays in the cluster, and creating a database of the same name again takes it back over.\n\n" +
			"~> Requires a platform release with `updatePostgresDatabase` and `deletePostgresDatabase`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`<cluster>/<name>`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Name of the `rso_postgres_cluster` the database lives in."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Database name, unique within the tenant (not only within the cluster)."},
			"owner": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("app"),
				MarkdownDescription: "Existing PostgreSQL role that owns the database. Default `app`, the role every cluster has."},
			"reclaim_policy": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("retain"),
				MarkdownDescription: "What happens to the data when the database is destroyed: `retain` (default) keeps it in the cluster, `delete` drops it."},
		},
	}
}

func (r *postgresDatabaseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

type postgresDatabaseAPI struct {
	Name          string  `json:"name"`
	Owner         string  `json:"owner"`
	ReclaimPolicy *string `json:"databaseReclaimPolicy"`
	ClusterName   string  `json:"clusterName"`
}

func (m *postgresDatabaseModel) set(a postgresDatabaseAPI) {
	m.ID = types.StringValue(a.ClusterName + "/" + a.Name)
	m.Cluster = types.StringValue(a.ClusterName)
	m.Name = types.StringValue(a.Name)
	m.Owner = types.StringValue(a.Owner)
	// The operator's own default when the object carries none.
	m.ReclaimPolicy = types.StringValue("retain")
	if a.ReclaimPolicy != nil && *a.ReclaimPolicy != "" {
		m.ReclaimPolicy = types.StringValue(*a.ReclaimPolicy)
	}
}

func (r *postgresDatabaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan postgresDatabaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		DB postgresDatabaseAPI `json:"createPostgresDatabase"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $ns: String!, $input: DatabaseInput!) { createPostgresDatabase(clusterId: $c, namespace: $ns, input: $input) { name owner databaseReclaimPolicy clusterName } }`,
		map[string]any{"c": cluster, "ns": r.api.Tenant(), "input": map[string]any{
			"name": plan.Name.ValueString(), "owner": plan.Owner.ValueString(),
			"databaseReclaimPolicy": plan.ReclaimPolicy.ValueString(), "clusterName": plan.Cluster.ValueString(),
		}}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the database", err)
		return
	}
	plan.ID = types.StringValue(plan.Cluster.ValueString() + "/" + plan.Name.ValueString())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *postgresDatabaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state postgresDatabaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		List struct {
			Items []postgresDatabaseAPI `json:"items"`
		} `json:"postgresDatabasesByCluster"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `query($c: ID!, $ns: String!, $cn: String!) { postgresDatabasesByCluster(clusterId: $c, namespace: $ns, clusterName: $cn) { items { name owner databaseReclaimPolicy clusterName } } }`,
		map[string]any{"c": cluster, "ns": r.api.Tenant(), "cn": state.Cluster.ValueString()}, &out)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "read the database", err)
		return
	}
	for _, db := range out.List.Items {
		if db.Name == state.Name.ValueString() {
			state.set(db)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *postgresDatabaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan postgresDatabaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		DB postgresDatabaseAPI `json:"updatePostgresDatabase"`
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $ns: String!, $input: UpdateDatabaseInput!) { updatePostgresDatabase(clusterId: $c, namespace: $ns, input: $input) { name owner databaseReclaimPolicy clusterName } }`,
		map[string]any{"c": cluster, "ns": r.api.Tenant(), "input": map[string]any{
			"name": plan.Name.ValueString(), "clusterName": plan.Cluster.ValueString(),
			"owner": plan.Owner.ValueString(), "databaseReclaimPolicy": plan.ReclaimPolicy.ValueString(),
		}}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "update the database", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *postgresDatabaseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state postgresDatabaseModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cluster, err := r.api.ClusterID(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "find the region's cluster", err)
		return
	}
	err = r.api.Do(ctx, `mutation($c: ID!, $ns: String!, $cn: String!, $n: String!) { deletePostgresDatabase(clusterId: $c, namespace: $ns, clusterName: $cn, name: $n) }`,
		map[string]any{"c": cluster, "ns": r.api.Tenant(), "cn": state.Cluster.ValueString(), "n": state.Name.ValueString()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the database", err)
	}
}

// ImportState takes `<cluster>/<name>`.
func (r *postgresDatabaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, name, ok := strings.Cut(req.ID, "/")
	if !ok || cluster == "" || name == "" {
		resp.Diagnostics.AddError("Invalid import id", "Expected <cluster>/<name>, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

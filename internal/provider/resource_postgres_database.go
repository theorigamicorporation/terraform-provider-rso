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

func (m *postgresDatabaseModel) set(a platform.PostgresDatabase) {
	m.ID = types.StringValue(a.Cluster + "/" + a.Name)
	m.Cluster = types.StringValue(a.Cluster)
	m.Name = types.StringValue(a.Name)
	m.Owner = types.StringValue(a.Owner)
	// The platform's own default when the database carries none.
	m.ReclaimPolicy = types.StringValue("retain")
	if a.ReclaimPolicy != nil && *a.ReclaimPolicy != "" {
		m.ReclaimPolicy = types.StringValue(*a.ReclaimPolicy)
	}
}

func (m *postgresDatabaseModel) input() platform.PostgresDatabase {
	return platform.PostgresDatabase{
		Cluster: m.Cluster.ValueString(), Name: m.Name.ValueString(), Owner: m.Owner.ValueString(),
		ReclaimPolicy: textPtr(m.ReclaimPolicy),
	}
}

func (r *postgresDatabaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan postgresDatabaseModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.CreatePostgresDatabase(ctx, plan.input()); err != nil {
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
	databases, err := r.api.ListPostgresDatabases(ctx, state.Cluster.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "read the database", err)
		return
	}
	for _, db := range databases {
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
	if _, err := r.api.UpdatePostgresDatabase(ctx, plan.input()); err != nil {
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
	err := r.api.DeletePostgresDatabase(ctx, state.Cluster.ValueString(), state.Name.ValueString())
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

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type serviceAccountResource struct{ api *platform.Client }

type serviceAccountModel struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	ExpiresAt types.String `tfsdk:"expires_at"`
	Token     types.String `tfsdk:"token"`
	Status    types.String `tfsdk:"status"`
}

func NewServiceAccountResource() resource.Resource { return &serviceAccountResource{} }

func (r *serviceAccountResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_account"
}

func (r *serviceAccountResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A machine identity for CI, Terraform or `docker login`. The token is returned once, at creation, and stored in state.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Account name (2-50 characters). Changing it creates a new account."},
			"expires_at": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "RFC 3339 instant the token expires, at most 365 days ahead. Changing it creates a new account.",
			},
			"token":  schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "The account's secret.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "`ACTIVE`, `EXPIRED` or `INACTIVE`."},
		},
	}
}

func (r *serviceAccountResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

type serviceAccountAPI struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

func (r *serviceAccountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serviceAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := time.Parse(time.RFC3339, plan.ExpiresAt.ValueString()); err != nil {
		resp.Diagnostics.AddError("Invalid expires_at", "expires_at must be an RFC 3339 timestamp, e.g. 2027-01-01T00:00:00Z.")
		return
	}
	var out struct {
		Created struct {
			ServiceAccount serviceAccountAPI `json:"serviceAccount"`
			Token          string            `json:"token"`
		} `json:"createServiceAccount"`
	}
	err := r.api.Do(ctx, `mutation($input: CreateServiceAccountInput!) { createServiceAccount(input: $input) { token serviceAccount { id name status } } }`,
		map[string]any{"input": map[string]any{"name": plan.Name.ValueString(), "expiresAt": plan.ExpiresAt.ValueString()}}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the service account", err)
		return
	}
	plan.ID = types.StringValue(out.Created.ServiceAccount.ID)
	plan.Status = types.StringValue(out.Created.ServiceAccount.Status)
	plan.Token = types.StringValue(out.Created.Token)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serviceAccountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serviceAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Accounts []serviceAccountAPI `json:"serviceAccounts"`
	}
	if err := r.api.Do(ctx, `query { serviceAccounts { id name status } }`, nil, &out); err != nil {
		apiError(&resp.Diagnostics, "list service accounts", err)
		return
	}
	for _, a := range out.Accounts {
		if a.ID == state.ID.ValueString() {
			state.Status = types.StringValue(a.Status)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *serviceAccountResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan serviceAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serviceAccountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serviceAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.Do(ctx, `mutation($id: ID!) { deleteServiceAccount(id: $id) }`, map[string]any{"id": state.ID.ValueString()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the service account", err)
	}
}

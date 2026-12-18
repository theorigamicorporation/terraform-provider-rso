// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type queueCredentialResource struct{ api *platform.Client }

type queueCredentialModel struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
	Host     types.String `tfsdk:"host"`
	Port     types.Int64  `tfsdk:"port"`
	Vhost    types.String `tfsdk:"vhost"`
	URI      types.String `tfsdk:"uri"`
}

func NewQueueCredentialResource() resource.Resource { return &queueCredentialResource{} }

func (r *queueCredentialResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_queue_credential"
}

func (r *queueCredentialResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An AMQP login for the tenant's queues, for a workload that needs acknowledgements or a " +
			"long-lived consumer.\n\n" +
			"The login reaches every queue and topic of the tenant, works from inside the platform's cluster only, and " +
			"cannot declare queues or exchanges: declare them with `rso_queue` and `rso_topic` and let the client use " +
			"passive declares.\n\n" +
			"~> The password is shown once, at creation, and is stored in the Terraform state. It cannot be imported.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Same as `name`.", PlanModifiers: keep},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "Credential name, unique within the tenant.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"username": schema.StringAttribute{Computed: true, MarkdownDescription: "AMQP user name.", PlanModifiers: keep},
			"password": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "AMQP password.", PlanModifiers: keep},
			"host":     schema.StringAttribute{Computed: true, MarkdownDescription: "Broker host name inside the cluster.", PlanModifiers: keep},
			"port": schema.Int64Attribute{Computed: true, MarkdownDescription: "Broker port.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"vhost": schema.StringAttribute{Computed: true, MarkdownDescription: "The tenant's virtual host.", PlanModifiers: keep},
			"uri": schema.StringAttribute{Computed: true, Sensitive: true,
				MarkdownDescription: "Complete `amqp://` connection string, password included.", PlanModifiers: keep},
		},
	}
}

func (r *queueCredentialResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *queueCredentialResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan queueCredentialModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	c, err := r.api.CreateQueueCredential(ctx, plan.Name.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "create the queue credential", err)
		return
	}
	plan.ID = plan.Name
	plan.Username, plan.Password = types.StringValue(c.Username), types.StringValue(c.Password)
	plan.Host, plan.Port = types.StringValue(c.Host), types.Int64Value(int64(c.Port))
	plan.Vhost, plan.URI = types.StringValue(c.Vhost), types.StringValue(c.URI)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *queueCredentialResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state queueCredentialModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	credentials, err := r.api.ListQueueCredentials(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "read the queue credential", err)
		return
	}
	for _, item := range credentials {
		if item.Name == state.Name.ValueString() {
			return // the secret part is never read back; the state keeps it
		}
	}
	resp.State.RemoveResource(ctx)
}

// Update is never called: the only argument forces replacement.
func (r *queueCredentialResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan queueCredentialModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *queueCredentialResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state queueCredentialModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteQueueCredential(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the queue credential", err)
	}
}

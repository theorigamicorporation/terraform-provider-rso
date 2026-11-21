package provider

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/client"
)

type secretResource struct{ api *client.Client }

type secretModel struct {
	ID   types.String `tfsdk:"id"`
	Name types.String `tfsdk:"name"`
	Data types.Map    `tfsdk:"data"`
	Type types.String `tfsdk:"type"`
}

func NewSecretResource() resource.Resource { return &secretResource{} }

func (r *secretResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret"
}

func (r *secretResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A secret in the tenant's namespace, for the tenant's workloads to mount or read as environment variables.\n\n" +
			"~> The API can create and list secrets but **cannot change or delete them**. Changing `name` or `data` plans a " +
			"replacement that will fail because the old secret still exists: use a new name instead. `terraform destroy` " +
			"only forgets the secret and says so; remove it in the console.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Secret name, unique within the tenant.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"data": schema.MapAttribute{
				Required: true, Sensitive: true, ElementType: types.StringType,
				MarkdownDescription: "Key/value pairs, in plain text (the platform encodes them). Values are never read back.",
				PlanModifiers:       []planmodifier.Map{mapplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{Computed: true, MarkdownDescription: "Kubernetes secret type, `Opaque` for secrets made here.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *secretResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *secretResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan secretModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	values := map[string]string{}
	resp.Diagnostics.Append(plan.Data.ElementsAs(ctx, &values, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	items := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		items = append(items, map[string]any{"key": k, "value": values[k]})
	}
	var out struct {
		Created *struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"createSecret"`
	}
	err := r.api.Do(ctx, `mutation($input: CreateSecretInput!) { createSecret(input: $input) { name type } }`,
		map[string]any{"input": map[string]any{"name": plan.Name.ValueString(), "data": items}}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the secret", err)
		return
	}
	plan.ID = types.StringValue(plan.Name.ValueString())
	plan.Type = types.StringValue("Opaque")
	if out.Created != nil && out.Created.Type != "" {
		plan.Type = types.StringValue(out.Created.Type)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *secretResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state secretModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The list, not `secret(name:)`: a missing secret there is an opaque
	// cluster error, and here it is simply absent.
	var out struct {
		Secrets []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"secrets"`
	}
	if err := r.api.Do(ctx, `query { secrets { name type } }`, nil, &out); err != nil {
		apiError(&resp.Diagnostics, "read the secret", err)
		return
	}
	for _, s := range out.Secrets {
		if s.Name == state.Name.ValueString() {
			if s.Type != "" {
				state.Type = types.StringValue(s.Type)
			}
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *secretResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Every argument forces replacement; nothing to update in place.
	var plan secretModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *secretResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state secretModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.AddWarning("Secret not deleted",
		"The RSO API has no operation to delete a secret. \""+state.Name.ValueString()+
			"\" was removed from the Terraform state only and still exists; delete it in the console.")
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type aiAPIKeyResource struct{ api *platform.Client }

type aiAPIKeyModel struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Models    types.List   `tfsdk:"models"`
	ExpiresAt types.String `tfsdk:"expires_at"`
	Secret    types.String `tfsdk:"secret"`
	Preview   types.String `tfsdk:"preview"`
	CreatedAt types.String `tfsdk:"created_at"`
}

// aiAPIKeyName is the platform's rule for the name of a key.
var aiAPIKeyName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func NewAIAPIKeyResource() resource.Resource { return &aiAPIKeyResource{} }

func (r *aiAPIKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ai_api_key"
}

func (r *aiAPIKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A static API key for the platform's inference API, for a program that cannot sign in: " +
			"it is sent as `Authorization: Bearer <key>` (the `api_key` of a client library for the chat completions " +
			"format) or as `x-api-key`.\n\n" +
			"The key belongs to the tenant, works for inference only, and its usage is metered and billed to the tenant " +
			"under the key's name. It may be limited to some models and may expire.\n\n" +
			"A key cannot be changed: changing any argument revokes it and creates another, with a new secret. " +
			"Destroying the resource revokes the key, which stops working at once. A key revoked elsewhere is created " +
			"again by the next apply. An expired key stays in the state until `expires_at` is changed.\n\n" +
			"~> The secret is shown once, at creation, and is stored in the Terraform state. It cannot be imported.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Identifier of the key.", PlanModifiers: keep},
			"name": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "Key name, unique among the tenant's keys: lower-case letters, digits and dashes, " +
					"at most 63 characters. Usage is reported under it. Changing it creates a new key.",
			},
			"models": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
				MarkdownDescription: "Models the key may use, at most 50. An entry with a tag (`qwen3:8b`) is that model, " +
					"one without (`qwen3`) is every tag of it. Omit for every model. Changing it creates a new key.",
			},
			"expires_at": schema.StringAttribute{
				Optional: true, PlanModifiers: replace,
				MarkdownDescription: "RFC 3339 instant the key stops working, in the future. Omit for a key that does not " +
					"expire. Changing it creates a new key.",
			},
			"secret": schema.StringAttribute{
				Computed: true, Sensitive: true, PlanModifiers: keep,
				MarkdownDescription: "The key itself. Known only when the key is created.",
			},
			"preview": schema.StringAttribute{
				Computed: true, PlanModifiers: keep,
				MarkdownDescription: "The start of the key, to tell keys apart. Not a secret.",
			},
			"created_at": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "RFC 3339 instant the key was created."},
		},
	}
}

func (r *aiAPIKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *aiAPIKeyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg aiAPIKeyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !cfg.Name.IsNull() && !cfg.Name.IsUnknown() && !aiAPIKeyName.MatchString(cfg.Name.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid name",
			"name must be lower-case letters, digits and dashes, start and end with a letter or digit, and be at most 63 characters long.")
	}
	if !cfg.ExpiresAt.IsNull() && !cfg.ExpiresAt.IsUnknown() {
		if _, err := time.Parse(time.RFC3339, cfg.ExpiresAt.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("expires_at"), "Invalid expires_at",
				"expires_at must be an RFC 3339 timestamp, e.g. 2027-01-01T00:00:00Z.")
		}
	}
}

func (r *aiAPIKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan aiAPIKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := platform.AIAPIKeyInput{Name: plan.Name.ValueString()}
	if !plan.Models.IsNull() {
		resp.Diagnostics.Append(plan.Models.ElementsAs(ctx, &input.Models, false)...)
	}
	if !plan.ExpiresAt.IsNull() {
		expires, err := time.Parse(time.RFC3339, plan.ExpiresAt.ValueString())
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("expires_at"), "Invalid expires_at",
				"expires_at must be an RFC 3339 timestamp, e.g. 2027-01-01T00:00:00Z.")
		}
		input.ExpiresAt = expires
	}
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateAIAPIKey(ctx, input)
	if err != nil {
		apiError(&resp.Diagnostics, "create the inference API key", err)
		return
	}
	// The arguments stay as written: the platform keeps the same key under
	// its own spelling of a model name or an instant.
	plan.ID = types.StringValue(created.APIKey.ID)
	plan.Secret = types.StringValue(created.Secret)
	plan.Preview = types.StringValue(created.APIKey.Preview)
	plan.CreatedAt = types.StringValue(created.APIKey.CreatedAt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *aiAPIKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state aiAPIKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	key, err := r.api.FindAIAPIKey(ctx, state.ID.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the inference API key", err)
		return
	}
	if key == nil {
		// The platform lists no revoked key: gone and revoked look the same.
		resp.State.RemoveResource(ctx)
	}
	// A key never changes and its secret is never read back: the state keeps it.
}

// Update is never called: every argument forces replacement.
func (r *aiAPIKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan aiAPIKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *aiAPIKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state aiAPIKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.RevokeAIAPIKey(ctx, state.ID.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "revoke the inference API key", err)
	}
}

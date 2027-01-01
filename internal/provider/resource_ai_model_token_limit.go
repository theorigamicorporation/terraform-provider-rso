// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type aiModelTokenLimitResource struct{ api *platform.Client }

type aiModelTokenLimitModel struct {
	ID                types.String `tfsdk:"id"`
	Model             types.String `tfsdk:"model"`
	MonthlyTokenLimit types.Int64  `tfsdk:"monthly_token_limit"`
}

// aiModelName is the platform's rule for the model of a limit.
var aiModelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

func NewAIModelTokenLimitResource() resource.Resource { return &aiModelTokenLimitResource{} }

func (r *aiModelTokenLimitResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ai_model_token_limit"
}

func (r *aiModelTokenLimitResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "How many tokens all keys and users of the tenant together may use of one model in a calendar month (UTC). " +
			"Past it the inference API answers 429 for that model until the next month; other models go on. " +
			"The tenant's quota (`aiTokens`) and the limit of a key (`monthly_token_limit` of `rso_ai_api_key`) hold as well, whichever is reached first.\n\n" +
			"Only a model that is listed has a limit of its own. Destroying the resource takes the limit away. " +
			"Creating it for a model that has a limit already replaces that limit.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The model."},
			"model": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Name of the model with its tag, such as `qwen3:8b`. Without a tag it is `latest`, not every tag. Changing it moves the limit to the other model.",
			},
			"monthly_token_limit": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "Tokens a month, prompt and answer together. `0` switches the model off for the tenant. It changes in place.",
			},
		},
	}
}

func (r *aiModelTokenLimitResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *aiModelTokenLimitResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg aiModelTokenLimitModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(cfg.Model) && !aiModelName.MatchString(cfg.Model.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("model"), "Invalid model", "model must be the name of a model, such as qwen3:8b.")
	}
	checkRange(&resp.Diagnostics, path.Root("monthly_token_limit"), cfg.MonthlyTokenLimit, 0, maxTokenLimit, "monthly_token_limit")
}

// sameAIModel tells whether two names are one model: a missing tag is latest,
// and library/ says nothing.
func sameAIModel(a, b string) bool {
	plain := func(name string) string { return strings.TrimSuffix(strings.TrimPrefix(name, "library/"), ":latest") }
	return plain(a) == plain(b)
}

func (r *aiModelTokenLimitResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan aiModelTokenLimitModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.SetAIModelTokenLimit(ctx, plan.Model.ValueString(), float64(plan.MonthlyTokenLimit.ValueInt64())); err != nil {
		apiError(&resp.Diagnostics, "limit the tokens of the model", err)
		return
	}
	plan.ID = plan.Model
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *aiModelTokenLimitResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state aiModelTokenLimitModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	limits, err := r.api.ListAIModelTokenLimits(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "read the token limits of the models", err)
		return
	}
	for _, limit := range limits {
		if sameAIModel(limit.Model, state.ID.ValueString()) {
			state.Model, state.MonthlyTokenLimit = state.ID, types.Int64Value(int64(limit.Limit))
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *aiModelTokenLimitResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan aiModelTokenLimitModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.SetAIModelTokenLimit(ctx, plan.Model.ValueString(), float64(plan.MonthlyTokenLimit.ValueInt64())); err != nil {
		apiError(&resp.Diagnostics, "change the token limit of the model", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *aiModelTokenLimitResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state aiModelTokenLimitModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.api.RemoveAIModelTokenLimit(ctx, state.Model.ValueString()); err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "remove the token limit of the model", err)
	}
}

func (r *aiModelTokenLimitResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

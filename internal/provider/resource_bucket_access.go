// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// bucketAccessKinds are the values of kind and what the SDK calls them.
var bucketAccessKinds = map[string]platform.Workload{
	"APP": platform.WorkloadApp, "WORKER": platform.WorkloadWorker, "SCHEDULED_JOB": platform.WorkloadScheduledJob,
}

// bucketAccessMost is how many buckets one workload can use.
const bucketAccessMost = 10

type bucketAccessResource struct{ api *platform.Client }

type bucketAccessModel struct {
	ID      types.String `tfsdk:"id"`
	Kind    types.String `tfsdk:"kind"`
	Name    types.String `tfsdk:"name"`
	Buckets types.Set    `tfsdk:"buckets"`
}

func NewBucketAccessResource() resource.Resource { return &bucketAccessResource{} }

func (r *bucketAccessResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bucket_access"
}

func (r *bucketAccessResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lets an app, a worker or a scheduled job use buckets without an access key. The S3 libraries in it get short-lived " +
			"credentials by themselves, for the buckets listed here and no other, and there is no secret to store or to rotate.\n\n" +
			"Creating and destroying it deploys the app again or restarts the worker; a scheduled job has it from its next run. " +
			"Changing `buckets` restarts nothing. What is taken away keeps working for up to 30 minutes.\n\n" +
			"The platform refuses it while the workload sets an access key or another of the `AWS_` variables itself, and for a worker or a scheduled job " +
			"whose image is neither in a registry of the tenant nor named with its digest. It needs the role Admin, and so does deploying the workload from then on.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`kind/name`."},
			"kind": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "What uses the buckets: `APP`, `WORKER` or `SCHEDULED_JOB`."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "Its name. Refer to the resource (`rso_app.web.name`) so that Terraform creates it first."},
			"buckets": schema.SetNestedAttribute{Required: true, NestedObject: bucketGrantObject(),
				MarkdownDescription: "The buckets it can use, ten at most. `[]` keeps the access on, to nothing."},
		},
	}
}

func (r *bucketAccessResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *bucketAccessResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg bucketAccessModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkOneOf(&resp.Diagnostics, path.Root("kind"), cfg.Kind, sortedNames(bucketAccessKinds)...)
	checkBucketGrants(ctx, &resp.Diagnostics, path.Root("buckets"), cfg.Buckets)
	if n := len(cfg.Buckets.Elements()); n > bucketAccessMost {
		resp.Diagnostics.AddAttributeError(path.Root("buckets"), "Too many buckets", fmt.Sprintf("At most %d buckets, not %d.", bucketAccessMost, n))
	}
}

func (m *bucketAccessModel) workload() (platform.Workload, string) {
	return bucketAccessKinds[m.Kind.ValueString()], m.Name.ValueString()
}

func (r *bucketAccessResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bucketAccessModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	grants := bucketGrants(ctx, diags, plan.Buckets)
	if diags.HasError() {
		return
	}
	workload, name := plan.workload()
	plan.ID = types.StringValue(plan.Kind.ValueString() + "/" + name)
	now, err := r.api.GetBucketAccess(ctx, workload, name)
	if err != nil {
		apiError(diags, "read the bucket access", err)
		return
	}
	if now.Enabled && len(now.Buckets) > 0 {
		diags.AddError("Bucket access exists", fmt.Sprintf(
			"The %s %s can already use buckets without a key. Nothing was changed. To manage that access here, import it: terraform import rso_bucket_access.<name> %s",
			string(workload), name, plan.ID.ValueString()))
		return
	}
	if !now.Enabled {
		if _, err := r.api.EnableBucketAccess(ctx, workload, name); err != nil {
			apiError(diags, "give the "+string(workload)+" access to buckets", err)
			return
		}
	}
	// It is on from here: an error below leaves it in the state, as tainted.
	diags.Append(resp.State.Set(ctx, &plan)...)
	r.grant(ctx, diags, &plan, grants)
}

// grant sets the buckets.
func (r *bucketAccessResource) grant(ctx context.Context, diags *diag.Diagnostics, m *bucketAccessModel, grants []platform.BucketGrant) bool {
	workload, name := m.workload()
	if _, err := r.api.SetBucketAccess(ctx, workload, name, grants); err != nil {
		apiError(diags, "set the buckets of the "+string(workload), err)
		return false
	}
	return true
}

func (r *bucketAccessResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketAccessModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	workload, name := state.workload()
	access, err := r.api.GetBucketAccess(ctx, workload, name)
	if isGone(err) || (err == nil && !access.Enabled) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the bucket access", err)
		return
	}
	state.Buckets = bucketGrantSet(ctx, &resp.Diagnostics, access.Buckets)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *bucketAccessResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan bucketAccessModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	grants := bucketGrants(ctx, &resp.Diagnostics, plan.Buckets)
	if resp.Diagnostics.HasError() || !r.grant(ctx, &resp.Diagnostics, &plan, grants) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketAccessResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state bucketAccessModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	workload, name := state.workload()
	if _, err := r.api.DisableBucketAccess(ctx, workload, name); err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "take the access to buckets away", err)
	}
}

func (r *bucketAccessResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	kind, name, ok := strings.Cut(req.ID, "/")
	if _, offered := bucketAccessKinds[kind]; !ok || !offered || name == "" {
		resp.Diagnostics.AddError("Invalid import id", "Import bucket access as KIND/name, such as APP/web. The kinds are APP, SCHEDULED_JOB and WORKER.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("kind"), kind)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}

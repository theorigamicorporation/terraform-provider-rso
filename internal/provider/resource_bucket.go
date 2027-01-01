// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// ---- rso_bucket -------------------------------------------------------------

type bucketResource struct{ api *platform.Client }

type bucketModel struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	Bucket   types.String `tfsdk:"bucket"`
	Endpoint types.String `tfsdk:"endpoint"`
	Region   types.String `tfsdk:"region"`

	bucketSettingsModel
}

func NewBucketResource() resource.Resource { return &bucketResource{} }

func (r *bucketResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bucket"
}

func (r *bucketResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An S3-compatible object storage bucket. Its name on the S3 endpoint is `bucket`, not `name`: use `bucket`, " +
			"`endpoint` and `region` with any S3 client, with path-style addressing and an `rso_bucket_key`. " +
			"Buckets are created and destroyed only through this resource or the console, not with an S3 client. " +
			"A bucket must be empty before it can be destroyed; old versions count.\n\n" +
			"A setting that is left out (`versioning`, `public_read`, `lifecycle_rules`, `cors_rules`) is not managed here: what was chosen in the console stays. " +
			"Taking one out of the configuration again switches it off.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Display name, unique within the tenant: 3-40 lowercase letters, digits and dashes. S3 clients do not know this name; see `bucket`. Changing it creates a new bucket.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"bucket":   schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The real bucket name on the S3 endpoint: `name` with the tenant's prefix. Use this with S3 clients."},
			"endpoint": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "S3 endpoint URL."},
			"region":   schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Region to configure in S3 clients. It names where the storage is; the endpoint has a single region."},
		},
	}
	maps.Copy(resp.Schema.Attributes, bucketSettingsAttributes())
}

func (r *bucketResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (m *bucketModel) set(a platform.Bucket) {
	m.ID = types.StringValue(a.Name)
	m.Name = types.StringValue(a.Name)
	m.Bucket = types.StringValue(a.Bucket)
	m.Endpoint = types.StringValue(a.Endpoint)
	m.Region = types.StringValue(a.Region)
}

func (r *bucketResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.create(ctx, &resp.Diagnostics, &plan)
	if err != nil {
		apiError(&resp.Diagnostics, "create the bucket", err)
		return
	}
	plan.set(*created)
	plan.PublicURL = types.StringNull()
	// The bucket exists from here on: it is in the state, as tainted, when a
	// setting is refused.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	none := unmanagedBucketSettings()
	none.ObjectLock = plan.ObjectLock // made with the bucket
	if r.apply(ctx, &resp.Diagnostics, plan.Name.ValueString(), &plan.bucketSettingsModel, &none) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *bucketResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	buckets, err := r.api.ListBuckets(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "list buckets", err)
		return
	}
	for _, b := range buckets {
		if b.Name == state.Name.ValueString() {
			state.set(b)
			if state.managed() {
				settings, err := r.api.GetBucketSettings(ctx, b.Name)
				if err != nil {
					apiError(&resp.Diagnostics, "read the settings of the bucket", err)
					return
				}
				state.readSettings(ctx, &resp.Diagnostics, settings)
			}
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *bucketResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.PublicURL = state.PublicURL
	if r.apply(ctx, &resp.Diagnostics, plan.Name.ValueString(), &plan.bucketSettingsModel, &state.bucketSettingsModel) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *bucketResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteBucket(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the bucket (it must be empty)", err)
	}
}

func (r *bucketResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	r.importSettings(ctx, req.ID, resp)
}

// ---- rso_bucket_key ---------------------------------------------------------

type bucketKeyResource struct{ api *platform.Client }

type bucketKeyModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	AccessKeyID     types.String `tfsdk:"access_key_id"`
	SecretAccessKey types.String `tfsdk:"secret_access_key"`
	Buckets         types.Set    `tfsdk:"buckets"`
}

func NewBucketKeyResource() resource.Resource { return &bucketKeyResource{} }

func (r *bucketKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bucket_key"
}

func (r *bucketKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An S3 access key for the tenant's buckets. With `buckets` it reaches only those. Without, it can read and write the objects in every bucket of the tenant, " +
			"those created later included. It cannot create or delete buckets. An app, a worker or a scheduled job needs no key: see `rso_bucket_access`. The secret is returned once, at creation, and stored in state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Key name, unique within the tenant. Changing it creates a new key and revokes the old one.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"buckets": schema.SetNestedAttribute{
				Optional: true, NestedObject: bucketGrantObject(), PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
				MarkdownDescription: "The only buckets the key reaches, at least one. Left out, it reaches every bucket of the tenant. Changing it creates a new key, with a new secret. " +
					"A bucket that is deleted is taken off the key for good, so the plan then shows a new key.",
			},
			"access_key_id":     schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "S3 access key id."},
			"secret_access_key": schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keep, MarkdownDescription: "S3 secret access key."},
		},
	}
}

func (r *bucketKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *bucketKeyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg bucketKeyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(cfg.Buckets) && len(cfg.Buckets.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("buckets"), "No bucket", "A limited key needs at least one bucket. Leave buckets out for a key of every bucket of the tenant.")
	}
	checkBucketGrants(ctx, &resp.Diagnostics, path.Root("buckets"), cfg.Buckets)
}

func (r *bucketKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bucketKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var created *platform.StorageKey
	var err error
	if plan.Buckets.IsNull() {
		created, err = r.api.CreateStorageKey(ctx, plan.Name.ValueString())
	} else {
		// Never a key of every bucket here, whatever the list turned out to be:
		// the SDK refuses an empty one.
		grants := bucketGrants(ctx, &resp.Diagnostics, plan.Buckets)
		if resp.Diagnostics.HasError() {
			return
		}
		created, err = r.api.CreateScopedStorageKey(ctx, plan.Name.ValueString(), grants)
	}
	if err != nil {
		apiError(&resp.Diagnostics, "create the access key", err)
		return
	}
	plan.ID = types.StringValue(created.Name)
	plan.AccessKeyID = types.StringValue(created.AccessKeyID)
	plan.SecretAccessKey = types.StringValue(created.SecretAccessKey)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	keys, err := r.api.ListStorageKeys(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "list access keys", err)
		return
	}
	for _, k := range keys {
		if k.Name == state.Name.ValueString() {
			state.AccessKeyID = types.StringValue(k.AccessKeyID)
			state.Buckets = types.SetNull(bucketGrantType)
			if k.Scope != nil {
				state.Buckets = bucketGrantSet(ctx, &resp.Diagnostics, k.Scope)
			}
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *bucketKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan bucketKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state bucketKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteStorageKey(ctx, state.Name.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the access key", err)
	}
}

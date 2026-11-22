// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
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
			"A bucket must be empty before it can be destroyed.",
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
}

func (r *bucketResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

type bucketAPI struct {
	Name     string `json:"name"`
	Bucket   string `json:"bucket"`
	Endpoint string `json:"endpoint"`
	Region   string `json:"region"`
}

const bucketFields = `name bucket endpoint region`

func (m *bucketModel) set(a bucketAPI) {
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
	var out struct {
		Created bucketAPI `json:"createBucket"`
	}
	err := r.api.Do(ctx, `mutation($name: String!) { createBucket(name: $name) { `+bucketFields+` } }`,
		map[string]any{"name": plan.Name.ValueString()}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the bucket", err)
		return
	}
	plan.set(out.Created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Buckets []bucketAPI `json:"buckets"`
	}
	if err := r.api.Do(ctx, `query { buckets { `+bucketFields+` } }`, nil, &out); err != nil {
		apiError(&resp.Diagnostics, "list buckets", err)
		return
	}
	for _, b := range out.Buckets {
		if b.Name == state.Name.ValueString() {
			state.set(b)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *bucketResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.Do(ctx, `mutation($name: String!) { deleteBucket(name: $name) }`,
		map[string]any{"name": state.Name.ValueString()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the bucket (it must be empty)", err)
	}
}

func (r *bucketResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---- rso_bucket_key ---------------------------------------------------------

type bucketKeyResource struct{ api *platform.Client }

type bucketKeyModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	AccessKeyID     types.String `tfsdk:"access_key_id"`
	SecretAccessKey types.String `tfsdk:"secret_access_key"`
}

func NewBucketKeyResource() resource.Resource { return &bucketKeyResource{} }

func (r *bucketKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bucket_key"
}

func (r *bucketKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An S3 access key for the tenant's buckets. It can read and write the objects in every bucket of the tenant " +
			"and nothing else; it cannot create or delete buckets. The secret is returned once, at creation, and stored in state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Key name, unique within the tenant. Changing it creates a new key and revokes the old one.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"access_key_id":     schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "S3 access key id."},
			"secret_access_key": schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keep, MarkdownDescription: "S3 secret access key."},
		},
	}
}

func (r *bucketKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *bucketKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bucketKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Created struct {
			Name            string `json:"name"`
			AccessKeyID     string `json:"accessKeyId"`
			SecretAccessKey string `json:"secretAccessKey"`
		} `json:"createObjectStorageKey"`
	}
	err := r.api.Do(ctx, `mutation($name: String!) { createObjectStorageKey(name: $name) { name accessKeyId secretAccessKey } }`,
		map[string]any{"name": plan.Name.ValueString()}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "create the access key", err)
		return
	}
	plan.ID = types.StringValue(out.Created.Name)
	plan.AccessKeyID = types.StringValue(out.Created.AccessKeyID)
	plan.SecretAccessKey = types.StringValue(out.Created.SecretAccessKey)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Keys []struct {
			Name        string `json:"name"`
			AccessKeyID string `json:"accessKeyId"`
		} `json:"objectStorageKeys"`
	}
	if err := r.api.Do(ctx, `query { objectStorageKeys { name accessKeyId } }`, nil, &out); err != nil {
		apiError(&resp.Diagnostics, "list access keys", err)
		return
	}
	for _, k := range out.Keys {
		if k.Name == state.Name.ValueString() {
			state.AccessKeyID = types.StringValue(k.AccessKeyID)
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
	err := r.api.Do(ctx, `mutation($name: String!) { deleteObjectStorageKey(name: $name) }`,
		map[string]any{"name": state.Name.ValueString()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the access key", err)
	}
}

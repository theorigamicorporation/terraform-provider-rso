// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

const (
	defaultCacheTimeout = "10m"
	// cacheLeftoverTime is how long a create waits for what belonged to an
	// earlier cache of the name: its secret, address and disk go shortly
	// after it.
	cacheLeftoverTime = time.Minute
)

// cachePollInterval is how often a changing cache is looked at.
var cachePollInterval = 3 * time.Second

var cachePolicies = []string{platform.EvictAllKeysLRU, platform.EvictAllKeysLFU, platform.EvictAllKeysRandom, platform.EvictVolatileLRU,
	platform.EvictVolatileLFU, platform.EvictVolatileRandom, platform.EvictVolatileTTL, platform.EvictNothing}

type cacheResource struct{ api *platform.Client }

type cacheModel struct {
	ID             types.String  `tfsdk:"id"`
	Name           types.String  `tfsdk:"name"`
	MajorVersion   types.Int64   `tfsdk:"major_version"`
	MemoryMB       types.Int64   `tfsdk:"memory_mb"`
	EvictionPolicy types.String  `tfsdk:"eviction_policy"`
	Persistent     types.Bool    `tfsdk:"persistent"`
	DiskGB         types.Int64   `tfsdk:"disk_gb"`
	Timeout        types.String  `tfsdk:"timeout"`
	Version        types.String  `tfsdk:"version"`
	UsableMemoryMB types.Int64   `tfsdk:"usable_memory_mb"`
	VCPU           types.Float64 `tfsdk:"vcpu"`
	Status         types.String  `tfsdk:"status"`
	Host           types.String  `tfsdk:"host"`
	Port           types.Int64   `tfsdk:"port"`
	Username       types.String  `tfsdk:"username"`
	SecretName     types.String  `tfsdk:"secret_name"`
	URLKey         types.String  `tfsdk:"url_key"`
	PasswordKey    types.String  `tfsdk:"password_key"`
}

func NewCacheResource() resource.Resource { return &cacheResource{} }

func (r *cacheResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cache"
}

func (r *cacheResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	fixed := []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIfConfigured()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A managed Valkey cache, which speaks the Redis protocol, for the tenant's apps, scheduled jobs and workers in the same region. " +
			"Instances (virtual machines) cannot reach it.\n\n" +
			"**One instance, no backups.** The cache cannot be reached while it restarts, and a cache without `persistent` is empty afterwards.\n\n" +
			"**What a change does:**\n\n" +
			"- `memory_mb` and `eviction_policy` change in place and restart the cache. A persistent cache cannot get less memory, " +
			"nor more than its disk is large enough for: the plan says so.\n" +
			"- `name`, `major_version`, `persistent` and `disk_gb` create a new cache with a new password. **The data of the old one is deleted**, as by destroy.\n\n" +
			"**Password.** The platform makes it and keeps it in the secret `secret_name`. It is neither in the state nor in an output: " +
			"refer to the secret and `url_key` from an `rso_worker` or `rso_scheduled_job`. " +
			"What uses the cache reads the password when it starts: restart it after a new password was made in the console, and after Terraform created the cache anew.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Same as `name`."},
			"name": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Name, unique among the tenant's caches: 3 to 40 lower-case letters, digits and hyphens, starting with a letter. Changing it creates a new cache."},
			"major_version": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: fixed,
				MarkdownDescription: "Major version of Valkey, for example `9`. Defaults to the platform's default when the cache is created, and then stays what it is. Another one creates a new cache."},
			"memory_mb": schema.Int64Attribute{Required: true,
				MarkdownDescription: "Memory of the instance in MiB, one of the sizes the platform offers: 128, 256, 512 and so on, doubling. " +
					"Keys and connections get a part of it, `usable_memory_mb`; the rest is kept free so that a full cache makes room and is not stopped."},
			"eviction_policy": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(platform.EvictAllKeysLRU),
				MarkdownDescription: "What makes room when the cache is full. `ALLKEYS_LRU` (the default) drops the keys used longest ago, `ALLKEYS_LFU` those used least often, `ALLKEYS_RANDOM` any. " +
					"`VOLATILE_LRU`, `VOLATILE_LFU`, `VOLATILE_RANDOM` and `VOLATILE_TTL` (those that expire first) only drop keys with an expiry. " +
					"`NOEVICTION` drops nothing and refuses writes."},
			"persistent": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				MarkdownDescription: "Keep the data on a disk, over restarts. It leaves less of the memory for keys, and a crash can lose about the last second. " +
					"Default `false`. Changing it creates a new cache."},
			"disk_gb": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: fixed,
				MarkdownDescription: "Disk of a `persistent` cache in GB. Defaults to the smallest one for the memory; a larger one leaves room for more memory later. Another value creates a new cache."},
			"timeout":          timeoutAttribute(defaultCacheTimeout, "each create, update or destroy"),
			"version":          schema.StringAttribute{Computed: true, MarkdownDescription: "The release it runs, for example `9.1.5`. A restart brings the newest one of its major version."},
			"usable_memory_mb": schema.Int64Attribute{Computed: true, MarkdownDescription: "What keys and connections may use of the memory, in MiB."},
			"vcpu":             schema.Float64Attribute{Computed: true, MarkdownDescription: "vCPU, chosen by the platform from the memory."},
			"status": schema.StringAttribute{Computed: true,
				MarkdownDescription: "`STARTING`, `READY`, `FAILING`, `OUT_OF_MEMORY`, `UNSCHEDULABLE`, `OVER_BUDGET`, `INCOMPLETE` or `DELETING`, when it was last read."},
			"host": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Host name, reachable from the tenant's workloads in the region."},
			"port": schema.Int64Attribute{Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, MarkdownDescription: "Port."},
			"username": schema.StringAttribute{Computed: true, PlanModifiers: keep,
				MarkdownDescription: "User to sign in as."},
			"secret_name": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The tenant's secret that holds the password."},
			"url_key": schema.StringAttribute{Computed: true, PlanModifiers: keep,
				MarkdownDescription: "Key of the secret with the whole connection URL, password included."},
			"password_key": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Key of the secret with the password alone."},
		},
	}
}

func (r *cacheResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *cacheResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg cacheModel
	diags := &resp.Diagnostics
	diags.Append(req.Config.Get(ctx, &cfg)...)
	if diags.HasError() {
		return
	}
	checkWorkloadName(diags, cfg.Name)
	checkTimeout(diags, cfg.Timeout)
	checkOneOf(diags, path.Root("eviction_policy"), cfg.EvictionPolicy, cachePolicies...)
	if known(cfg.DiskGB) && !cfg.Persistent.IsUnknown() && !cfg.Persistent.ValueBool() {
		diags.AddAttributeError(path.Root("disk_gb"), "Disk without persistence", "Only a cache with persistent = true has a disk.")
	}
}

// ModifyPlan refuses what the platform would refuse at apply, and warns before
// a change that empties the cache.
func (r *cacheResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, state cacheModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		diags.Append(req.State.Get(ctx, &state)...)
	}
	if diags.HasError() {
		return
	}
	if plan.DiskGB.IsUnknown() && known(plan.Persistent) && !plan.Persistent.ValueBool() {
		diags.Append(resp.Plan.SetAttribute(ctx, path.Root("disk_gb"), types.Int64Null())...)
	}
	// On a replacement the plan is made again without the state.
	if len(resp.RequiresReplace) > 0 {
		return
	}
	isNew := req.State.Raw.IsNull()
	resized := !plan.MemoryMB.Equal(state.MemoryMB)
	if !isNew && (resized || !plan.EvictionPolicy.Equal(state.EvictionPolicy)) && !state.Persistent.ValueBool() {
		diags.AddWarning("The cache will be emptied", fmt.Sprintf("Changing the memory or the eviction policy restarts the cache %s, which keeps nothing on a disk.", state.Name.ValueString()))
	}
	if !isNew && known(plan.MemoryMB) && state.Persistent.ValueBool() && plan.MemoryMB.ValueInt64() < state.MemoryMB.ValueInt64() {
		diags.AddAttributeError(path.Root("memory_mb"), "Memory cannot shrink", fmt.Sprintf(
			"The cache has %d MB and is persistent: its data is loaded whole when it starts and may not fit in %d MB. Keep the size, or create a smaller cache under another name.",
			state.MemoryMB.ValueInt64(), plan.MemoryMB.ValueInt64()))
		return
	}
	if r.api == nil || (!isNew && !resized) {
		return
	}
	options, err := r.api.GetCacheOptions(ctx)
	if err != nil || !options.Available {
		return // the platform says so itself when the change is made
	}
	checkCacheOffer(diags, &plan, isNew, options)
}

// checkCacheOffer compares a new cache, or the new size of one, with what the
// region offers.
func checkCacheOffer(diags *diag.Diagnostics, plan *cacheModel, isNew bool, options *platform.CacheOptions) {
	if isNew && known(plan.MajorVersion) {
		offered := []string{}
		for _, v := range options.Versions {
			offered = append(offered, fmt.Sprint(v.MajorVersion))
		}
		if !slices.Contains(offered, fmt.Sprint(plan.MajorVersion.ValueInt64())) {
			diags.AddAttributeError(path.Root("major_version"), "Version not offered",
				fmt.Sprintf("The platform does not offer version %d. It offers %s.", plan.MajorVersion.ValueInt64(), strings.Join(offered, ", ")))
		}
	}
	if !known(plan.MemoryMB) {
		return
	}
	sizes := []string{}
	for _, size := range options.Sizes {
		if int64(size.MemoryMB) != plan.MemoryMB.ValueInt64() {
			sizes = append(sizes, fmt.Sprint(size.MemoryMB))
			continue
		}
		if !known(plan.DiskGB) {
			return
		}
		disk, at := plan.DiskGB.ValueInt64(), path.Root("disk_gb")
		switch {
		case disk < int64(size.MinDiskGB) && !isNew:
			diags.AddAttributeError(path.Root("memory_mb"), "Disk too small for the memory", fmt.Sprintf(
				"With %d MB of memory the disk has to be %d GB, and this cache has %d GB, which cannot change. Keep the size, or create a cache with a larger disk.",
				size.MemoryMB, size.MinDiskGB, disk))
		case disk < int64(size.MinDiskGB):
			diags.AddAttributeError(at, "Disk too small", fmt.Sprintf("With %d MB of memory the disk is at least %d GB, not %d.", size.MemoryMB, size.MinDiskGB, disk))
		case isNew && disk > int64(options.MaxDiskGB):
			diags.AddAttributeError(at, "Disk too large", fmt.Sprintf("The disk is at most %d GB, not %d.", options.MaxDiskGB, disk))
		}
		return
	}
	diags.AddAttributeError(path.Root("memory_mb"), "Size not offered", fmt.Sprintf("%d is not one of the sizes on offer: %s.", plan.MemoryMB.ValueInt64(), strings.Join(sizes, ", ")))
}

// set copies what the platform reports into the model.
func (m *cacheModel) set(c *platform.Cache) {
	m.ID, m.Name = types.StringValue(c.Name), types.StringValue(c.Name)
	m.MajorVersion, m.Version = types.Int64Value(int64(c.MajorVersion)), types.StringValue(c.Version)
	m.MemoryMB, m.UsableMemoryMB = types.Int64Value(int64(c.MemoryMB)), types.Int64Value(int64(c.UsableMemoryMB))
	m.VCPU, m.EvictionPolicy = types.Float64Value(c.VCPU), types.StringValue(c.EvictionPolicy)
	m.Persistent, m.DiskGB = types.BoolValue(c.Persistent), types.Int64Null()
	if c.DiskGB != nil {
		m.DiskGB = types.Int64Value(int64(*c.DiskGB))
	}
	m.Status, m.Host = types.StringValue(c.Status), types.StringValue(c.Host)
	m.Port, m.Username = types.Int64Value(int64(c.Port)), types.StringValue(c.Username)
	m.SecretName, m.URLKey, m.PasswordKey = types.StringValue(c.SecretName), types.StringValue(c.URLKey), types.StringValue(c.PasswordKey)
}

// waitReady waits until the cache can be used. It returns the cache as it was
// last seen, also with an error. A cache in trouble is waited for: it starts by
// itself when there is room.
func (r *cacheResource) waitReady(ctx context.Context, name string) (*platform.Cache, error) {
	var seen *platform.Cache
	err := waitUntil(ctx, cachePollInterval, func(ctx context.Context) (bool, error) {
		cache, err := r.api.GetCache(ctx, name)
		if err != nil {
			return false, err
		}
		seen = cache
		if cache.Status == platform.CacheIncomplete || cache.Status == platform.CacheDeleting {
			return false, stop("it is %s (%s)", cache.Status, cache.StatusMessage)
		}
		return cache.Status == platform.CacheReady, nil
	})
	if err != nil && ctx.Err() != nil && seen != nil {
		err = fmt.Errorf("%w; it is %s (%s)", err, seen.Status, seen.StatusMessage)
	}
	return seen, err
}

// create asks for the cache, and again while the platform still removes what
// belonged to an earlier one of the name. It answers CONFLICT to both that and
// a name that is taken; only with the second there is a cache.
func (r *cacheResource) create(ctx context.Context, in platform.CacheInput) (*platform.Cache, error) {
	until := time.Now().Add(cacheLeftoverTime)
	for {
		created, err := r.api.CreateCache(ctx, in)
		if !platform.HasCode(err, platform.CodeConflict) || time.Now().After(until) {
			return created, err
		}
		holder, holderErr := r.api.GetCache(ctx, in.Name)
		going := isGone(holderErr) || (holderErr == nil && holder.Status == platform.CacheDeleting)
		if !going || sleep(ctx, cachePollInterval) != nil {
			return nil, err
		}
	}
}

func (r *cacheResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan cacheModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	if diags.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeout, defaultCacheTimeout)
	defer cancel()
	// What is unknown here is 0, which leaves it to the platform.
	created, err := r.create(ctx, platform.CacheInput{
		Name: plan.Name.ValueString(), MajorVersion: int(plan.MajorVersion.ValueInt64()), MemoryMB: int(plan.MemoryMB.ValueInt64()),
		EvictionPolicy: plan.EvictionPolicy.ValueString(), Persistent: plan.Persistent.ValueBool(), DiskGB: int(plan.DiskGB.ValueInt64()),
	})
	if err != nil {
		apiError(diags, "create the cache", err)
		return
	}
	// The cache exists from here on: it is in the state before the wait, so
	// that one that takes too long is not lost.
	plan.set(created)
	diags.Append(resp.State.Set(ctx, &plan)...)
	cache, err := r.waitReady(ctx, created.Name)
	if cache != nil {
		plan.set(cache)
		diags.Append(resp.State.Set(ctx, &plan)...)
	}
	if err != nil {
		diags.AddError("Cache not ready", fmt.Sprintf(
			"The cache %s was created, but is not ready: %s.\n\nIt is in the state, marked as tainted: the next apply replaces it. "+
				"To keep it, run terraform untaint once it is ready. Raise timeout if it only takes longer.", created.Name, err))
	}
}

func (r *cacheResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state cacheModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cache, err := r.api.GetCache(ctx, state.Name.ValueString())
	if isGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the cache", err)
		return
	}
	if state.Timeout.IsNull() {
		state.Timeout = types.StringValue(defaultCacheTimeout) // after import
	}
	state.set(cache)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *cacheResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state cacheModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	diags.Append(req.State.Get(ctx, &state)...)
	if diags.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeout, defaultCacheTimeout)
	defer cancel()
	name := state.Name.ValueString()
	change := platform.CacheUpdate{Name: name}
	if !plan.MemoryMB.Equal(state.MemoryMB) {
		change.MemoryMB = int(plan.MemoryMB.ValueInt64())
	}
	if !plan.EvictionPolicy.Equal(state.EvictionPolicy) {
		change.EvictionPolicy = plan.EvictionPolicy.ValueString()
	}
	if change == (platform.CacheUpdate{Name: name}) {
		// Only the timeout: nothing for the platform, and nothing to wait for.
		state.Timeout = plan.Timeout
		diags.Append(resp.State.Set(ctx, &state)...)
		return
	}
	updated, err := r.api.UpdateCache(ctx, change)
	if err != nil {
		apiError(diags, "update the cache", err)
		return
	}
	plan.set(updated)
	diags.Append(resp.State.Set(ctx, &plan)...)
	cache, err := r.waitReady(ctx, name)
	if cache != nil {
		plan.set(cache)
		diags.Append(resp.State.Set(ctx, &plan)...)
	}
	if err != nil {
		diags.AddError("Cache not ready", fmt.Sprintf("The cache %s was changed, but is not ready: %s.", name, err))
	}
}

func (r *cacheResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state cacheModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeout, defaultCacheTimeout)
	defer cancel()
	name := state.Name.ValueString()
	err := r.api.DeleteCache(ctx, name)
	if err == nil {
		// Its name and quota are free only once it is gone.
		err = waitUntil(ctx, cachePollInterval, func(ctx context.Context) (bool, error) {
			_, err := r.api.GetCache(ctx, name)
			if isGone(err) {
				return true, nil
			}
			return false, err
		})
	}
	if err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "delete the cache", err)
	}
}

func (r *cacheResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

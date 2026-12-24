// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// The platform's limits for a cluster.
const (
	defaultClusterTimeout = "30m"
	clusterMostPools      = 4
	clusterMostWorkers    = 20
)

// clusterPollInterval is how often a changing cluster is looked at.
var clusterPollInterval = 10 * time.Second

var (
	clusterName    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,18}[a-z0-9]$`)
	poolName       = regexp.MustCompile(`^[a-z][a-z0-9]{0,9}$`)
	clusterVersion = regexp.MustCompile(`^1\.(\d{1,3})\.(\d{1,3})$`)
)

type kubernetesClusterResource struct{ api *platform.Client }

type kubernetesClusterModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Version      types.String `tfsdk:"version"`
	ControlPlane types.Object `tfsdk:"control_plane"`
	Pools        types.Map    `tfsdk:"pools"`
	Timeout      types.String `tfsdk:"timeout"`
	Endpoint     types.String `tfsdk:"endpoint"`
	Status       types.String `tfsdk:"status"`
	CreatedAt    types.String `tfsdk:"created_at"`
}

type controlPlaneModel struct {
	Replicas types.Int64 `tfsdk:"replicas"`
	VCPU     types.Int64 `tfsdk:"vcpu"`
	RAMGB    types.Int64 `tfsdk:"ram_gb"`
	DiskGB   types.Int64 `tfsdk:"disk_gb"`
}

type nodePoolModel struct {
	Replicas    types.Int64       `tfsdk:"replicas"`
	VCPU        types.Int64       `tfsdk:"vcpu"`
	RAMGB       types.Int64       `tfsdk:"ram_gb"`
	DiskGB      types.Int64       `tfsdk:"disk_gb"`
	Autoscaling *autoscalingModel `tfsdk:"autoscaling"`
}

type autoscalingModel struct {
	MinReplicas types.Int64 `tfsdk:"min_replicas"`
	MaxReplicas types.Int64 `tfsdk:"max_replicas"`
}

func (a *autoscalingModel) bounds() *platform.PoolAutoscaling {
	if a == nil {
		return nil
	}
	return &platform.PoolAutoscaling{MinReplicas: int(a.MinReplicas.ValueInt64()), MaxReplicas: int(a.MaxReplicas.ValueInt64())}
}

// start is how many nodes a new pool starts with.
func (p nodePoolModel) start() int {
	if p.Autoscaling != nil {
		return max(int(p.Autoscaling.MinReplicas.ValueInt64()), 1)
	}
	return int(p.Replicas.ValueInt64())
}

// most is how many nodes the pool may come to.
func (p nodePoolModel) most() int {
	if p.Autoscaling != nil {
		return int(p.Autoscaling.MaxReplicas.ValueInt64())
	}
	return int(p.Replicas.ValueInt64())
}

func (p nodePoolModel) input(name string) platform.NodePool {
	return platform.NodePool{Name: name, Replicas: p.start(), VCPU: int(p.VCPU.ValueInt64()), RAMGB: int(p.RAMGB.ValueInt64()),
		DiskGB: int(p.DiskGB.ValueInt64()), Autoscaling: p.Autoscaling.bounds()}
}

func NewKubernetesClusterResource() resource.Resource { return &kubernetesClusterResource{} }

func (r *kubernetesClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_cluster"
}

func (r *kubernetesClusterResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	size := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional: true, Computed: true, MarkdownDescription: description + " Defaults to the platform's. Changing it creates a new cluster.",
			PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplaceIfConfigured()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A managed Kubernetes cluster: a control plane and up to four pools of worker nodes on the tenant's private network.\n\n" +
			"**Destroy deletes the cluster, its nodes and everything on them**, volumes inside the cluster included. There is no way back. " +
			"The same happens when a change forces a new cluster: another `name` or another `control_plane`. " +
			"`lifecycle { prevent_destroy = true }` makes Terraform refuse both.\n\n" +
			"**What changes in place:**\n\n" +
			"- `version`, one minor version at a time and never back. The control plane goes first, then every node is replaced.\n" +
			"- The number of nodes of a pool and its `autoscaling`.\n" +
			"- Pools are added and removed by their key. A removed pool's nodes are deleted with what runs on them; new pools are ready before old ones go, " +
			"unless that would exceed the platform's limits (4 pools, 20 nodes).\n" +
			"- The size of a pool's nodes cannot change. Add a pool with another key and remove this one, in one apply or in two.\n\n" +
			"**Access:** the API in `endpoint` is reachable only from the tenant's private network. Get a kubeconfig from the data source `rso_kubernetes_kubeconfig`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Same as `name`."},
			"name": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Name: 3 to 20 lower-case letters, digits and dashes, starting with a letter. Changing it creates a new cluster.",
			},
			"version": schema.StringAttribute{
				Optional: true, Computed: true, PlanModifiers: keep,
				MarkdownDescription: "Kubernetes version such as `1.33.4`, without a `v`. Defaults to the platform's default version when the cluster is created, and then stays what it is. " +
					"A higher one upgrades the cluster in place, at most to the next minor version.",
			},
			"control_plane": schema.SingleNestedAttribute{
				Optional: true, Computed: true, PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Size of the control plane. It cannot change in place: another value creates a new cluster.",
				Attributes: map[string]schema.Attribute{
					"replicas": size("Number of nodes: 1, or 3 for high availability."),
					"vcpu":     size("vCPUs of a node, 2 to 16."),
					"ram_gb":   size("Memory of a node in GB, 4 to 64."),
					"disk_gb":  size("Disk of a node in GB, 20 to 500."),
				},
			},
			"pools": schema.MapNestedAttribute{
				Required: true,
				MarkdownDescription: "The pools of worker nodes, by name: 1 to 10 lower-case letters and digits, starting with a letter. " +
					"1 to 4 pools with at most 20 nodes together, an autoscaled pool counting with its `max_replicas`.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"replicas": schema.Int64Attribute{Optional: true,
						MarkdownDescription: "Number of nodes, 0 to 20. Required, unless the pool has `autoscaling`, which decides it then."},
					"vcpu":    schema.Int64Attribute{Required: true, MarkdownDescription: "vCPUs of a node, 2 to 16."},
					"ram_gb":  schema.Int64Attribute{Required: true, MarkdownDescription: "Memory of a node in GB, 2 to 64."},
					"disk_gb": schema.Int64Attribute{Required: true, MarkdownDescription: "Disk of a node in GB, 20 to 500."},
					"autoscaling": schema.SingleNestedAttribute{
						Optional: true,
						MarkdownDescription: "Lets the platform's autoscaler add and remove nodes as the workloads need them. Quota is held for `max_replicas` nodes. " +
							"Changes it makes do not show up in the plan.",
						Attributes: map[string]schema.Attribute{
							"min_replicas": schema.Int64Attribute{Required: true, MarkdownDescription: "Fewest nodes, 0 to 20. A new pool starts with this many, but at least one."},
							"max_replicas": schema.Int64Attribute{Required: true, MarkdownDescription: "Most nodes, 1 to 20."},
						},
					},
				}},
			},
			"timeout":    timeoutAttribute(defaultClusterTimeout, "each create, update or destroy"),
			"endpoint":   schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The Kubernetes API, on the tenant's private network."},
			"status":     schema.StringAttribute{Computed: true, MarkdownDescription: "`PROVISIONING`, `READY`, `SCALING`, `UPGRADING`, `DELETING` or `FAILED`, when it was last read."},
			"created_at": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "When the cluster was created."},
		},
	}
}

func (r *kubernetesClusterResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *kubernetesClusterResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg kubernetesClusterModel
	diags := &resp.Diagnostics
	diags.Append(req.Config.Get(ctx, &cfg)...)
	if diags.HasError() {
		return
	}
	checkTimeout(diags, cfg.Timeout)
	if known(cfg.Name) && !clusterName.MatchString(cfg.Name.ValueString()) {
		diags.AddAttributeError(path.Root("name"), "Invalid name",
			"name must be 3 to 20 lower-case letters, digits and dashes, starting with a letter and not ending with a dash.")
	}
	if known(cfg.Version) && !clusterVersion.MatchString(cfg.Version.ValueString()) {
		diags.AddAttributeError(path.Root("version"), "Invalid version", fmt.Sprintf("%q is not a full Kubernetes version such as 1.33.4, without a v.", cfg.Version.ValueString()))
	}
	if known(cfg.ControlPlane) {
		var cp controlPlaneModel
		diags.Append(cfg.ControlPlane.As(ctx, &cp, basetypes.ObjectAsOptions{})...)
		at := path.Root("control_plane")
		if known(cp.Replicas) && cp.Replicas.ValueInt64() != 1 && cp.Replicas.ValueInt64() != 3 {
			diags.AddAttributeError(at.AtName("replicas"), "Value out of range", "A control plane has 1 node, or 3 for high availability.")
		}
		checkNodeSize(diags, at, cp.VCPU, cp.RAMGB, cp.DiskGB, 4)
	}
	if known(cfg.Pools) {
		checkPools(ctx, cfg.Pools, diags)
	}
}

func checkNodeSize(diags *diag.Diagnostics, at path.Path, vcpu, ram, disk types.Int64, leastRAM int64) {
	checkRange(diags, at.AtName("vcpu"), vcpu, 2, 16, "vcpu")
	checkRange(diags, at.AtName("ram_gb"), ram, leastRAM, 64, "ram_gb")
	checkRange(diags, at.AtName("disk_gb"), disk, 20, 500, "disk_gb")
}

func checkPools(ctx context.Context, pools types.Map, diags *diag.Diagnostics) {
	elements := pools.Elements()
	if len(elements) < 1 || len(elements) > clusterMostPools {
		diags.AddAttributeError(path.Root("pools"), "Number of pools out of range", fmt.Sprintf("A cluster has 1 to %d pools, not %d.", clusterMostPools, len(elements)))
	}
	workers := int64(0)
	for name, element := range elements {
		at := path.Root("pools").AtMapKey(name)
		if !poolName.MatchString(name) {
			diags.AddAttributeError(at, "Invalid pool name", fmt.Sprintf("%q must be 1 to 10 lower-case letters and digits, starting with a letter.", name))
		}
		object, ok := element.(types.Object)
		if !ok || !known(object) {
			continue
		}
		// The bounds may be unknown as a whole, which the model cannot hold.
		bounds, _ := object.Attributes()["autoscaling"].(types.Object)
		if bounds.IsUnknown() {
			continue
		}
		var pool nodePoolModel
		diags.Append(object.As(ctx, &pool, basetypes.ObjectAsOptions{})...)
		checkNodeSize(diags, at, pool.VCPU, pool.RAMGB, pool.DiskGB, 2)
		checkRange(diags, at.AtName("replicas"), pool.Replicas, 0, clusterMostWorkers, "replicas")
		if pool.Autoscaling == nil {
			if pool.Replicas.IsNull() {
				diags.AddAttributeError(at, "Number of nodes missing", "A pool needs replicas, or autoscaling to decide the number of nodes.")
			}
			workers += pool.Replicas.ValueInt64()
			continue
		}
		if !pool.Replicas.IsNull() {
			diags.AddAttributeError(at.AtName("replicas"), "replicas and autoscaling", "The autoscaler decides the number of nodes of this pool: remove replicas, or autoscaling.")
		}
		lowest, highest := pool.Autoscaling.MinReplicas, pool.Autoscaling.MaxReplicas
		at = at.AtName("autoscaling")
		checkRange(diags, at.AtName("min_replicas"), lowest, 0, clusterMostWorkers, "min_replicas")
		checkRange(diags, at.AtName("max_replicas"), highest, 1, clusterMostWorkers, "max_replicas")
		if known(lowest) && known(highest) && lowest.ValueInt64() > highest.ValueInt64() {
			diags.AddAttributeError(at.AtName("min_replicas"), "Value out of range", "min_replicas cannot be larger than max_replicas.")
		}
		workers += highest.ValueInt64()
	}
	if workers > clusterMostWorkers {
		diags.AddAttributeError(path.Root("pools"), "Too many nodes", fmt.Sprintf(
			"A cluster has at most %d worker nodes, an autoscaled pool counting with its max_replicas; these pools come to %d.", clusterMostWorkers, workers))
	}
}

// upgradeProblem says why a cluster cannot go from one version to another.
func upgradeProblem(from, to string) string {
	a, b := clusterVersion.FindStringSubmatch(from), clusterVersion.FindStringSubmatch(to)
	if a == nil || b == nil || from == to {
		return ""
	}
	number := func(s string) int { n, _ := strconv.Atoi(s); return n }
	minor, patch := number(b[1])-number(a[1]), number(b[2])-number(a[2])
	switch {
	case minor < 0 || (minor == 0 && patch < 0):
		return fmt.Sprintf("The cluster runs %s, and Kubernetes cannot go back to %s.", from, to)
	case minor > 1:
		return fmt.Sprintf("The cluster runs %s and can be upgraded one minor version at a time: go to 1.%d first, not to %s.", from, number(a[1])+1, to)
	}
	return ""
}

func (r *kubernetesClusterResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, state kubernetesClusterModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		diags.Append(req.State.Get(ctx, &state)...)
	}
	if diags.HasError() || plan.Pools.IsUnknown() {
		return
	}
	// On a replacement the plan is made again without the state.
	replaced := len(resp.RequiresReplace) > 0
	if !replaced && known(plan.Version) && known(state.Version) {
		if problem := upgradeProblem(state.Version.ValueString(), plan.Version.ValueString()); problem != "" {
			diags.AddAttributeError(path.Root("version"), "Version cannot be reached", problem)
		}
	}
	if !replaced && !state.Pools.IsNull() {
		before, after := state.Pools.Elements(), plan.Pools.Elements()
		for name, element := range after {
			old, there := before[name].(types.Object)
			now, ok := element.(types.Object)
			if !there || !ok || !known(now) {
				continue
			}
			for _, attribute := range []string{"vcpu", "ram_gb", "disk_gb"} {
				a, b := old.Attributes()[attribute], now.Attributes()[attribute]
				if !b.IsUnknown() && !a.Equal(b) {
					diags.AddAttributeError(path.Root("pools").AtMapKey(name).AtName(attribute), "Node size cannot change", fmt.Sprintf(
						"The nodes of the pool %q have %s = %s, which cannot change. Give the pool another key: that adds a pool with the new size and removes this one.", name, attribute, a))
				}
			}
		}
	}
	if diags.HasError() || r.api == nil {
		return
	}
	newVersion := known(plan.Version) && !plan.Version.Equal(state.Version)
	autoscaled := addsAutoscaling(state.Pools, plan.Pools)
	if !newVersion && !autoscaled {
		return
	}
	options, err := r.api.GetKubernetesOptions(ctx)
	if err != nil {
		return // the platform checks again when the change is made
	}
	if newVersion && len(options.Versions) > 0 && !slices.Contains(options.Versions, plan.Version.ValueString()) {
		diags.AddAttributeError(path.Root("version"), "Version not offered",
			fmt.Sprintf("The platform does not offer Kubernetes %s. It offers %s.", plan.Version.ValueString(), strings.Join(options.Versions, ", ")))
	}
	if autoscaled && !options.AutoscalerAvailable {
		diags.AddAttributeWarning(path.Root("pools"), "No autoscaler on this platform",
			"The platform this provider is configured for keeps the bounds of an autoscaled pool, but runs no autoscaler: the number of nodes stays what it is until it does.")
	}
}

// addsAutoscaling says whether a plan has a pool with autoscaling that had none.
func addsAutoscaling(before, after types.Map) bool {
	autoscaled := func(pools types.Map, name string) bool {
		pool, ok := pools.Elements()[name].(types.Object)
		return ok && pool.Attributes()["autoscaling"] != nil && !pool.Attributes()["autoscaling"].IsNull()
	}
	for name := range after.Elements() {
		if autoscaled(after, name) && !autoscaled(before, name) {
			return true
		}
	}
	return false
}

// orKept is a number the platform read, or the one that was there when it
// could not read it and said 0.
func orKept(read int, kept types.Int64) types.Int64 {
	if read == 0 && known(kept) {
		return kept
	}
	return types.Int64Value(int64(read))
}

// goingTo is the version a cluster runs or is being upgraded to.
func goingTo(c *platform.KubernetesCluster) string {
	if c.TargetVersion != nil && *c.TargetVersion != "" {
		return *c.TargetVersion
	}
	return c.Version
}

func (m *kubernetesClusterModel) set(ctx context.Context, c *platform.KubernetesCluster, diags *diag.Diagnostics) {
	m.ID, m.Name, m.Status = types.StringValue(c.Name), types.StringValue(c.Name), types.StringValue(c.Status)
	if version := goingTo(c); version != "" || !known(m.Version) {
		m.Version = types.StringValue(version)
	}
	m.Endpoint, m.CreatedAt = types.StringPointerValue(c.Endpoint), types.StringPointerValue(c.CreatedAt)

	var cp controlPlaneModel
	if known(m.ControlPlane) {
		diags.Append(m.ControlPlane.As(ctx, &cp, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true, UnhandledUnknownAsEmpty: true})...)
	}
	cp = controlPlaneModel{Replicas: orKept(c.ControlPlane.Replicas, cp.Replicas), VCPU: orKept(c.ControlPlane.VCPU, cp.VCPU),
		RAMGB: orKept(c.ControlPlane.RAMGB, cp.RAMGB), DiskGB: orKept(c.ControlPlane.DiskGB, cp.DiskGB)}
	object, d := types.ObjectValueFrom(ctx, m.ControlPlane.AttributeTypes(ctx), cp)
	diags.Append(d...)
	m.ControlPlane = object

	held := m.pools(ctx, diags)
	pools := map[string]nodePoolModel{}
	for _, p := range c.Pools {
		old := held[p.Name]
		pool := nodePoolModel{VCPU: orKept(p.VCPU, old.VCPU), RAMGB: orKept(p.RAMGB, old.RAMGB), DiskGB: orKept(p.DiskGB, old.DiskGB)}
		if p.Autoscaling != nil {
			pool.Autoscaling = &autoscalingModel{MinReplicas: types.Int64Value(int64(p.Autoscaling.MinReplicas)), MaxReplicas: types.Int64Value(int64(p.Autoscaling.MaxReplicas))}
		} else {
			pool.Replicas = types.Int64Value(int64(p.Replicas))
		}
		pools[p.Name] = pool
	}
	list, d := types.MapValueFrom(ctx, m.Pools.ElementType(ctx), pools)
	diags.Append(d...)
	m.Pools = list
}

func (m *kubernetesClusterModel) pools(ctx context.Context, diags *diag.Diagnostics) map[string]nodePoolModel {
	pools := map[string]nodePoolModel{}
	if known(m.Pools) {
		diags.Append(m.Pools.ElementsAs(ctx, &pools, false)...)
	}
	return pools
}

// waitReady waits until the cluster is READY and as the caller wants it. It
// returns the cluster as it was last seen, also with an error.
func (r *kubernetesClusterResource) waitReady(ctx context.Context, name string, wanted func(*platform.KubernetesCluster) bool) (*platform.KubernetesCluster, error) {
	var seen *platform.KubernetesCluster
	err := waitUntil(ctx, clusterPollInterval, func(ctx context.Context) (bool, error) {
		cluster, err := r.api.GetKubernetesCluster(ctx, name)
		if err != nil {
			return false, err
		}
		seen = cluster
		if cluster.Status == "FAILED" || cluster.Status == "DELETING" {
			return false, stop("the cluster is %s%s", cluster.Status, statusReason(cluster))
		}
		return cluster.Status == "READY" && wanted(cluster), nil
	})
	if err != nil && ctx.Err() != nil && seen != nil {
		err = fmt.Errorf("%w; the cluster is %s%s", err, seen.Status, statusReason(seen))
	}
	return seen, err
}

func statusReason(c *platform.KubernetesCluster) string {
	if c.StatusReason == nil || *c.StatusReason == "" {
		return ""
	}
	return " (" + *c.StatusReason + ")"
}

func anyCluster(*platform.KubernetesCluster) bool { return true }

func (r *kubernetesClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan kubernetesClusterModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	pools := plan.pools(ctx, diags)
	var cp controlPlaneModel
	if known(plan.ControlPlane) {
		diags.Append(plan.ControlPlane.As(ctx, &cp, basetypes.ObjectAsOptions{})...)
	}
	if diags.HasError() {
		return
	}
	in := platform.KubernetesClusterInput{Name: plan.Name.ValueString(), Version: plan.Version.ValueString()}
	// What is unknown here is 0, which leaves it to the platform.
	if size := (platform.ControlPlane{Replicas: int(cp.Replicas.ValueInt64()), VCPU: int(cp.VCPU.ValueInt64()),
		RAMGB: int(cp.RAMGB.ValueInt64()), DiskGB: int(cp.DiskGB.ValueInt64())}); size != (platform.ControlPlane{}) {
		in.ControlPlane = &size
	}
	for _, name := range sortedNames(pools) {
		in.Pools = append(in.Pools, pools[name].input(name))
	}
	ctx, cancel := withTimeout(ctx, plan.Timeout, defaultClusterTimeout)
	defer cancel()
	created, err := r.api.CreateKubernetesCluster(ctx, in)
	if err != nil {
		apiError(diags, "create the Kubernetes cluster", err)
		return
	}
	// The cluster exists from here on: it is in the state before the wait,
	// so that one that fails or takes too long is not lost.
	plan.set(ctx, created, diags)
	diags.Append(resp.State.Set(ctx, &plan)...)
	if diags.HasError() {
		return
	}
	cluster, err := r.waitReady(ctx, created.Name, anyCluster)
	if cluster != nil {
		plan.set(ctx, cluster, diags)
		diags.Append(resp.State.Set(ctx, &plan)...)
	}
	if err != nil {
		diags.AddError("Kubernetes cluster not ready", fmt.Sprintf(
			"The cluster %s was created, but is not ready: %s.\n\nIt is in the state, marked as tainted: the next apply replaces it, which deletes this one. "+
				"To keep it, run terraform untaint once it is ready. Raise timeout if it only takes longer.", created.Name, err))
	}
}

func sortedNames[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (r *kubernetesClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state kubernetesClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cluster, err := r.api.GetKubernetesCluster(ctx, state.Name.ValueString())
	if isGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the Kubernetes cluster", err)
		return
	}
	if state.Timeout.IsNull() {
		state.Timeout = types.StringValue(defaultClusterTimeout) // after import
	}
	state.set(ctx, cluster, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *kubernetesClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state kubernetesClusterModel
	diags := &resp.Diagnostics
	diags.Append(req.Plan.Get(ctx, &plan)...)
	diags.Append(req.State.Get(ctx, &state)...)
	pools := plan.pools(ctx, diags)
	if diags.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeout, defaultClusterTimeout)
	defer cancel()
	name := state.Name.ValueString()
	err := r.change(ctx, name, pools, plan.Version.ValueString())
	if err != nil {
		apiError(diags, "update the Kubernetes cluster", err)
	}
	// What was changed before a failure is changed: the state says what is there.
	readCtx, cancelRead := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancelRead()
	cluster, readErr := r.api.GetKubernetesCluster(readCtx, name)
	if readErr != nil {
		if err == nil {
			apiError(diags, "read the Kubernetes cluster", readErr)
		}
		return
	}
	state.Timeout = plan.Timeout
	state.set(ctx, cluster, diags)
	diags.Append(resp.State.Set(ctx, &state)...)
}

// change makes the pools and the version what is wanted.
func (r *kubernetesClusterResource) change(ctx context.Context, name string, wanted map[string]nodePoolModel, version string) error {
	now, err := r.api.GetKubernetesCluster(ctx, name)
	if err != nil {
		return err
	}
	held := map[string]platform.NodeGroup{}
	for _, pool := range now.Pools {
		held[pool.Name] = pool
	}
	mostNow := func(pool platform.NodeGroup) int {
		if pool.Autoscaling != nil {
			return pool.Autoscaling.MaxReplicas
		}
		return pool.Replicas
	}
	var resized, added, removed []string
	workers := 0 // with every new pool there and no old one gone yet
	for _, pool := range sortedNames(wanted) {
		workers += wanted[pool].most()
		if _, there := held[pool]; there {
			resized = append(resized, pool)
		} else {
			added = append(added, pool)
		}
	}
	for _, pool := range sortedNames(held) {
		if _, stays := wanted[pool]; !stays {
			workers += mostNow(held[pool])
			removed = append(removed, pool)
		}
	}
	// Pools that get smaller go first, so that the limits and the quota have
	// room for those that grow.
	growth := func(pool string) int { return wanted[pool].most() - mostNow(held[pool]) }
	slices.SortStableFunc(resized, func(a, b string) int { return cmp.Compare(growth(a), growth(b)) })

	remove := func() error {
		for _, pool := range removed {
			if _, err := r.api.RemoveNodePool(ctx, name, pool); err != nil && !isGone(err) {
				return fmt.Errorf("remove the pool %s: %w", pool, err)
			}
		}
		return nil
	}
	removeFirst := len(held)+len(added) > clusterMostPools || workers > clusterMostWorkers
	if removeFirst {
		if err := remove(); err != nil {
			return err
		}
	}
	for _, pool := range resized {
		if err := r.resizePool(ctx, name, held[pool], wanted[pool]); err != nil {
			return fmt.Errorf("change the pool %s: %w", pool, err)
		}
	}
	for _, pool := range added {
		if _, err := r.api.AddNodePool(ctx, name, wanted[pool].input(pool)); err != nil {
			return fmt.Errorf("add the pool %s: %w", pool, err)
		}
	}
	if !removeFirst && len(removed) > 0 {
		if len(added) > 0 { // what runs on the old nodes needs somewhere to go
			if _, err := r.waitReady(ctx, name, func(c *platform.KubernetesCluster) bool { return hasPools(c, wanted) }); err != nil {
				return err
			}
		}
		if err := remove(); err != nil {
			return err
		}
	}
	now, err = r.waitReady(ctx, name, func(c *platform.KubernetesCluster) bool { return hasPools(c, wanted) && len(c.Pools) == len(wanted) })
	if err != nil {
		return err
	}
	if version == "" || goingTo(now) == version {
		return nil
	}
	if _, err := r.api.UpgradeKubernetesCluster(ctx, name, version); err != nil {
		return fmt.Errorf("upgrade to %s: %w", version, err)
	}
	_, err = r.waitReady(ctx, name, func(c *platform.KubernetesCluster) bool { return c.Version == version && goingTo(c) == version })
	return err
}

// hasPools says whether the cluster has every wanted pool, with the number of
// nodes or the bounds it should have.
func hasPools(c *platform.KubernetesCluster, wanted map[string]nodePoolModel) bool {
	found := 0
	for _, pool := range c.Pools {
		want, ok := wanted[pool.Name]
		if !ok {
			continue
		}
		bounds := want.Autoscaling.bounds()
		switch {
		case bounds != nil:
			if pool.Autoscaling == nil || *pool.Autoscaling != *bounds {
				return false
			}
		case pool.Autoscaling != nil || pool.Replicas != want.start():
			return false
		}
		found++
	}
	return found == len(wanted)
}

func (r *kubernetesClusterResource) resizePool(ctx context.Context, cluster string, now platform.NodeGroup, want nodePoolModel) error {
	bounds := want.Autoscaling.bounds()
	if bounds != nil {
		if now.Autoscaling != nil && *now.Autoscaling == *bounds {
			return nil
		}
		_, err := r.api.SetNodePoolAutoscaling(ctx, cluster, now.Name, bounds)
		return err
	}
	replicas := now.Replicas
	if now.Autoscaling != nil {
		// The pool keeps the number of nodes it has at that moment.
		changed, err := r.api.SetNodePoolAutoscaling(ctx, cluster, now.Name, nil)
		if err != nil {
			return err
		}
		for _, pool := range changed.Pools {
			if pool.Name == now.Name {
				replicas = pool.Replicas
			}
		}
	}
	if replicas == want.start() {
		return nil
	}
	_, err := r.api.ScaleNodePool(ctx, cluster, now.Name, want.start())
	return err
}

func (r *kubernetesClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state kubernetesClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeout, defaultClusterTimeout)
	defer cancel()
	name := state.Name.ValueString()
	cluster, err := r.api.GetKubernetesCluster(ctx, name)
	if err == nil && cluster.Status != "DELETING" {
		err = r.api.DeleteKubernetesCluster(ctx, name)
	}
	if err == nil {
		// Its name, addresses and quota are free only once it is gone.
		err = waitUntil(ctx, clusterPollInterval, func(ctx context.Context) (bool, error) {
			_, err := r.api.GetKubernetesCluster(ctx, name)
			if isGone(err) {
				return true, nil
			}
			return false, err
		})
	}
	if err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "delete the Kubernetes cluster", err)
	}
}

func (r *kubernetesClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

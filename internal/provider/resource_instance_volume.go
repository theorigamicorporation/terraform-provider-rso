// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

const (
	defaultInstanceVolumeTimeout = "10m"
	instanceVolumeLargestGiB     = 2048
)

// diskPollInterval is how often a queued change of a disk is looked at.
var diskPollInterval = 3 * time.Second

// errDiskGone is what a disk that is not listed any more is reported with.
var errDiskGone = errors.New("the disk does not exist any more")

type instanceVolumeResource struct{ api *platform.Client }

type instanceVolumeModel struct {
	ID            types.String `tfsdk:"id"`
	VMID          types.Int64  `tfsdk:"vmid"`
	SizeGB        types.Int64  `tfsdk:"size_gb"`
	Attached      types.Bool   `tfsdk:"attached"`
	KeepOnDestroy types.Bool   `tfsdk:"keep_on_destroy"`
	Device        types.String `tfsdk:"device"`
	Timeout       types.String `tfsdk:"timeout"`
}

func NewInstanceVolumeResource() resource.Resource { return &instanceVolumeResource{} }

func (r *instanceVolumeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance_volume"
}

func (r *instanceVolumeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An additional disk of an instance. The disk is added empty; partitioning, formatting and mounting it is up to the operating system.\n\n" +
			"**Destroy deletes the disk and everything on it.** It is detached first, which fails while the instance runs and cannot give a disk up: stop the instance then and destroy again. " +
			"With `keep_on_destroy = true` the disk is only detached: it keeps its data, stays in the list of the instance's disks and is billed until you delete it.\n\n" +
			"**What to know before using it:**\n\n" +
			"- **A disk can only grow.** A smaller `size_gb` is refused at plan time.\n" +
			"- **A disk lives and dies with its instance.** Deleting the instance deletes its disks, detached ones included, `keep_on_destroy` or not. " +
			"When the instance is replaced, so is the disk, and its data is gone.\n" +
			"- **Another `vmid` moves the disk with its data**, if that instance exists already and runs on the same host as the first one. " +
			"Where it does not, the move is refused and the disk is attached to the first instance again. " +
			"An instance that is created in the same apply has no `vmid` yet: the plan then replaces the disk, which deletes its data. Create the instance first.\n" +
			"- **Unmount it first.** Detaching, moving and destroying pull the disk out of a running system.\n" +
			"- **For the disks of a new instance** that never change, a user-data script and a larger `root_disk_gb` of `rso_instance` may be all you need.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Name the platform gave the disk. It changes when the disk moves to another instance."},
			"vmid": schema.Int64Attribute{Required: true,
				MarkdownDescription: "The instance the disk belongs to, `rso_instance.<name>.vmid`. Changing it moves the disk (see above)."},
			"size_gb": schema.Int64Attribute{Required: true,
				MarkdownDescription: "Size in GiB, 1 to 2048. Can only grow; the file system on it does not grow by itself."},
			"attached": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Set to `false` to detach the disk and keep it, with its data, on the instance's list. It is still billed, and cannot grow. Default `true`."},
			"keep_on_destroy": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Set to `true` to have destroy detach the disk and not delete it. Default `false`: destroy deletes the data."},
			"device": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The slot the disk is in, such as `scsi1`; `unused0` and so on while it is detached. " +
					"What the operating system calls the disk is decided there: find it by its size or by-path link."},
			"timeout": timeoutAttribute(defaultInstanceVolumeTimeout, "each create, update or destroy"),
		},
	}
}

func (r *instanceVolumeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *instanceVolumeResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg instanceVolumeModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	checkRange(&resp.Diagnostics, path.Root("size_gb"), cfg.SizeGB, 1, instanceVolumeLargestGiB, "size_gb")
	checkTimeout(&resp.Diagnostics, cfg.Timeout)
}

// ModifyPlan says what a change does to the disk: which ones are refused,
// and which computed values it changes.
func (r *instanceVolumeResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state instanceVolumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.VMID.IsUnknown() {
		// The instance is being replaced, and its disks go with it.
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("vmid"))
		if !state.KeepOnDestroy.ValueBool() {
			resp.Diagnostics.AddAttributeWarning(path.Root("vmid"), "The data on the disk will be deleted", fmt.Sprintf(
				"The instance the disk is to belong to does not exist yet, so the plan deletes the disk %s and adds an empty one. "+
					"To move the disk with its data, create the instance in an apply of its own first.", state.ID.ValueString()))
		}
		return
	}
	if known(plan.SizeGB) && plan.SizeGB.ValueInt64() < state.SizeGB.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("size_gb"), "Disks cannot shrink", fmt.Sprintf(
			"The disk has %d GiB and cannot be made smaller. For a smaller one, add another rso_instance_volume, copy the data and remove this one.", state.SizeGB.ValueInt64()))
	}
	if plan.SizeGB.ValueInt64() > state.SizeGB.ValueInt64() && plan.Attached.Equal(types.BoolValue(false)) {
		resp.Diagnostics.AddAttributeError(path.Root("size_gb"), "A detached disk cannot grow",
			"Attach the disk (attached = true) to make it larger, and detach it in a later apply.")
	}
	moved := !plan.VMID.Equal(state.VMID)
	if moved {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("id"), types.StringUnknown())...)
	}
	if moved || !plan.Attached.Equal(state.Attached) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("device"), types.StringUnknown())...)
	}
}

func (m *instanceVolumeModel) set(disk *platform.InstanceDisk) {
	m.ID, m.VMID, m.Device = types.StringValue(disk.Name), types.Int64Value(int64(disk.InstanceID)), types.StringValue(disk.Device)
	m.Attached = types.BoolValue(disk.Attached)
	if disk.SizeKnown {
		m.SizeGB = types.Int64Value(int64(disk.SizeGiB()))
	}
}

// diskLocks holds a lock per instance: Terraform works on several disks of an
// instance at once, and a new disk can only be told from the others by what
// was there before.
var diskLocks sync.Map

func lockDisks(vmids ...int) func() {
	slices.Sort(vmids) // always in one order
	var locks []*sync.Mutex
	for _, vmid := range slices.Compact(vmids) {
		held, _ := diskLocks.LoadOrStore(vmid, &sync.Mutex{})
		lock, _ := held.(*sync.Mutex)
		lock.Lock()
		locks = append(locks, lock)
	}
	return func() {
		for _, lock := range locks {
			lock.Unlock()
		}
	}
}

func findDisk(disks []platform.InstanceDisk, vmid int, name string) *platform.InstanceDisk {
	for i := range disks {
		if disks[i].InstanceID == vmid && disks[i].Name == name {
			return &disks[i]
		}
	}
	return nil
}

// disk looks a disk up; errDiskGone when it is not there.
func (r *instanceVolumeResource) disk(ctx context.Context, vmid int, name string) (*platform.InstanceDisk, error) {
	disks, err := r.api.ListInstanceDisks(ctx)
	if err != nil {
		return nil, err
	}
	if disk := findDisk(disks, vmid, name); disk != nil {
		return disk, nil
	}
	return nil, errDiskGone
}

// diskTask says whether a task changes a disk of the instance.
func diskTask(task platform.TaskProgress, vmid int) bool {
	return task.ResourceID != nil && *task.ResourceID == strconv.Itoa(vmid) &&
		(strings.HasSuffix(task.Type, "_volume") || strings.HasSuffix(task.Type, "_disk_resize"))
}

// queued asks for a change of a disk, which the platform only queues, and
// waits until the disks show it. The change is over early when its task
// failed: that is the task of the instance that was not there before.
func (r *instanceVolumeResource) queued(ctx context.Context, vmid int, ask func(context.Context) error, done func([]platform.InstanceDisk) (bool, error)) error {
	// The disks alone decide whether the change is made: without the tasks a
	// failure only takes until the timeout to be told.
	before := map[string]bool{}
	tasks, tasksErr := r.api.ListTasks(ctx)
	for _, task := range tasks {
		before[task.TaskID] = true
	}
	if err := ask(ctx); err != nil {
		return err
	}
	return waitUntil(ctx, diskPollInterval, func(ctx context.Context) (bool, error) {
		running, failure := false, ""
		if tasksErr == nil {
			tasks, _ := r.api.ListTasks(ctx)
			for _, task := range tasks {
				if before[task.TaskID] || !diskTask(task, vmid) {
					continue
				}
				switch task.Status {
				case "COMPLETED":
				case "FAILED", "CANCELLED":
					failure = "the platform could not make the change"
					if task.Error != nil && *task.Error != "" {
						failure += ": " + *task.Error
					}
				default:
					running = true
				}
			}
		}
		disks, err := r.api.ListInstanceDisks(ctx)
		if err != nil {
			return false, err
		}
		reached, err := done(disks)
		switch {
		case err != nil:
			return false, finalError{err}
		case running:
			return false, nil
		case !reached && failure != "":
			return false, stop("%s", failure)
		}
		return reached, nil
	})
}

// newDisk makes a change that gives an instance another disk, and returns it.
func (r *instanceVolumeResource) newDisk(ctx context.Context, from, vmid int, sizeGiB int64, ask func(context.Context) error) (*platform.InstanceDisk, error) {
	disks, err := r.api.ListInstanceDisks(ctx)
	if err != nil {
		return nil, err
	}
	before := map[string]bool{}
	for _, disk := range disks {
		if disk.InstanceID == vmid {
			before[disk.Name] = true
		}
	}
	var added *platform.InstanceDisk
	err = r.queued(ctx, from, ask, func(disks []platform.InstanceDisk) (bool, error) {
		added = nil
		for i, disk := range disks {
			if disk.InstanceID != vmid || before[disk.Name] || !disk.Attached || disk.Root || (disk.SizeKnown && int64(disk.SizeGiB()) != sizeGiB) {
				continue
			}
			if added != nil {
				return false, fmt.Errorf("the instance %d got the disks %s and %s at the same time, and there is no telling which is this one. "+
					"Import the right one (terraform import <address> %d/%s or %d/%s) and delete the other if nothing needs it",
					vmid, added.Name, disk.Name, vmid, added.Device, vmid, disk.Device)
			}
			added = &disks[i]
		}
		return added != nil, nil
	})
	return added, err
}

// attachment attaches a disk to its instance again, or detaches it.
func (r *instanceVolumeResource) attachment(ctx context.Context, disk *platform.InstanceDisk, attached bool) (*platform.InstanceDisk, error) {
	ask := func(ctx context.Context) error { return r.api.DetachInstanceVolume(ctx, disk.InstanceID, disk.Device) }
	if attached {
		ask = func(ctx context.Context) error {
			return r.api.MoveInstanceVolume(ctx, disk.InstanceID, disk.Device, disk.InstanceID)
		}
	}
	var now *platform.InstanceDisk
	err := r.queued(ctx, disk.InstanceID, ask, func(disks []platform.InstanceDisk) (bool, error) {
		if now = findDisk(disks, disk.InstanceID, disk.Name); now == nil {
			return false, errDiskGone
		}
		return now.Attached == attached, nil
	})
	return now, err
}

func (r *instanceVolumeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan instanceVolumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vmid, size := int(plan.VMID.ValueInt64()), plan.SizeGB.ValueInt64()
	defer lockDisks(vmid)()
	ctx, cancel := withTimeout(ctx, plan.Timeout, defaultInstanceVolumeTimeout)
	defer cancel()
	disk, err := r.newDisk(ctx, vmid, vmid, size, func(ctx context.Context) error {
		return r.api.AttachInstanceVolume(ctx, vmid, int(size))
	})
	if err != nil {
		apiError(&resp.Diagnostics, fmt.Sprintf("add a disk to the instance %d", vmid), err)
		return
	}
	detach := !plan.Attached.ValueBool()
	keep(ctx, &plan, disk, &resp.State, &resp.Diagnostics)
	if detach && !resp.Diagnostics.HasError() {
		if disk, err = r.attachment(ctx, disk, false); err != nil {
			apiError(&resp.Diagnostics, "detach the new disk", err)
			return
		}
		keep(ctx, &plan, disk, &resp.State, &resp.Diagnostics)
	}
}

// keep puts the disk as it is now into the state. Every step of a change does
// so: when a later one fails, the state still knows the disk.
func keep(ctx context.Context, m *instanceVolumeModel, disk *platform.InstanceDisk, state *tfsdk.State, diags *diag.Diagnostics) {
	m.set(disk)
	diags.Append(state.Set(ctx, m)...)
}

func (r *instanceVolumeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state instanceVolumeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	disks, err := r.api.ListInstanceDisks(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "read the disk", err)
		return
	}
	disk := findDisk(disks, int(state.VMID.ValueInt64()), state.ID.ValueString())
	if state.ID.IsNull() { // an import names the slot
		for i := range disks {
			if int64(disks[i].InstanceID) == state.VMID.ValueInt64() && disks[i].Device == state.Device.ValueString() {
				disk = &disks[i]
			}
		}
		state.Timeout, state.KeepOnDestroy = types.StringValue(defaultInstanceVolumeTimeout), types.BoolValue(false)
		switch {
		case disk == nil:
		case disk.Root:
			resp.Diagnostics.AddError("Not an additional disk", fmt.Sprintf(
				"%s is the disk the instance %d boots from. It belongs to rso_instance.", disk.Device, disk.InstanceID))
			return
		case !disk.SizeKnown:
			resp.Diagnostics.AddError("The size of the disk is not known", "The platform cannot read the size of the disk just now. Try the import again.")
			return
		}
	}
	if disk == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(disk)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *instanceVolumeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state instanceVolumeModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	from, to := int(state.VMID.ValueInt64()), int(plan.VMID.ValueInt64())
	size, attached := plan.SizeGB.ValueInt64(), plan.Attached.ValueBool()
	defer lockDisks(from, to)()
	ctx, cancel := withTimeout(ctx, plan.Timeout, defaultInstanceVolumeTimeout)
	defer cancel()

	disk, err := r.disk(ctx, from, state.ID.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the disk", err)
		return
	}
	state.Timeout, state.KeepOnDestroy = plan.Timeout, plan.KeepOnDestroy
	step := func(what string, now *platform.InstanceDisk, err error) bool {
		if err != nil {
			apiError(&resp.Diagnostics, what, err)
			return false
		}
		disk = now
		keep(ctx, &state, disk, &resp.State, &resp.Diagnostics)
		return !resp.Diagnostics.HasError()
	}
	if from != to {
		what := fmt.Sprintf("move the disk to the instance %d", to)
		wasAttached := disk.Attached
		if disk.Attached {
			now, err := r.attachment(ctx, disk, false)
			if !step(what+" (detaching it)", now, err) {
				return
			}
		}
		now, err := r.newDisk(ctx, from, to, state.SizeGB.ValueInt64(), func(ctx context.Context) error {
			return r.api.MoveInstanceVolume(ctx, from, disk.Device, to)
		})
		if err != nil && wasAttached {
			r.putBack(ctx, disk, &state, resp)
		}
		if !step(what, now, err) {
			return
		}
	}
	if attached && !disk.Attached {
		now, err := r.attachment(ctx, disk, true)
		if !step("attach the disk", now, err) {
			return
		}
	}
	if size > state.SizeGB.ValueInt64() {
		now, err := r.grow(ctx, disk, size)
		if !step("grow the disk", now, err) {
			return
		}
	}
	if !attached && disk.Attached {
		now, err := r.attachment(ctx, disk, false)
		if !step("detach the disk", now, err) {
			return
		}
	}
	keep(ctx, &state, disk, &resp.State, &resp.Diagnostics)
}

// putBack attaches a disk to its instance again after it could not be moved.
func (r *instanceVolumeResource) putBack(ctx context.Context, disk *platform.InstanceDisk, state *instanceVolumeModel, resp *resource.UpdateResponse) {
	// The move may have used up the timeout.
	ctx, cancel := withTimeout(context.WithoutCancel(ctx), types.StringValue(defaultInstanceVolumeTimeout), defaultInstanceVolumeTimeout)
	defer cancel()
	now, err := r.attachment(ctx, disk, true)
	if err != nil {
		resp.Diagnostics.AddWarning("The disk is detached", fmt.Sprintf(
			"The disk %s was detached from the instance %d to be moved, and attaching it again failed: %s. Its data is kept. The next apply tries again.", disk.Name, disk.InstanceID, err))
		return
	}
	keep(ctx, state, now, &resp.State, &resp.Diagnostics)
}

func (r *instanceVolumeResource) grow(ctx context.Context, disk *platform.InstanceDisk, size int64) (*platform.InstanceDisk, error) {
	var now *platform.InstanceDisk
	err := r.queued(ctx, disk.InstanceID, func(ctx context.Context) error {
		return r.api.ResizeInstanceDisk(ctx, disk.InstanceID, disk.Device, int(size))
	}, func(disks []platform.InstanceDisk) (bool, error) {
		if now = findDisk(disks, disk.InstanceID, disk.Name); now == nil {
			return false, errDiskGone
		}
		return now.SizeKnown && int64(now.SizeGiB()) >= size, nil
	})
	return now, err
}

func (r *instanceVolumeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state instanceVolumeModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vmid, name := int(state.VMID.ValueInt64()), state.ID.ValueString()
	defer lockDisks(vmid)()
	ctx, cancel := withTimeout(ctx, state.Timeout, defaultInstanceVolumeTimeout)
	defer cancel()
	err := r.remove(ctx, vmid, name, state.KeepOnDestroy.ValueBool())
	if isGone(err) {
		// The instance or the slot is gone; the disk is only when it is not listed.
		if _, now := r.disk(ctx, vmid, name); errors.Is(now, errDiskGone) {
			return
		}
	}
	if err != nil && !errors.Is(err, errDiskGone) {
		apiError(&resp.Diagnostics, "remove the disk", err)
	}
}

// remove detaches a disk and deletes it, unless it is to be kept.
func (r *instanceVolumeResource) remove(ctx context.Context, vmid int, name string, keepData bool) error {
	disk, err := r.disk(ctx, vmid, name)
	if err != nil {
		return err
	}
	if disk.Attached {
		if disk, err = r.attachment(ctx, disk, false); err != nil {
			return err
		}
	}
	if keepData {
		return nil
	}
	return r.queued(ctx, vmid, func(ctx context.Context) error { return r.api.DeleteInstanceVolume(ctx, vmid, disk.Device) },
		func(disks []platform.InstanceDisk) (bool, error) { return findDisk(disks, vmid, name) == nil, nil })
}

func (r *instanceVolumeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	vmid, device, found := strings.Cut(req.ID, "/")
	id, err := strconv.ParseInt(vmid, 10, 64)
	if !found || err != nil || device == "" {
		resp.Diagnostics.AddError("Invalid import id", "Import a disk by the instance's vmid and the disk's slot, such as 1001/scsi1.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vmid"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("device"), device)...)
}

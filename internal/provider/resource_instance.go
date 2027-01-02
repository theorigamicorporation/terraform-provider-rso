// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// rootDisk is the name of an instance's first disk.
const rootDisk = "scsi0"

type instanceResource struct{ api *platform.Client }

type instanceModel struct {
	ID           types.String `tfsdk:"id"`
	VMID         types.Int64  `tfsdk:"vmid"`
	Name         types.String `tfsdk:"name"`
	Template     types.String `tfsdk:"template"`
	ImageID      types.Int64  `tfsdk:"image_id"`
	Description  types.String `tfsdk:"description"`
	CPUs         types.Int64  `tfsdk:"cpus"`
	MemoryMB     types.Int64  `tfsdk:"memory_mb"`
	RootDiskGB   types.Int64  `tfsdk:"root_disk_gb"`
	SSHPublicKey types.String `tfsdk:"ssh_public_key"`
	SSHKeyIDs    types.List   `tfsdk:"ssh_key_ids"`
	Password     types.String `tfsdk:"password"`
	Status       types.String `tfsdk:"status"`
}

func NewInstanceResource() resource.Resource { return &instanceResource{} }

func (r *instanceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance"
}

func (r *instanceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replaceStr := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A virtual machine cloned from an OS template or from an image of the tenant. CPU, memory and root disk can grow in place; " +
			"CPU and memory changes take effect at the next reboot. The root disk can only grow.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"vmid": schema.Int64Attribute{Computed: true, MarkdownDescription: "Numeric id of the VM.", PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required: true, PlanModifiers: replaceStr,
				MarkdownDescription: "Hostname of the VM. Changing it creates a new VM.",
			},
			"template": schema.StringAttribute{
				Optional: true, PlanModifiers: replaceStr,
				MarkdownDescription: "Id of the OS template to clone, from the `rso_instance_templates` data source. Set this or `image_id`. Changing it creates a new VM.",
			},
			"image_id": schema.Int64Attribute{
				Optional: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				MarkdownDescription: "Id of an image of the tenant to clone, as `rso image list` shows it. Images are made from an instance, in the console or with `rso image create`. " +
					"The root disk is at least as large as the image's. Set this or `template`. Changing it creates a new VM.",
			},
			"description": schema.StringAttribute{Optional: true, PlanModifiers: replaceStr, MarkdownDescription: "Free-text description."},
			"cpus":        schema.Int64Attribute{Required: true, MarkdownDescription: "Number of vCPUs."},
			"memory_mb":   schema.Int64Attribute{Required: true, MarkdownDescription: "Memory in MiB, e.g. `4096`."},
			"root_disk_gb": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(20),
				MarkdownDescription: "Root disk size in GiB. Default `20`. Can only grow.",
			},
			"ssh_public_key": schema.StringAttribute{
				Optional: true, PlanModifiers: replaceStr,
				MarkdownDescription: "SSH public key installed for the default user through cloud-init. Can be combined with `ssh_key_ids`.",
			},
			"ssh_key_ids": schema.ListAttribute{
				Optional: true, ElementType: types.StringType,
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplace()},
				MarkdownDescription: "Ids of keys from the tenant's SSH key store (`rso_ssh_key`) to install for the default user. Changing the list creates a new instance.",
			},
			"password": schema.StringAttribute{
				Optional: true, Sensitive: true, PlanModifiers: replaceStr,
				MarkdownDescription: "Password for the default user through cloud-init. Prefer `ssh_public_key`.",
			},
			"status": schema.StringAttribute{Computed: true, MarkdownDescription: "Power state: `running` or `stopped`."},
		},
	}
}

func (r *instanceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig refuses an instance with nothing to clone, or two things.
func (r *instanceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg instanceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.Template.IsUnknown() || cfg.ImageID.IsUnknown() {
		return
	}
	if cfg.Template.IsNull() == cfg.ImageID.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("template"), "Nothing to clone, or two things", "Set exactly one of template and image_id.")
	}
}

func (r *instanceResource) get(ctx context.Context, id int64) (*platform.Instance, error) {
	instance, err := r.api.GetInstance(ctx, int(id))
	if platform.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if instance.ID == 0 {
		return nil, nil
	}
	return instance, nil
}

func (m *instanceModel) set(a *platform.Instance) {
	m.VMID = types.Int64Value(int64(a.ID))
	m.ID = types.StringValue(strconv.Itoa(a.ID))
	if a.Name != nil {
		m.Name = types.StringValue(*a.Name)
	}
	status := ""
	if a.Status != nil {
		status = *a.Status
	}
	m.Status = types.StringValue(status)
	if a.Config.Cores != nil {
		m.CPUs = types.Int64Value(int64(*a.Config.Cores))
	}
	if a.Config.Memory != nil {
		if mb, err := strconv.ParseInt(*a.Config.Memory, 10, 64); err == nil {
			m.MemoryMB = types.Int64Value(mb)
		}
	}
}

func (r *instanceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan instanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := platform.CreateInstanceInput{
		Template:    plan.Template.ValueString(),
		ImageID:     int(plan.ImageID.ValueInt64()),
		Name:        plan.Name.ValueString(),
		CPUs:        int(plan.CPUs.ValueInt64()),
		MemoryMB:    int(plan.MemoryMB.ValueInt64()),
		RootDiskGB:  int(plan.RootDiskGB.ValueInt64()),
		Description: textPtr(plan.Description),
		SSHKey:      textPtr(plan.SSHPublicKey),
		Password:    textPtr(plan.Password),
	}
	if !plan.SSHKeyIDs.IsNull() && !plan.SSHKeyIDs.IsUnknown() {
		resp.Diagnostics.Append(plan.SSHKeyIDs.ElementsAs(ctx, &input.SSHKeyIDs, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	taskID, err := r.api.CreateInstance(ctx, input)
	if err != nil {
		apiError(&resp.Diagnostics, "create the instance", err)
		return
	}
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	progress, err := r.api.WaitForTask(waitCtx, taskID, 5*time.Second)
	// When the platform no longer knows the task, the instance may be there all
	// the same: it is looked for by name, so that it is not left out of the state.
	lost := errors.Is(err, platform.ErrTaskUnknown)
	if err != nil && !lost {
		apiError(&resp.Diagnostics, "create the instance", err)
		return
	}
	err = nil
	var vm *platform.Instance
	if progress != nil && progress.Result != nil {
		var result struct {
			VMID int64 `json:"vmid"`
		}
		if json.Unmarshal([]byte(*progress.Result), &result) == nil && result.VMID > 0 {
			vm, err = r.get(ctx, result.VMID)
		}
	}
	if vm == nil && err == nil {
		vm, err = r.api.FindInstanceByName(ctx, plan.Name.ValueString())
	}
	if err == nil && vm == nil && lost {
		resp.Diagnostics.AddError("Instance not created, as far as is known", fmt.Sprintf(
			"The platform no longer knows the task %s that was to create the instance %q, and lists no such instance. "+
				"Look in the console before the next apply: if the instance appears there, import it.", taskID, plan.Name.ValueString()))
		return
	}
	if err != nil || vm == nil {
		resp.Diagnostics.AddError("Instance created but not found",
			fmt.Sprintf("The create task %s finished but the instance %q could not be read back (%v).", taskID, plan.Name.ValueString(), err))
		return
	}
	cpus, mem := plan.CPUs, plan.MemoryMB
	plan.set(vm)
	plan.CPUs, plan.MemoryMB = cpus, mem
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *instanceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state instanceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vm, err := r.get(ctx, state.VMID.ValueInt64())
	if err != nil {
		apiError(&resp.Diagnostics, "read the instance", err)
		return
	}
	if vm == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(vm)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *instanceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state instanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vmid := state.VMID.ValueInt64()
	if !plan.CPUs.Equal(state.CPUs) || !plan.MemoryMB.Equal(state.MemoryMB) {
		err := r.api.ResizeInstance(ctx, int(vmid), int(plan.CPUs.ValueInt64()), int(plan.MemoryMB.ValueInt64()))
		if err != nil {
			apiError(&resp.Diagnostics, "resize the instance", err)
			return
		}
	}
	if !plan.RootDiskGB.Equal(state.RootDiskGB) {
		if plan.RootDiskGB.ValueInt64() < state.RootDiskGB.ValueInt64() {
			resp.Diagnostics.AddAttributeError(path.Root("root_disk_gb"), "Disks cannot shrink",
				"root_disk_gb can only be increased. Recreate the instance to get a smaller disk.")
			return
		}
		err := r.api.ResizeInstanceDisk(ctx, int(vmid), rootDisk, int(plan.RootDiskGB.ValueInt64()))
		if err != nil {
			apiError(&resp.Diagnostics, "resize the root disk", err)
			return
		}
	}
	plan.ID, plan.VMID, plan.Status = state.ID, state.VMID, state.Status
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// waitFor polls the VM until done(vm) is true; a missing VM is passed as nil.
func (r *instanceResource) waitFor(ctx context.Context, vmid int64, timeout time.Duration, done func(*platform.Instance) bool) error {
	deadline := time.Now().Add(timeout)
	for {
		vm, err := r.get(ctx, vmid)
		if err == nil && done(vm) {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return fmt.Errorf("timed out after %s", timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

func (r *instanceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state instanceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vmid := state.VMID.ValueInt64()
	vm, err := r.get(ctx, vmid)
	if err != nil {
		apiError(&resp.Diagnostics, "read the instance before deleting it", err)
		return
	}
	if vm == nil {
		return
	}
	// A running VM cannot be destroyed: stop it first and wait.
	if vm.Status != nil && *vm.Status == "running" {
		if err := r.api.StopInstance(ctx, int(vmid)); err != nil {
			apiError(&resp.Diagnostics, "stop the instance", err)
			return
		}
		if err := r.waitFor(ctx, vmid, 5*time.Minute, func(v *platform.Instance) bool {
			return v == nil || (v.Status != nil && *v.Status == "stopped")
		}); err != nil {
			apiError(&resp.Diagnostics, "wait for the instance to stop", err)
			return
		}
	}
	if err := r.api.DeleteInstance(ctx, int(vmid)); err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the instance", err)
		return
	}
	if err := r.waitFor(ctx, vmid, 10*time.Minute, func(v *platform.Instance) bool { return v == nil }); err != nil {
		apiError(&resp.Diagnostics, "wait for the instance to be deleted", err)
	}
}

func (r *instanceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	vmid, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", "Import an instance by its numeric vmid.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vmid"), vmid)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

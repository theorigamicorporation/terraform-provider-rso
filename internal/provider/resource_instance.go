// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"encoding/json"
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

type instanceResource struct{ api *platform.Client }

type instanceModel struct {
	ID           types.String `tfsdk:"id"`
	VMID         types.Int64  `tfsdk:"vmid"`
	Name         types.String `tfsdk:"name"`
	Template     types.String `tfsdk:"template"`
	Description  types.String `tfsdk:"description"`
	CPUs         types.Int64  `tfsdk:"cpus"`
	MemoryMB     types.Int64  `tfsdk:"memory_mb"`
	RootDiskGB   types.Int64  `tfsdk:"root_disk_gb"`
	SSHPublicKey types.String `tfsdk:"ssh_public_key"`
	SSHKeyIDs    types.List   `tfsdk:"ssh_key_ids"`
	Password     types.String `tfsdk:"password"`
	Status       types.String `tfsdk:"status"`
	Node         types.String `tfsdk:"node"`
}

func NewInstanceResource() resource.Resource { return &instanceResource{} }

func (r *instanceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance"
}

func (r *instanceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replaceStr := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A virtual machine cloned from an OS template. CPU, memory and root disk can grow in place; " +
			"CPU and memory changes take effect at the next reboot. The root disk can only grow.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"vmid": schema.Int64Attribute{Computed: true, MarkdownDescription: "Numeric id of the VM.", PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required: true, PlanModifiers: replaceStr,
				MarkdownDescription: "Hostname of the VM. Changing it creates a new VM.",
			},
			"template": schema.StringAttribute{
				Required: true, PlanModifiers: replaceStr,
				MarkdownDescription: "Id of the OS template to clone, from the `rso_instance_templates` data source. Changing it creates a new VM.",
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
			"node":   schema.StringAttribute{Computed: true, MarkdownDescription: "Hypervisor node the VM runs on.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *instanceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

type instanceAPI struct {
	VMID   int64   `json:"vmid"`
	Name   *string `json:"name"`
	Status *string `json:"status"`
	Node   *string `json:"node"`
	CPUs   *int64  `json:"cpus"`
	Config struct {
		Cores  *int64  `json:"cores"`
		Memory *string `json:"memory"`
	} `json:"config"`
}

const instanceFields = `vmid name status node cpus config { cores memory }`

func (r *instanceResource) get(ctx context.Context, vmid int64) (*instanceAPI, error) {
	var out struct {
		Qemu *instanceAPI `json:"qemu"`
	}
	err := r.api.Do(ctx, `query($id: ID!) { qemu(id: $id) { `+instanceFields+` } }`,
		map[string]any{"id": strconv.FormatInt(vmid, 10)}, &out)
	if err != nil {
		if platform.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return out.Qemu, nil
}

func (r *instanceResource) findByName(ctx context.Context, name string) (*instanceAPI, error) {
	var out struct {
		All struct {
			Items []instanceAPI `json:"items"`
		} `json:"allQemus"`
	}
	if err := r.api.Do(ctx, `query { allQemus { items { `+instanceFields+` } } }`, nil, &out); err != nil {
		return nil, err
	}
	for i := range out.All.Items {
		if out.All.Items[i].Name != nil && *out.All.Items[i].Name == name {
			return &out.All.Items[i], nil
		}
	}
	return nil, nil
}

func (m *instanceModel) set(a *instanceAPI) {
	m.VMID = types.Int64Value(a.VMID)
	m.ID = types.StringValue(strconv.FormatInt(a.VMID, 10))
	if a.Name != nil {
		m.Name = types.StringValue(*a.Name)
	}
	status := ""
	if a.Status != nil {
		status = *a.Status
	}
	m.Status = types.StringValue(status)
	node := ""
	if a.Node != nil {
		node = *a.Node
	}
	m.Node = types.StringValue(node)
	if a.Config.Cores != nil {
		m.CPUs = types.Int64Value(*a.Config.Cores)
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
	input := map[string]any{
		"templateVmId": plan.Template.ValueString(),
		"name":         plan.Name.ValueString(),
		"cpus":         plan.CPUs.ValueInt64(),
		"memory":       plan.MemoryMB.ValueInt64(),
		"rootDiskSize": plan.RootDiskGB.ValueInt64(),
	}
	for key, v := range map[string]types.String{"description": plan.Description, "sshKey": plan.SSHPublicKey, "password": plan.Password} {
		if s := strPtr(v); s != nil {
			input[key] = s
		}
	}
	if !plan.SSHKeyIDs.IsNull() && !plan.SSHKeyIDs.IsUnknown() {
		var ids []string
		resp.Diagnostics.Append(plan.SSHKeyIDs.ElementsAs(ctx, &ids, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if len(ids) > 0 {
			input["sshKeyIds"] = ids
		}
	}
	var out struct {
		TaskID string `json:"createQemuFromTemplate"`
	}
	if err := r.api.Do(ctx, `mutation($input: CreateQemuFromTemplate!) { createQemuFromTemplate(input: $input) }`,
		map[string]any{"input": input}, &out); err != nil {
		apiError(&resp.Diagnostics, "create the instance", err)
		return
	}
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	progress, err := r.api.WaitForTask(waitCtx, out.TaskID, 5*time.Second)
	if err != nil {
		apiError(&resp.Diagnostics, "create the instance", err)
		return
	}
	var vm *instanceAPI
	if progress.Result != nil {
		var result struct {
			VMID int64 `json:"vmid"`
		}
		if json.Unmarshal([]byte(*progress.Result), &result) == nil && result.VMID > 0 {
			vm, err = r.get(ctx, result.VMID)
		}
	}
	if vm == nil && err == nil {
		vm, err = r.findByName(ctx, plan.Name.ValueString())
	}
	if err != nil || vm == nil {
		resp.Diagnostics.AddError("Instance created but not found",
			fmt.Sprintf("The clone task %s finished but the VM %q could not be read back (%v).", out.TaskID, plan.Name.ValueString(), err))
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
		err := r.api.Do(ctx, `mutation($input: ResizeQemu!) { resizeQemu(input: $input) }`,
			map[string]any{"input": map[string]any{"vmid": vmid, "cpus": plan.CPUs.ValueInt64(), "memory": plan.MemoryMB.ValueInt64()}}, nil)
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
		err := r.api.Do(ctx, `mutation($input: ResizeQemuDisk!) { resizeQemuDisk(input: $input) }`,
			map[string]any{"input": map[string]any{"vmid": vmid, "disk": "scsi0", "size": plan.RootDiskGB.ValueInt64()}}, nil)
		if err != nil {
			apiError(&resp.Diagnostics, "resize the root disk", err)
			return
		}
	}
	plan.ID, plan.VMID, plan.Node, plan.Status = state.ID, state.VMID, state.Node, state.Status
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// waitFor polls the VM until done(vm) is true; a missing VM is passed as nil.
func (r *instanceResource) waitFor(ctx context.Context, vmid int64, timeout time.Duration, done func(*instanceAPI) bool) error {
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
		if err := r.api.Do(ctx, `mutation($id: Int!) { stopQemu(vmid: $id) }`, map[string]any{"id": vmid}, nil); err != nil {
			apiError(&resp.Diagnostics, "stop the instance", err)
			return
		}
		if err := r.waitFor(ctx, vmid, 5*time.Minute, func(v *instanceAPI) bool {
			return v == nil || (v.Status != nil && *v.Status == "stopped")
		}); err != nil {
			apiError(&resp.Diagnostics, "wait for the instance to stop", err)
			return
		}
	}
	if err := r.api.Do(ctx, `mutation($id: Int!) { deleteQemu(vmid: $id) }`, map[string]any{"id": vmid}, nil); err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the instance", err)
		return
	}
	if err := r.waitFor(ctx, vmid, 10*time.Minute, func(v *instanceAPI) bool { return v == nil }); err != nil {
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

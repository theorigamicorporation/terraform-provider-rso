// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

const sshKeyFields = `id name scope keyType fingerprint publicKey`

type sshKeyAPI struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
}

type sshKeyResource struct{ api *platform.Client }

type sshKeyModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	PublicKey   types.String `tfsdk:"public_key"`
	Scope       types.String `tfsdk:"scope"`
	KeyType     types.String `tfsdk:"key_type"`
	Fingerprint types.String `tfsdk:"fingerprint"`
}

func NewSSHKeyResource() resource.Resource { return &sshKeyResource{} }

func (r *sshKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_key"
}

func (r *sshKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An SSH **public** key in the tenant's key store, to install on instances with `rso_instance.ssh_key_ids`. " +
			"Private keys are refused. Deleting the key does not remove it from instances that already have it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the key, unique among the tenant's keys of the same scope. Can be changed in place.",
			},
			"public_key": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "One public key line, for example `file(\"~/.ssh/id_ed25519.pub\")`. Changing it creates a new key.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"scope": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("tenant"),
				MarkdownDescription: "`tenant` (default): every member can install it; adding it needs the `sshKeys.manage` permission. `personal`: only the account that added it. Changing it creates a new key.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"key_type":    schema.StringAttribute{Computed: true, MarkdownDescription: "For example `ssh-ed25519`.", PlanModifiers: keep},
			"fingerprint": schema.StringAttribute{Computed: true, MarkdownDescription: "SHA256 fingerprint, as `ssh-keygen -l` prints it.", PlanModifiers: keep},
		},
	}
}

func (r *sshKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

// personalOp picks the operation for the key's scope.
func personalOp(scope, shared, personal string) string {
	if strings.EqualFold(scope, "personal") {
		return personal
	}
	return shared
}

// keyBody is the part the API stores: type and base64, without the comment.
func keyBody(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return strings.TrimSpace(line)
	}
	return fields[0] + " " + fields[1]
}

func (m *sshKeyModel) set(a sshKeyAPI) {
	m.ID = types.StringValue(a.ID)
	m.Name = types.StringValue(a.Name)
	m.Scope = types.StringValue(strings.ToLower(a.Scope))
	m.KeyType = types.StringValue(a.KeyType)
	m.Fingerprint = types.StringValue(a.Fingerprint)
	// The configured line may carry a comment the API does not keep; it is the
	// same key as long as the body matches, so the configured text stays.
	if m.PublicKey.IsNull() || m.PublicKey.IsUnknown() || keyBody(m.PublicKey.ValueString()) != a.PublicKey {
		m.PublicKey = types.StringValue(a.PublicKey)
	}
}

func (r *sshKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A shared key and a personal one are separate operations with separate permissions.
	op := personalOp(plan.Scope.ValueString(), "addSshKey", "addPersonalSshKey")
	var out map[string]sshKeyAPI
	err := r.api.Do(ctx, `mutation($input: AddSshKeyInput!) { `+op+`(input: $input) { `+sshKeyFields+` } }`,
		map[string]any{"input": map[string]any{
			"name":      plan.Name.ValueString(),
			"publicKey": strings.TrimSpace(plan.PublicKey.ValueString()),
		}}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "add the SSH key", err)
		return
	}
	plan.set(out[op])
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sshKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Key *sshKeyAPI `json:"sshKey"`
	}
	err := r.api.Do(ctx, `query($id: ID!) { sshKey(id: $id) { `+sshKeyFields+` } }`,
		map[string]any{"id": state.ID.ValueString()}, &out)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "read the SSH key", err)
		return
	}
	if out.Key == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(*out.Key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *sshKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Only the name changes in place; the key and its scope force replacement.
	var plan, state sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Name.ValueString() != state.Name.ValueString() {
		op := personalOp(state.Scope.ValueString(), "renameSshKey", "renamePersonalSshKey")
		err := r.api.Do(ctx, `mutation($id: ID!, $name: String!) { `+op+`(id: $id, name: $name) { id name } }`,
			map[string]any{"id": state.ID.ValueString(), "name": plan.Name.ValueString()}, nil)
		if err != nil {
			apiError(&resp.Diagnostics, "rename the SSH key", err)
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sshKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	op := personalOp(state.Scope.ValueString(), "deleteSshKey", "deletePersonalSshKey")
	err := r.api.Do(ctx, `mutation($id: ID!) { `+op+`(id: $id) }`,
		map[string]any{"id": state.ID.ValueString()}, nil)
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the SSH key", err)
	}
}

func (r *sshKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---- data source: a stored key by name

type sshKeyDataSource struct{ api *platform.Client }

func NewSSHKeyDataSource() datasource.DataSource { return &sshKeyDataSource{} }

func (d *sshKeyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_key"
}

func (d *sshKeyDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dschema.Schema{
		MarkdownDescription: "A key already in the tenant's SSH key store, looked up by name, to use in `rso_instance.ssh_key_ids`.",
		Attributes: map[string]dschema.Attribute{
			"name":        dschema.StringAttribute{Required: true, MarkdownDescription: "Name of the key in the store."},
			"id":          dschema.StringAttribute{Computed: true},
			"public_key":  dschema.StringAttribute{Computed: true, MarkdownDescription: "The key: type and base64, without a comment."},
			"scope":       dschema.StringAttribute{Computed: true, MarkdownDescription: "`tenant` or `personal`."},
			"key_type":    dschema.StringAttribute{Computed: true},
			"fingerprint": dschema.StringAttribute{Computed: true, MarkdownDescription: "SHA256 fingerprint."},
		},
	}
}

func (d *sshKeyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (d *sshKeyDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model sshKeyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Keys []struct {
			sshKeyAPI
			Usable bool `json:"usable"`
		} `json:"sshKeys"`
	}
	if err := d.api.Do(ctx, `query { sshKeys { `+sshKeyFields+` usable } }`, nil, &out); err != nil {
		apiError(&resp.Diagnostics, "list SSH keys", err)
		return
	}
	// A shared key wins over a personal one of the same name; a key the caller
	// cannot install is never returned.
	var found *sshKeyAPI
	for i := range out.Keys {
		k := out.Keys[i]
		if k.Name != model.Name.ValueString() || !k.Usable {
			continue
		}
		if found == nil || k.Scope == "TENANT" {
			found = &out.Keys[i].sshKeyAPI
		}
	}
	if found == nil {
		resp.Diagnostics.AddError("SSH key not found", "No usable SSH key named \""+model.Name.ValueString()+"\" in the tenant's key store.")
		return
	}
	model.PublicKey = types.StringNull()
	model.set(*found)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

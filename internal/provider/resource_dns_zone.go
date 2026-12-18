// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type dnsZoneResource struct{ api *platform.Client }

type dnsZoneModel struct {
	ID          types.String `tfsdk:"id"`
	Domain      types.String `tfsdk:"domain"`
	Status      types.String `tfsdk:"status"`
	Nameservers types.List   `tfsdk:"nameservers"`
}

func NewDNSZoneResource() resource.Resource { return &dnsZoneResource{} }

func (r *dnsZoneResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_zone"
}

func (r *dnsZoneResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A DNS zone for a domain of your own, hosted by the platform's name servers. " +
			"The domain has to be verified first: take it from `rso_domain_verification`. " +
			"Creating the zone answers with the `nameservers` to set for the domain at its registrar; the zone is `PENDING` until that delegation is seen and `ACTIVE` afterwards. " +
			"Records (`rso_dns_record`) can be put into a pending zone, so it can be filled before the name servers are switched. " +
			"Once the domain is delegated, the TXT record that proves it has to exist in this zone as well. " +
			"The zone can only be destroyed when it has no records and no published hosts left, and destroying it also ends the verification of the domain.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The zone's name, which is the domain."},
			"domain": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "The verified domain to host, e.g. `example.com`, in lower case without a trailing dot. Changing it creates another zone.",
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`PENDING` while the domain is not delegated to `nameservers` yet (nothing in the zone answers), `ACTIVE`, or `LOST` when the delegation went away.",
			},
			"nameservers": schema.ListAttribute{
				Computed: true, ElementType: types.StringType, PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The name servers to set for the domain at its registrar.",
			},
		},
	}
}

func (r *dnsZoneResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *dnsZoneResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg dnsZoneModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	checkHostName(&resp.Diagnostics, "domain", cfg.Domain)
}

func (m *dnsZoneModel) set(a *platform.DNSZone) {
	m.ID = types.StringValue(a.Name)
	m.Domain = types.StringValue(a.Name)
	m.Status = types.StringValue(a.Status)
	servers := make([]attr.Value, 0, len(a.Nameservers))
	for _, server := range a.Nameservers {
		servers = append(servers, types.StringValue(server))
	}
	m.Nameservers = types.ListValueMust(types.StringType, servers)
}

func (r *dnsZoneResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsZoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	zone, err := r.api.CreateDNSZone(ctx, plan.Domain.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "create the DNS zone", err)
		return
	}
	plan.set(zone)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dnsZoneResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dnsZoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	zone, err := r.api.GetDNSZone(ctx, state.ID.ValueString())
	if platform.IsNotFound(err) || (err == nil && zone.Name == "") {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the DNS zone", err)
		return
	}
	if !zone.Delegated {
		resp.Diagnostics.AddError("Not a zone of your own", fmt.Sprintf(
			"%s is a zone the platform offers to its tenants, not one this tenant hosts. It cannot be managed as rso_dns_zone; put records in it with rso_dns_record.", zone.Name))
		return
	}
	state.set(zone)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is never called: the one argument replaces the resource.
func (r *dnsZoneResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan dnsZoneModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete stops hosting the zone. The platform asks for the zone's name once
// more as a confirmation, which the SDK sends along; it refuses while the
// zone has records or published hosts.
func (r *dnsZoneResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dnsZoneModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteDNSZone(ctx, state.ID.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the DNS zone", err)
	}
}

func (r *dnsZoneResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type dnsRecordResource struct{ api *platform.Client }

type dnsRecordModel struct {
	ID      types.String `tfsdk:"id"`
	Zone    types.String `tfsdk:"zone"`
	Name    types.String `tfsdk:"name"`
	Type    types.String `tfsdk:"type"`
	Content types.String `tfsdk:"content"`
	TTL     types.Int64  `tfsdk:"ttl"`
}

func NewDNSRecordResource() resource.Resource { return &dnsRecordResource{} }

func (r *dnsRecordResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_record"
}

func (r *dnsRecordResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A DNS record in one of the tenant's zones: a zone of its own (`rso_dns_zone`) or one the platform offers (see the `rso_dns_zones` data source). " +
			"In a zone the platform offers, a name belongs to the tenant that first creates a record under it, and the zone itself, wildcards and names starting with an underscore are not available. " +
			"In a zone of your own all of those are yours, and a record can carry a `ttl`. The content can be changed in place.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"zone": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "Name of the zone, e.g. `example.com`. Changing it creates a new record.",
			},
			"name": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "Full name of the record inside the zone, in lower case, e.g. `shop.example.com`. In a zone of your own the zone's name itself is the record at its top. Changing it creates a new record.",
			},
			"type": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "`A`, `AAAA`, `CNAME`, `TXT` or, in a zone of your own, `MX`, `SRV` or `CAA`. Changing it creates a new record.",
			},
			"content": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Value of the record: an address for `A` and `AAAA`, a host name for `CNAME`, text for `TXT`, a priority and a mail host for `MX` (`10 mail.example.com`), " +
					"a priority, a weight, a port and a host name for `SRV` (`10 5 5060 sip.example.com`, under a name such as `_sip._tcp.example.com`), " +
					"or flags, a tag and a value in quotes for `CAA` (`0 issue \"ca.example.net\"`). Private and internal targets are refused.",
			},
			"ttl": schema.Int64Attribute{
				Optional: true, Computed: true,
				// The order matters: an unset ttl first takes the value in the
				// state (null included), and only a value that then differs
				// from the state replaces the record.
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplace()},
				MarkdownDescription: "Seconds a resolver may keep the answer, from 60 to 86400, for a record in a zone of your own. " +
					"Left out, the platform's default applies and the attribute is null; in a zone the platform offers that is the only choice, and a `ttl` there is refused. " +
					"The records of one name and type share one TTL: a record added to such a set takes the set's, and shows it here. " +
					"The TTL of a record cannot be changed in place, so changing it creates a new record. " +
					"Removing `ttl` from the configuration keeps the TTL the record has; replace the record to go back to the default.",
			},
		},
	}
}

// The range of a TTL the platform accepts, in seconds.
const (
	minTTL = 60
	maxTTL = 86400
)

func (r *dnsRecordResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg dnsRecordModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || cfg.TTL.IsNull() || cfg.TTL.IsUnknown() {
		return
	}
	if ttl := cfg.TTL.ValueInt64(); ttl < minTTL || ttl > maxTTL {
		resp.Diagnostics.AddAttributeError(path.Root("ttl"), "Invalid value",
			fmt.Sprintf("ttl is a number of seconds from %d to %d, got %d. Leave it out for the platform's default.", minTTL, maxTTL, ttl))
	}
}

func (r *dnsRecordResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (m *dnsRecordModel) set(a *platform.DNSRecord) {
	m.ID = types.StringValue(a.ID)
	m.Zone = types.StringValue(a.Zone)
	m.Name = types.StringValue(a.Name)
	m.Type = types.StringValue(a.Type)
	m.Content = types.StringValue(a.Content)
	m.TTL = ttlValue(a.TTL)
}

func ttlValue(ttl *int) types.Int64 {
	if ttl == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*ttl))
}

func (r *dnsRecordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An unset ttl is unknown in the plan and zero here: the SDK then leaves
	// it out and the platform's default applies.
	created, err := r.api.CreateDNSRecordWith(ctx, platform.CreateDNSRecordInput{
		Zone: plan.Zone.ValueString(), Name: plan.Name.ValueString(), Type: plan.Type.ValueString(), Content: plan.Content.ValueString(),
		TTL: int(plan.TTL.ValueInt64()),
	})
	if err != nil {
		apiError(&resp.Diagnostics, "create the DNS record", err)
		return
	}
	plan.ID = types.StringValue(created.ID)
	plan.TTL = ttlValue(created.TTL)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dnsRecordResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	record, err := r.api.GetDNSRecord(ctx, state.ID.ValueString())
	if platform.IsNotFound(err) || (err == nil && record.ID == "") {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the DNS record", err)
		return
	}
	state.set(record)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *dnsRecordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.api.UpdateDNSRecord(ctx, state.ID.ValueString(), plan.Content.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "update the DNS record", err)
		return
	}
	plan.ID = state.ID
	if updated.ID != "" {
		plan.ID = types.StringValue(updated.ID)
	}
	plan.TTL = ttlValue(updated.TTL)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dnsRecordResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteDNSRecord(ctx, state.ID.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "delete the DNS record", err)
	}
}

func (r *dnsRecordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---- data source: the zones the tenant can put records in

type dnsZonesDataSource struct{ api *platform.Client }

type dnsZonesModel struct {
	Available types.Bool `tfsdk:"available"`
	Zones     types.List `tfsdk:"zones"`
}

func NewDNSZonesDataSource() datasource.DataSource { return &dnsZonesDataSource{} }

func (d *dnsZonesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_zones"
}

func (d *dnsZonesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dschema.Schema{
		MarkdownDescription: "The DNS zones the tenant can manage records in with `rso_dns_record`: the zones the platform offers and the tenant's own (`rso_dns_zone`).",
		Attributes: map[string]dschema.Attribute{
			"available": dschema.BoolAttribute{Computed: true, MarkdownDescription: "Whether DNS management is offered to the tenant."},
			"zones":     dschema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Zone names; empty when DNS management is not offered."},
		},
	}
}

func (d *dnsZonesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (d *dnsZonesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	available, err := d.api.DNSAvailable(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "read whether DNS is offered", err)
		return
	}
	zones, err := d.api.ListDNSZones(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "list DNS zones", err)
		return
	}
	names := make([]attr.Value, 0, len(zones))
	for _, zone := range zones {
		names = append(names, types.StringValue(zone.Name))
	}
	list, diags := types.ListValue(types.StringType, names)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &dnsZonesModel{Available: types.BoolValue(available), Zones: list})...)
}

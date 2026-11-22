// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// ---- rso_instance_templates -------------------------------------------------

type instanceTemplatesDataSource struct{ api *platform.Client }

var templateAttrTypes = map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "description": types.StringType,
}

type instanceTemplatesModel struct {
	Templates types.List `tfsdk:"templates"`
	ByName    types.Map  `tfsdk:"by_name"`
}

func NewInstanceTemplatesDataSource() datasource.DataSource { return &instanceTemplatesDataSource{} }

func (d *instanceTemplatesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance_templates"
}

func (d *instanceTemplatesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The OS templates an instance can be cloned from.",
		Attributes: map[string]schema.Attribute{
			"templates": schema.ListAttribute{
				Computed: true, ElementType: types.ObjectType{AttrTypes: templateAttrTypes},
				MarkdownDescription: "Every template with its `id`, `name` and `description`.",
			},
			"by_name": schema.MapAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Template id by template name, for `data.rso_instance_templates.all.by_name[\"ubuntu-26.04\"]`.",
			},
		},
	}
}

func (d *instanceTemplatesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (d *instanceTemplatesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var out struct {
		All struct {
			Items []struct {
				ID          string  `json:"id"`
				Name        string  `json:"name"`
				Description *string `json:"description"`
			} `json:"items"`
		} `json:"allQemuTemplates"`
	}
	if err := d.api.Do(ctx, `query { allQemuTemplates { items { id name description } } }`, nil, &out); err != nil {
		apiError(&resp.Diagnostics, "list instance templates", err)
		return
	}
	objects := make([]attr.Value, 0, len(out.All.Items))
	byName := map[string]attr.Value{}
	for _, t := range out.All.Items {
		desc := ""
		if t.Description != nil {
			desc = *t.Description
		}
		obj, diags := types.ObjectValue(templateAttrTypes, map[string]attr.Value{
			"id": types.StringValue(t.ID), "name": types.StringValue(t.Name), "description": types.StringValue(desc),
		})
		resp.Diagnostics.Append(diags...)
		objects = append(objects, obj)
		byName[t.Name] = types.StringValue(t.ID)
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: templateAttrTypes}, objects)
	resp.Diagnostics.Append(diags...)
	m, diags := types.MapValue(types.StringType, byName)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &instanceTemplatesModel{Templates: list, ByName: m})...)
}

// ---- rso_quota --------------------------------------------------------------

type quotaDataSource struct{ api *platform.Client }

type quotaModel struct {
	Used      types.Map `tfsdk:"used"`
	Limit     types.Map `tfsdk:"limit"`
	Remaining types.Map `tfsdk:"remaining"`
}

func NewQuotaDataSource() datasource.DataSource { return &quotaDataSource{} }

func (d *quotaDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_quota"
}

func (d *quotaDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	desc := " Keys: `vcpu`, `ramGb`, `diskGb`, `vms`, `ksvcs`, `pgClusters`."
	resp.Schema = schema.Schema{
		MarkdownDescription: "The tenant's current usage against its quotas.",
		Attributes: map[string]schema.Attribute{
			"used":      schema.MapAttribute{Computed: true, ElementType: types.Float64Type, MarkdownDescription: "Current usage." + desc},
			"limit":     schema.MapAttribute{Computed: true, ElementType: types.Float64Type, MarkdownDescription: "Limit." + desc},
			"remaining": schema.MapAttribute{Computed: true, ElementType: types.Float64Type, MarkdownDescription: "Limit minus usage, never negative." + desc},
		},
	}
}

func (d *quotaDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (d *quotaDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var out struct {
		Quota []struct {
			Resource string  `json:"resource"`
			Used     float64 `json:"used"`
			Limit    float64 `json:"limit"`
		} `json:"quota"`
	}
	if err := d.api.Do(ctx, `query { quota { resource used limit } }`, nil, &out); err != nil {
		apiError(&resp.Diagnostics, "read quotas", err)
		return
	}
	used, limit, remaining := map[string]attr.Value{}, map[string]attr.Value{}, map[string]attr.Value{}
	for _, q := range out.Quota {
		used[q.Resource] = types.Float64Value(q.Used)
		limit[q.Resource] = types.Float64Value(q.Limit)
		left := q.Limit - q.Used
		if left < 0 {
			left = 0
		}
		remaining[q.Resource] = types.Float64Value(left)
	}
	var model quotaModel
	var diags diag.Diagnostics
	model.Used, diags = types.MapValue(types.Float64Type, used)
	resp.Diagnostics.Append(diags...)
	model.Limit, diags = types.MapValue(types.Float64Type, limit)
	resp.Diagnostics.Append(diags...)
	model.Remaining, diags = types.MapValue(types.Float64Type, remaining)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// ---- rso_cost_estimate ------------------------------------------------------

type costEstimateDataSource struct{ api *platform.Client }

type costEstimateModel struct {
	InstanceVCPU   types.Float64 `tfsdk:"instance_vcpu"`
	InstanceRAMGB  types.Float64 `tfsdk:"instance_ram_gb"`
	InstanceDiskGB types.Float64 `tfsdk:"instance_disk_gb"`
	InstanceCount  types.Int64   `tfsdk:"instance_count"`
	Currency       types.String  `tfsdk:"currency"`
	Hourly         types.Float64 `tfsdk:"hourly"`
	Monthly        types.Float64 `tfsdk:"monthly"`
}

func NewCostEstimateDataSource() datasource.DataSource { return &costEstimateDataSource{} }

func (d *costEstimateDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cost_estimate"
}

func (d *costEstimateDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "What a set of identical instances would cost at the tenant's current prices.",
		Attributes: map[string]schema.Attribute{
			"instance_vcpu":    schema.Float64Attribute{Required: true, MarkdownDescription: "vCPUs per instance."},
			"instance_ram_gb":  schema.Float64Attribute{Required: true, MarkdownDescription: "Memory per instance in GB."},
			"instance_disk_gb": schema.Float64Attribute{Required: true, MarkdownDescription: "Disk per instance in GB."},
			"instance_count":   schema.Int64Attribute{Optional: true, MarkdownDescription: "Number of instances. Default `1`."},
			"currency":         schema.StringAttribute{Computed: true, MarkdownDescription: "Currency of the estimate."},
			"hourly":           schema.Float64Attribute{Computed: true, MarkdownDescription: "Cost per hour."},
			"monthly":          schema.Float64Attribute{Computed: true, MarkdownDescription: "Cost per 730-hour month."},
		},
	}
}

func (d *costEstimateDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (d *costEstimateDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model costEstimateModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	count := int64(1)
	if !model.InstanceCount.IsNull() {
		count = model.InstanceCount.ValueInt64()
	}
	var out struct {
		Estimate struct {
			Currency     string  `json:"currency"`
			HourlyTotal  float64 `json:"hourlyTotal"`
			MonthlyTotal float64 `json:"monthlyTotal"`
		} `json:"costEstimate"`
	}
	err := d.api.Do(ctx, `query($input: CostEstimateInput!) { costEstimate(input: $input) { currency hourlyTotal monthlyTotal } }`,
		map[string]any{"input": map[string]any{"instances": []map[string]any{{
			"vcpu": model.InstanceVCPU.ValueFloat64(), "ramGb": model.InstanceRAMGB.ValueFloat64(),
			"diskGb": model.InstanceDiskGB.ValueFloat64(), "count": count,
		}}}}, &out)
	if err != nil {
		apiError(&resp.Diagnostics, "estimate the cost", err)
		return
	}
	model.Currency = types.StringValue(out.Estimate.Currency)
	model.Hourly = types.Float64Value(out.Estimate.HourlyTotal)
	model.Monthly = types.Float64Value(out.Estimate.MonthlyTotal)
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// ---- rso_queues ---------------------------------------------------------------

type queuesDataSource struct{ api *platform.Client }

type queuesModel struct {
	Available    types.Bool   `tfsdk:"available"`
	HTTPEndpoint types.String `tfsdk:"http_endpoint"`
	AMQPHost     types.String `tfsdk:"amqp_host"`
	AMQPPort     types.Int64  `tfsdk:"amqp_port"`
	Vhost        types.String `tfsdk:"vhost"`
}

func NewQueuesDataSource() datasource.DataSource { return &queuesDataSource{} }

func (d *queuesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_queues"
}

func (d *queuesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "How to reach the tenant's queues: the HTTP endpoint for publishing and receiving with a " +
			"console token, and the AMQP address for an `rso_queue_credential`.",
		Attributes: map[string]schema.Attribute{
			"available":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether queues are offered in the region."},
			"http_endpoint": schema.StringAttribute{Computed: true, MarkdownDescription: "Base URL of the HTTP API, for `<endpoint>/queues/<queue>/messages`."},
			"amqp_host":     schema.StringAttribute{Computed: true, MarkdownDescription: "Broker host name, reachable from inside the platform's cluster."},
			"amqp_port":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Broker port."},
			"vhost":         schema.StringAttribute{Computed: true, MarkdownDescription: "The tenant's virtual host."},
		},
	}
}

func (d *queuesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (d *queuesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	info, err := d.api.QueuesInfo(ctx)
	if err != nil {
		apiError(&resp.Diagnostics, "read the queue endpoints", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &queuesModel{
		Available:    types.BoolValue(info.Available),
		HTTPEndpoint: stringOrNull(info.HTTPEndpoint),
		AMQPHost:     stringOrNull(info.AMQPHost),
		AMQPPort:     types.Int64Value(int64(info.AMQPPort)),
		Vhost:        stringOrNull(info.Vhost),
	})...)
}

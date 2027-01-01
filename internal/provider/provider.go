// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

// Package provider implements the RSO Terraform provider.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type rsoProvider struct{ version string }

type providerModel struct {
	Endpoint             types.String `tfsdk:"endpoint"`
	TokenURL             types.String `tfsdk:"token_url"`
	ClientID             types.String `tfsdk:"client_id"`
	Tenant               types.String `tfsdk:"tenant"`
	Region               types.String `tfsdk:"region"`
	AccessToken          types.String `tfsdk:"access_token"`
	ServiceAccountName   types.String `tfsdk:"service_account_name"`
	ServiceAccountSecret types.String `tfsdk:"service_account_secret"`
}

// New returns the provider factory.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &rsoProvider{version: version} }
}

func (p *rsoProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "rso"
	resp.Version = p.version
}

func (p *rsoProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage resources in the [RSO cloud](https://console.cloud.rso.dev): virtual machines, " +
			"serverless apps, managed PostgreSQL, object storage, container registries and service accounts.\n\n" +
			"Authenticate with a **service account** created in the console (Service accounts). " +
			"Every argument can also come from the environment variable named in its description.\n\n" +
			"Everything except `rso_tenant` belongs to a tenant (an organisation) and needs `tenant`. " +
			"Without one the provider can only manage organisations.",
		Attributes: map[string]schema.Attribute{
			"tenant": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Tenant (organisation) id the resources belong to. `RSO_TENANT`. " +
					"Optional: without it the provider manages organisations (`rso_tenant`) only, and every other resource and data source fails with \"Missing tenant\". " +
					"It may be the `id` of an `rso_tenant` of the same configuration, in a provider alias; see the provider's documentation for what that implies.",
			},
			"service_account_name": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Service account name. `RSO_SERVICE_ACCOUNT_NAME`.",
			},
			"service_account_secret": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "Service account token, shown once when the account is created or rotated. `RSO_SERVICE_ACCOUNT_SECRET`.",
			},
			"access_token": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "A ready OAuth access token, instead of a service account. `RSO_ACCESS_TOKEN`.",
			},
			"region": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Region of the tenant to work in. Defaults to the platform's default region. `RSO_REGION`.",
			},
			"endpoint": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "GraphQL API endpoint. Defaults to `" + platform.DefaultEndpoint + "`. `RSO_API_URL`.",
			},
			"token_url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "OAuth2 token endpoint. Defaults to `" + platform.DefaultTokenURL + "`. `RSO_TOKEN_URL`.",
			},
			"client_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "OAuth2 client id. Defaults to the public client service accounts sign in through. `RSO_CLIENT_ID`.",
			},
		},
	}
}

func pick(value types.String, env, fallback string) string {
	if !value.IsNull() && !value.IsUnknown() && value.ValueString() != "" {
		return value.ValueString()
	}
	if v := os.Getenv(env); v != "" {
		return v
	}
	return fallback
}

func (p *rsoProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A tenant that is not known yet comes from an organisation this run has
	// still to create: the environment does not stand in for it.
	tenantUnknown := cfg.Tenant.IsUnknown()
	tenant := ""
	if !tenantUnknown {
		tenant = pick(cfg.Tenant, "RSO_TENANT", "")
	}
	token := pick(cfg.AccessToken, "RSO_ACCESS_TOKEN", "")
	account := pick(cfg.ServiceAccountName, "RSO_SERVICE_ACCOUNT_NAME", "")
	secret := pick(cfg.ServiceAccountSecret, "RSO_SERVICE_ACCOUNT_SECRET", "")
	if token == "" && (account == "" || secret == "") {
		resp.Diagnostics.AddError("Missing credentials",
			"Set service_account_name and service_account_secret (RSO_SERVICE_ACCOUNT_NAME / RSO_SERVICE_ACCOUNT_SECRET), or access_token (RSO_ACCESS_TOKEN).")
		return
	}
	opts := []platform.Option{
		platform.WithEndpoint(pick(cfg.Endpoint, "RSO_API_URL", platform.DefaultEndpoint)),
		platform.WithTokenURL(pick(cfg.TokenURL, "RSO_TOKEN_URL", platform.DefaultTokenURL)),
		platform.WithClientID(pick(cfg.ClientID, "RSO_CLIENT_ID", platform.DefaultClientID)),
		platform.WithUserAgent("terraform-provider-rso/" + p.version),
	}
	if region := pick(cfg.Region, "RSO_REGION", ""); region != "" {
		opts = append(opts, platform.WithRegion(region))
	}
	if token != "" {
		opts = append(opts, platform.WithAccessToken(token))
	}
	if account != "" && secret != "" {
		opts = append(opts, platform.WithServiceAccount(account, secret))
	}
	data, err := newProviderData(opts, tenant, tenantUnknown)
	if err != nil {
		resp.Diagnostics.AddError("Invalid provider configuration", err.Error())
		return
	}
	resp.ResourceData = data
	resp.DataSourceData = data
}

func (p *rsoProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewDockerRegistryResource,
		NewAppResource,
		NewPostgresClusterResource,
		NewInstanceResource,
		NewServiceAccountResource,
		NewBucketResource,
		NewBucketKeyResource,
		NewExternalServiceResource,
		NewIngressRouteResource,
		NewSecretResource,
		NewPostgresDatabaseResource,
		NewSSHKeyResource,
		NewQueueResource,
		NewTopicResource,
		NewTopicSubscriptionResource,
		NewQueueCredentialResource,
		NewQueueWebhookResource,
		NewScheduledMessageResource,
		NewScheduledJobResource,
		NewBucketNotificationResource,
		NewResourceLabelsResource,
		NewIAMRoleResource,
		NewDNSRecordResource,
		NewDomainResource,
		NewDomainVerificationResource,
		NewDNSZoneResource,
		NewExposedHostResource,
		NewMiddlewareResource,
		NewVolumeResource,
		NewTenantResource,
		NewAIAPIKeyResource,
		NewKubernetesClusterResource,
		NewWorkerResource,
		NewCacheResource,
		NewInstanceFirewallResource,
		NewInstanceBackupScheduleResource,
		NewInstanceVolumeResource,
		NewMetricAlertRuleResource,
		NewMetricAlertChannelResource,
		NewAIModelTokenLimitResource,
		NewBucketAccessResource,
		NewPostgresPoolerResource,
		NewMarketplaceInstanceResource,
	}
}

func (p *rsoProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewInstanceTemplatesDataSource,
		NewQuotaDataSource,
		NewCostEstimateDataSource,
		NewSSHKeyDataSource,
		NewQueuesDataSource,
		NewDNSZonesDataSource,
		NewAIModelsDataSource,
		NewKubernetesKubeconfigDataSource,
	}
}

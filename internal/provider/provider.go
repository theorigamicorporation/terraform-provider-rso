// Package provider implements the RSO Terraform provider.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/client"
)

type rsoProvider struct{ version string }

type providerModel struct {
	Endpoint             types.String `tfsdk:"endpoint"`
	TokenURL             types.String `tfsdk:"token_url"`
	ClientID             types.String `tfsdk:"client_id"`
	Tenant               types.String `tfsdk:"tenant"`
	Region               types.String `tfsdk:"region"`
	Cluster              types.String `tfsdk:"cluster"`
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
			"Every argument can also come from the environment variable named in its description.",
		Attributes: map[string]schema.Attribute{
			"tenant": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Tenant (organisation) id the resources belong to. `RSO_TENANT`.",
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
				MarkdownDescription: "Region. Defaults to `" + client.DefaultRegion + "`. `RSO_REGION`.",
			},
			"cluster": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Kubernetes cluster of the region, used by apps and PostgreSQL. Defaults to `" + client.DefaultCluster + "`. `RSO_CLUSTER`.",
			},
			"endpoint": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "GraphQL API endpoint. Defaults to `" + client.DefaultEndpoint + "`. `RSO_API_URL`.",
			},
			"token_url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "OAuth2 token endpoint. `RSO_TOKEN_URL`.",
			},
			"client_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "OAuth2 client id. `RSO_CLIENT_ID`.",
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
	c := client.Config{
		Endpoint:             pick(cfg.Endpoint, "RSO_API_URL", client.DefaultEndpoint),
		TokenURL:             pick(cfg.TokenURL, "RSO_TOKEN_URL", client.DefaultTokenURL),
		ClientID:             pick(cfg.ClientID, "RSO_CLIENT_ID", client.DefaultClientID),
		Tenant:               pick(cfg.Tenant, "RSO_TENANT", ""),
		Region:               pick(cfg.Region, "RSO_REGION", client.DefaultRegion),
		Cluster:              pick(cfg.Cluster, "RSO_CLUSTER", client.DefaultCluster),
		AccessToken:          pick(cfg.AccessToken, "RSO_ACCESS_TOKEN", ""),
		ServiceAccountName:   pick(cfg.ServiceAccountName, "RSO_SERVICE_ACCOUNT_NAME", ""),
		ServiceAccountSecret: pick(cfg.ServiceAccountSecret, "RSO_SERVICE_ACCOUNT_SECRET", ""),
		UserAgent:            "terraform-provider-rso/" + p.version,
	}
	if c.Tenant == "" {
		resp.Diagnostics.AddAttributeError(path.Root("tenant"), "Missing tenant",
			"Set the provider's tenant argument or the RSO_TENANT environment variable.")
	}
	if c.AccessToken == "" && (c.ServiceAccountName == "" || c.ServiceAccountSecret == "") {
		resp.Diagnostics.AddError("Missing credentials",
			"Set service_account_name and service_account_secret (RSO_SERVICE_ACCOUNT_NAME / RSO_SERVICE_ACCOUNT_SECRET), or access_token (RSO_ACCESS_TOKEN).")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	api := client.New(c)
	resp.ResourceData = api
	resp.DataSourceData = api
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
	}
}

func (p *rsoProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewInstanceTemplatesDataSource,
		NewQuotaDataSource,
		NewCostEstimateDataSource,
		NewSSHKeyDataSource,
	}
}

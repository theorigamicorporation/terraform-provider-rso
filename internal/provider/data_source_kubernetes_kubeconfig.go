// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

type kubernetesKubeconfigDataSource struct{ api *platform.Client }

type kubernetesKubeconfigModel struct {
	Cluster    types.String `tfsdk:"cluster"`
	Kind       types.String `tfsdk:"kind"`
	Kubeconfig types.String `tfsdk:"kubeconfig"`
}

func NewKubernetesKubeconfigDataSource() datasource.DataSource {
	return &kubernetesKubeconfigDataSource{}
}

func (d *kubernetesKubeconfigDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_kubeconfig"
}

func (d *kubernetesKubeconfigDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A kubeconfig for a managed Kubernetes cluster. The cluster's API is reachable only from the tenant's private network.\n\n" +
			"Every read asks the platform for a new kubeconfig, and the platform records that in its audit log: each plan and each apply is an entry.",
		Attributes: map[string]schema.Attribute{
			"cluster": schema.StringAttribute{Required: true, MarkdownDescription: "Name of the cluster, `rso_kubernetes_cluster.<name>.name`. It must be ready."},
			"kind": schema.StringAttribute{Optional: true, MarkdownDescription: "`EXEC` (the default) holds no secret: kubectl signs in with the `rso` command line tool, which has to be installed and signed in. " +
				"`SESSION` holds a token that acts as the provider's account and ends within the hour. The token is written to the Terraform state: whoever reads the state can use it until then."},
			"kubeconfig": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "The kubeconfig, in YAML."},
		},
	}
}

func (d *kubernetesKubeconfigDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (d *kubernetesKubeconfigDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var cfg kubernetesKubeconfigModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	checkOneOf(&resp.Diagnostics, path.Root("kind"), cfg.Kind, platform.KubeconfigExec, platform.KubeconfigSession)
}

func (d *kubernetesKubeconfigDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg kubernetesKubeconfigModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	kind := platform.KubeconfigExec
	if !cfg.Kind.IsNull() {
		kind = cfg.Kind.ValueString()
	}
	kubeconfig, err := d.api.Kubeconfig(ctx, cfg.Cluster.ValueString(), kind)
	if err != nil {
		apiError(&resp.Diagnostics, "get a kubeconfig", err)
		return
	}
	cfg.Kubeconfig = types.StringValue(kubeconfig)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

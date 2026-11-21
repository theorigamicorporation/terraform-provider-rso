# Terraform provider for the RSO cloud

Manage [RSO cloud](https://console.cloud.rso.dev) resources with Terraform: virtual machines,
serverless apps, managed PostgreSQL, object storage, container registries and service accounts.

```hcl
terraform {
  required_providers {
    rso = { source = "theorigamicorporation/rso" }
  }
}

provider "rso" {} # RSO_TENANT, RSO_SERVICE_ACCOUNT_NAME, RSO_SERVICE_ACCOUNT_SECRET

resource "rso_app" "hello" {
  name  = "hello"
  image = "ghcr.io/knative/helloworld-go:latest"
}
```

## Authentication

Create a **service account** in the console (Service accounts) and export:

| Variable | Meaning |
| --- | --- |
| `RSO_TENANT` | tenant (organisation) id |
| `RSO_SERVICE_ACCOUNT_NAME` | service account name |
| `RSO_SERVICE_ACCOUNT_SECRET` | the token shown when the account was created or rotated |

Optional: `RSO_REGION`, `RSO_CLUSTER`, `RSO_API_URL`, `RSO_TOKEN_URL`, `RSO_CLIENT_ID`, or a ready
`RSO_ACCESS_TOKEN` instead of a service account. Each has a provider argument of the same name.

## What it manages

| Resource | |
| --- | --- |
| `rso_instance` | virtual machine from an OS template; grow CPU, memory and root disk in place |
| `rso_app` | serverless container app (scale to zero, HTTPS URL) |
| `rso_postgres_cluster` | managed PostgreSQL, primary plus replicas |
| `rso_postgres_database` | additional database in a cluster; owner and reclaim policy change in place |
| `rso_bucket` | S3-compatible object storage bucket |
| `rso_bucket_key` | S3 access key for the tenant's buckets |
| `rso_docker_registry` | private container registry |
| `rso_service_account` | machine identity for CI |
| `rso_external_service` | backend address and ports at the public edge |
| `rso_ingress_route` | public HTTP(S) route to an external service, with a certificate |
| `rso_secret` | secret in the tenant's namespace; content changes in place |
| `rso_ssh_key` | SSH public key in the tenant's key store, installed on instances with `rso_instance.ssh_key_ids`; also a data source by name |

| Data source | |
| --- | --- |
| `rso_instance_templates` | OS templates to clone from |
| `rso_quota` | usage against the tenant's quotas |
| `rso_cost_estimate` | what a configuration would cost |

Reference: [`docs/`](docs/index.md). Runnable examples: [`examples/`](examples).

**Platform compatibility.** `rso_secret` and `rso_postgres_database` update and delete through
`updateSecret`, `deleteSecret`, `updatePostgresDatabase` and `deletePostgresDatabase`, which the
platform gained in console-graphql #214 (the gateway release after v0.1.63). Against an older
gateway, creating them works and changing or destroying them fails with an unknown-field error.
`rso_ssh_key` and `rso_instance.ssh_key_ids` need the gateway release that carries the SSH key store.

## Development

```bash
go test ./... -count=1        # applies and destroys every example against an in-memory API
go install .                  # then point a dev override at $GOPATH/bin
go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@v0.21.0 generate --provider-name rso
```

The files under `examples/*/main.tf` are the acceptance-test configurations
(`internal/provider/examples_test.go`), so an example that stops applying fails CI. To run the same
suite against the real API, export the three credentials above and `RSO_ACC_LIVE=1`; it creates and
destroys real, billable resources named `tf-example-*`.

Requests that exceed a tenant quota fail at apply with the API's `QUOTA_EXCEEDED` message; check
`data.rso_quota` first.

## Releasing

Tag `vX.Y.Z`; the release workflow builds and signs with GoReleaser (needs `GPG_PRIVATE_KEY` and
`GPG_PASSPHRASE` repository secrets) in the layout the Terraform Registry expects.

## License

MIT. Use, modify and redistribute it however you like; see [LICENSE](LICENSE).

## `rso`: signing in to a Kubernetes cluster

`cmd/rso` is a small helper that kubectl runs to get a credential for one of
your Kubernetes clusters. A cluster's kubeconfig (console: *Download
kubeconfig (signs in on demand)*, or `rso kubernetes kubeconfig`) holds no
secret; it runs

```
rso kubernetes token --cluster=<name> --tenant=<tenant>
```

which signs in to the platform and asks for a token for that cluster. The
token lasts 15 minutes by default (at most an hour) and carries the rights
the signed-in account has in the tenant at that moment. Nothing long-lived is
ever stored on your machine.

```
go install github.com/theorigamicorporation/terraform-provider-rso/cmd/rso@latest

export RSO_SERVICE_ACCOUNT_NAME=...      # or RSO_ACCESS_TOKEN=<token of your own account>
export RSO_SERVICE_ACCOUNT_SECRET=...
rso kubernetes kubeconfig --cluster=prod --tenant=<tenant> > prod.kubeconfig
KUBECONFIG=prod.kubeconfig kubectl get nodes
```

Credentials are read from the same variables as the provider. A token that is
still good for a minute is reused from a private cache
(`$RSO_CACHE_DIR`, default the user cache directory; `RSO_NO_CACHE=1` turns it
off). Needs a gateway with tenant Kubernetes clusters (console-graphql #225).

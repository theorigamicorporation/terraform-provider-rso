<div align="center">

<a href="https://rso.dev">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/rso-dev-lockup-on-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/rso-dev-lockup-on-light.svg">
    <img src="assets/rso-dev-lockup-on-light.svg" alt="RSO - Real Simple Operations" width="280">
  </picture>
</a>

# RSO Cloud provider for Terraform and OpenTofu

**Manage RSO Cloud resources as code: instances, apps, scheduled jobs, PostgreSQL, object storage, queues and access.**

<p>
<a href="https://github.com/theorigamicorporation/terraform-provider-rso/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/theorigamicorporation/terraform-provider-rso/ci.yml?style=flat-square&branch=main&label=CI"></a>
<a href="https://github.com/theorigamicorporation/terraform-provider-rso/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/theorigamicorporation/terraform-provider-rso?style=flat-square&sort=semver"></a>
<a href="https://registry.terraform.io/providers/theorigamicorporation/rso/latest"><img alt="Terraform Registry" src="https://img.shields.io/badge/Terraform-Registry-7B42BC?style=flat-square&logo=terraform&logoColor=white"></a>
<a href="https://search.opentofu.org/provider/theorigamicorporation/rso/latest"><img alt="OpenTofu Registry" src="https://img.shields.io/badge/OpenTofu-Registry-FFDA18?style=flat-square&logo=opentofu&logoColor=black"></a>
<a href="LICENSE"><img alt="License: proprietary" src="https://img.shields.io/badge/license-proprietary-lightgrey?style=flat-square"></a>
<a href="go.mod"><img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/theorigamicorporation/terraform-provider-rso?style=flat-square&logo=go&logoColor=white"></a>
<a href=".golangci.yml"><img alt="golangci-lint" src="https://img.shields.io/badge/linted%20with-golangci--lint-00ADD8?style=flat-square&logo=go&logoColor=white"></a>
<a href="CONTRIBUTING.md"><img alt="PRs welcome" src="https://img.shields.io/badge/PRs-welcome-brightgreen?style=flat-square"></a>
</p>

</div>

## Contents

- [Features](#features)
- [Install](#install)
- [Quick start](#quick-start)
- [Authentication](#authentication)
- [Resources and data sources](#resources-and-data-sources)
- [Compatibility](#compatibility)
- [Limitations](#limitations)
- [Things worth knowing](#things-worth-knowing)
- [FAQ](#faq)
- [Development](#development)
- [Support](#support)
- [Contributing and security](#contributing-and-security)
- [License](#license)

## Features

- **One provider for the platform.** Virtual machines, serverless apps, scheduled jobs, managed
  PostgreSQL, S3-compatible object storage, queues and topics, container registries, public
  ingress, secrets, SSH keys and access management.
- **Ready when apply returns.** Background work on the platform (cloning an instance, creating a
  queue) is waited for.
- **No infrastructure names.** A configuration says what it wants; the platform decides where it
  runs.
- **Terraform and OpenTofu.** The same release serves both registries.
- **Examples that are tested.** Every configuration under [`examples/`](examples) is applied and
  destroyed by the test suite.

## Install

```hcl
terraform {
  required_providers {
    rso = {
      source = "theorigamicorporation/rso"
    }
  }
}
```

| Tool | Source address |
| --- | --- |
| Terraform | `registry.terraform.io/theorigamicorporation/rso` |
| OpenTofu | `registry.opentofu.org/theorigamicorporation/rso` |

## Quick start

```hcl
provider "rso" {} # RSO_TENANT, RSO_SERVICE_ACCOUNT_NAME, RSO_SERVICE_ACCOUNT_SECRET

# A serverless app with an HTTPS URL.
resource "rso_app" "hello" {
  name  = "hello"
  image = "docker.io/nginxinc/nginx-unprivileged:stable"
}

# A queue fed by a topic, and a job that runs every night.
resource "rso_queue" "orders" {
  name = "orders"
}

resource "rso_topic" "events" {
  name = "events"
}

resource "rso_topic_subscription" "orders" {
  topic  = rso_topic.events.name
  queue  = rso_queue.orders.name
  filter = "order.*"
}

resource "rso_scheduled_job" "report" {
  name      = "nightly-report"
  image     = "ghcr.io/example/report:1.0"
  schedule  = "30 2 * * *"
  cpu       = 0.25
  memory_mb = 256
}

output "url" {
  value = rso_app.hello.url
}
```

More, each one runnable: [`examples/`](examples). Reference for every argument:
[`docs/`](docs/index.md).

## Authentication

Create a **service account** in the console (Service accounts), give it the access the
configuration needs, and export:

| Variable | Meaning |
| --- | --- |
| `RSO_TENANT` | tenant (organisation) id |
| `RSO_SERVICE_ACCOUNT_NAME` | service account name |
| `RSO_SERVICE_ACCOUNT_SECRET` | the token shown when the account was created or rotated |

`RSO_TENANT` can be left out by a configuration that only manages organisations (`rso_tenant`);
everything else needs it.

Optional: `RSO_REGION`, `RSO_API_URL`, `RSO_TOKEN_URL`, `RSO_CLIENT_ID`, or a ready
`RSO_ACCESS_TOKEN` instead of a service account. Each has a provider argument of the same name.

## Resources and data sources

| Compute | |
| --- | --- |
| `rso_instance` | virtual machine from an OS template; grow CPU, memory and root disk in place |
| `rso_app` | serverless container app (scale to zero, HTTPS URL) |
| `rso_kubernetes_cluster` | managed Kubernetes cluster: control plane and pools of nodes, fixed or autoscaled; its kubeconfig is a data source |
| `rso_instance_volume` | additional disk of an instance; grows, detaches and moves with its data |
| `rso_instance_firewall` | firewall of an instance: policies and ordered rules |
| `rso_instance_backup_schedule` | backs an instance up on a cron schedule and keeps the newest |
| `rso_scheduled_job` | container that runs on a cron schedule |
| `rso_worker` | container that runs all the time and serves no requests, such as a queue consumer |
| `rso_ssh_key` | SSH public key installed on instances; also a data source by name |

| Data | |
| --- | --- |
| `rso_postgres_cluster` | managed PostgreSQL, primary plus replicas |
| `rso_postgres_database` | additional database in a cluster |
| `rso_postgres_pooler` | connection pooler in front of a cluster |
| `rso_cache` | managed Valkey cache, with or without its data kept on a disk |
| `rso_bucket` | S3-compatible object storage bucket, with versioning, lifecycle and CORS rules, public read and object lock |
| `rso_bucket_key` | S3 access key for the tenant's buckets, or for some of them |
| `rso_bucket_access` | lets an app, worker or scheduled job use buckets without a key |
| `rso_bucket_notification` | message to a queue or topic when objects are created or removed |
| `rso_docker_registry` | private container registry |
| `rso_secret` | secret for the tenant's workloads |
| `rso_volume` | block volume that keeps data across restarts |

| Messaging | |
| --- | --- |
| `rso_queue` | durable message queue |
| `rso_topic` | topic that fans messages out to subscriptions |
| `rso_topic_subscription` | delivers a topic's messages into a queue, with a filter |
| `rso_queue_webhook` | pushes a topic's or a queue's messages to a URL, signed, with retries |
| `rso_scheduled_message` | publishes a message on a cron schedule |
| `rso_queue_credential` | AMQP login for workloads inside the platform |

| Networking | |
| --- | --- |
| `rso_external_service` | backend address and ports at the public edge |
| `rso_ingress_route` | public HTTP(S) route to an external service, with a certificate |
| `rso_middleware` | password, redirect, path rewrite, allow list, rate limit, headers or compression in front of an ingress route |
| `rso_dns_record` | DNS record in a zone of the tenant |
| `rso_domain` | domain of your own, with the TXT record that proves it |
| `rso_domain_verification` | waits until the platform has seen that TXT record |
| `rso_dns_zone` | DNS zone for a verified domain, on the platform's name servers |
| `rso_exposed_host` | public host name routed to an address in the tenant's network, with a certificate |

| Access | |
| --- | --- |
| `rso_tenant` | an organisation; the one resource that needs no tenant in the provider |
| `rso_service_account` | machine identity for CI |
| `rso_iam_role` | custom role: a named bundle of permissions |
| `rso_resource_labels` | labels on an object, which access can be scoped to |

| Monitoring | |
| --- | --- |
| `rso_metric_alert_rule` | fires when a metric of an app, instance, database or volume stays above a threshold |
| `rso_metric_alert_channel` | webhook or email that alert rules are announced to |

| AI | |
| --- | --- |
| `rso_ai_api_key` | static key for the inference API, optionally limited to some models and to tokens a month, and with an expiry |
| `rso_ai_model_token_limit` | tokens a month the tenant may use of one model |

| Marketplace | |
| --- | --- |
| `rso_marketplace_instance` | app of the marketplace, run and updated by the platform |

| Data source | |
| --- | --- |
| `rso_instance_templates` | OS templates to clone from |
| `rso_quota` | usage against the tenant's quotas |
| `rso_cost_estimate` | what a configuration would cost |
| `rso_queues` | endpoints for publishing and consuming |
| `rso_ssh_key` | an SSH key by name |
| `rso_dns_zones` | DNS zones the tenant can manage records in |
| `rso_ai_models` | models for inference, with the ones the platform provides marked |

## Compatibility

| Tool | Versions tested in CI |
| --- | --- |
| Terraform | 1.13, 1.15 and the version in [`.tool-versions`](.tool-versions) |
| OpenTofu | 1.11, 1.12 and the version in [`.tool-versions`](.tool-versions) |

The provider uses plugin protocol 6, so Terraform 1.0 or OpenTofu 1.6 is the
oldest that can load it; versions older than the ones above are not tested.
Releases are built for Linux, Windows, macOS and FreeBSD on amd64 and arm64,
for Linux, Windows and FreeBSD on 386, and for Linux and FreeBSD on arm.

## Limitations

- `rso_service_account`, `rso_bucket_key`, `rso_queue_credential`,
  `rso_ai_api_key` and `rso_secret` cannot be imported, because the platform
  shows their secrets only once.
- `rso_app` reads back only the name, image, URL and the variables from secrets
  (`secret_env`). For other variables set in the console it warns, by name, when an apply
  would remove them. Changes to its other variables, port, requests, limits or scale
  made outside Terraform do not show up as drift, and an import takes those
  values from the configuration.
- `rso_postgres_cluster` does not read back CPU and memory requests and
  limits, with the same effect.
- `rso_queue_webhook` does not read back its signing secret or headers.
- Bucket notifications announce changes from a few seconds after they are
  created. Objects that already exist are not announced.
- The size of a Kubernetes cluster's control plane and of a pool's nodes cannot change in place.
  Another control plane is a new cluster; a pool gets a sibling with another name.
- `rso_worker` does not wait until its replicas run, and does not restart them when a secret they
  read changes.
- An instance's disk can only grow, and moves only to an instance on the same host.

## Things worth knowing

- **Secrets live in the state.** Service account tokens, bucket keys, queue credentials, inference API keys and the
  content of `rso_secret` are shown once by the platform and kept in the state. Protect it.
- **Destroying a cluster or a disk deletes its data.** `rso_kubernetes_cluster` takes everything on
  the cluster with it, and so does a change that needs a new cluster (`name`, `control_plane`).
  `rso_instance_volume` deletes the disk unless `keep_on_destroy` is set. Use
  `lifecycle { prevent_destroy = true }` for what must not go.
- **A cache is not a database.** A change of `rso_cache`'s memory or eviction policy restarts it,
  which empties it unless it is `persistent`; the plan warns. Another name, version, persistence or
  disk is a new cache without the data. Its password is not in the state: refer to `secret_name`
  and `url_key` from an app's `secret_env`, a worker or a scheduled job.
- **Destroying an instance's firewall opens the instance**: `rso_instance_firewall` turns the
  firewall off and deletes its rules.
- **Quotas.** A request that exceeds a tenant quota fails at apply with the platform's
  `QUOTA_EXCEEDED` message; `data.rso_quota` shows the headroom first.
- **Queues over HTTP.** Receiving over the HTTP API acknowledges a message when it is handed
  out. Use `rso_queue_webhook` or AMQP when a message must survive a crashed consumer.
- **Domains of your own** take two resources: `rso_domain` names a TXT record, and
  `rso_domain_verification` waits until the platform has seen it. Create the record in the same
  configuration, with the provider of the DNS service the domain uses, name it in the
  verification's `depends_on`, and one apply does it all. See [`examples/domain`](examples/domain)
  and [`examples/dns-zone`](examples/dns-zone).
- **TTL of DNS records.** `rso_dns_record.ttl` is for zones of your own (`rso_dns_zone`); a zone
  the platform offers refuses one. Left out, the platform's default applies and the attribute is
  null. The platform cannot change the TTL of a record, so a new value replaces the record, and the
  records of one name and type share one TTL.
- **Features that are switched off.** Domains, DNS zones, published hosts, workers and caches
  are not enabled on every platform. Where one is off, plan or apply fails with "Feature not enabled on this
  platform" and changes nothing.
- **Organisations.** `rso_tenant` creates an organisation and waits until it is set up. Resources
  inside it take a provider alias whose `tenant` is the organisation's `id`; one apply creates
  both. Sign in with a service account for this: a ready access token was issued before the
  organisation existed and cannot act in it. Nothing can be read under the alias before the
  organisation exists (a data source there fails the first plan), a new name or region is a new
  organisation, and destroy is refused while the organisation holds anything; the platform never
  deletes resources for you. Deleting organisations is off on a platform unless its operator
  enables it. See [`examples/tenant`](examples/tenant) and the
  [provider documentation](docs/index.md#tenants).

## FAQ

<details>
<summary><b>Can I try it without an RSO account?</b></summary>

Yes. `just fake-server` runs the in-memory API the acceptance tests use and
prints the variables to point the provider at it. Run `just install`, set up
the `dev_overrides` it prints, and run `terraform plan` or `tofu plan` in any
directory under `examples/`.

</details>

<details>
<summary><b>Can I adopt resources created in the console?</b></summary>

Yes, for 33 of the 38 resources. Each docs page shows the import ID, usually
the name. Use `terraform import`, `tofu import` or an `import` block, then run
a plan to see what differs from your configuration.

</details>

<details>
<summary><b>Where do secrets end up?</b></summary>

The service account secret and the access token are only sent to the sign-in
service and the API over HTTPS, and they are never logged, even with
`TF_LOG=DEBUG`. Secrets the platform creates for you, such as a new service
account's token or a bucket key, are kept in the state and marked sensitive.

</details>

<details>
<summary><b>What happens if an apply fails halfway?</b></summary>

Resources that were created before the failure stay in the state. Fix the
cause and apply again; Terraform picks up where it stopped.

</details>

<details>
<summary><b>Do I need to name a cluster, node or region?</b></summary>

No. Resources go to the platform's default region unless you set `region`,
and the platform picks the cluster and the node.

</details>

## Development

The toolchain is pinned in [`.tool-versions`](.tool-versions); [`just`](https://just.systems)
runs everything CI runs.

```sh
just                 # list the recipes
just test            # unit tests
just testacc         # acceptance tests against an in-memory API, with Terraform and OpenTofu
just lint            # golangci-lint
just docs            # regenerate docs/ from the schema, templates/ and examples/
just install         # build and print the dev_overrides snippet
just fake-server     # run the in-memory API to try the examples without an account
```

The provider is a thin layer over the Go SDK,
[`rsodev-go`](https://github.com/theorigamicorporation/rsodev-go) (`platform` package), which
owns sign-in, transport and the typed operations. The acceptance tests apply the configurations
under `examples/` against `internal/fakerso`; `just testacc-real` runs the same tests against
the real platform and creates billable resources named `tf-example-*`. See
[CONTRIBUTING.md](CONTRIBUTING.md).

## Support

Report bugs and ask for resources in the
[issue tracker](https://github.com/theorigamicorporation/terraform-provider-rso/issues),
with the provider version and a minimal configuration. For anything else,
write to support@rso.dev.

## Contributing and security

Issues and pull requests are welcome; start with [CONTRIBUTING.md](CONTRIBUTING.md). Report
security problems privately, as described in [SECURITY.md](SECURITY.md).

## License

Proprietary. Copyright (c) 2026 The Origami Corporation. All rights reserved. See [LICENSE](LICENSE).

<div align="center">
<br>
<a href="https://rso.dev">RSO - Real Simple Operations</a>. Complex tech. Real simple operations.
<br>
<sub>Part of The Origami Corporation Ltd.</sub>
</div>

<div align="center">

<a href="https://rso.dev">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/rso-dev-lockup-on-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/rso-dev-lockup-on-light.svg">
    <img src="assets/rso-dev-lockup-on-light.svg" alt="RSO - Real Simple Operations" width="280">
  </picture>
</a>

# RSO cloud provider for Terraform and OpenTofu

Manage RSO cloud resources as code: instances, apps, scheduled jobs, PostgreSQL, object storage, queues, ingress and access.

<p>
<a href="https://github.com/theorigamicorporation/terraform-provider-rso/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/theorigamicorporation/terraform-provider-rso/ci.yml?style=flat-square&branch=main&label=CI"></a>
<a href="https://github.com/theorigamicorporation/terraform-provider-rso/actions/workflows/ci.yml"><img alt="Coverage" src="https://img.shields.io/endpoint?style=flat-square&url=https%3A%2F%2Fraw.githubusercontent.com%2Ftheorigamicorporation%2Fterraform-provider-rso%2Fbadges%2Fcoverage.json"></a>
<a href="https://github.com/theorigamicorporation/terraform-provider-rso/actions/workflows/codeql.yml"><img alt="CodeQL" src="https://img.shields.io/github/actions/workflow/status/theorigamicorporation/terraform-provider-rso/codeql.yml?style=flat-square&branch=main&label=CodeQL"></a>
<a href="https://scorecard.dev/viewer/?uri=github.com/theorigamicorporation/terraform-provider-rso"><img alt="OpenSSF Scorecard" src="https://img.shields.io/ossf-scorecard/github.com/theorigamicorporation/terraform-provider-rso?style=flat-square&label=OpenSSF%20Scorecard"></a>
<a href="https://goreportcard.com/report/github.com/theorigamicorporation/terraform-provider-rso"><img alt="Go Report Card" src="https://goreportcard.com/badge/github.com/theorigamicorporation/terraform-provider-rso?style=flat-square"></a>
</p>
<p>
<a href="https://github.com/theorigamicorporation/terraform-provider-rso/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/theorigamicorporation/terraform-provider-rso?style=flat-square&sort=semver"></a>
<a href="https://registry.terraform.io/providers/theorigamicorporation/rso/latest"><img alt="Terraform Registry" src="https://img.shields.io/badge/Terraform-Registry-7B42BC?style=flat-square&logo=terraform&logoColor=white"></a>
<a href="https://search.opentofu.org/provider/theorigamicorporation/rso/latest"><img alt="OpenTofu Registry" src="https://img.shields.io/badge/OpenTofu-Registry-FFDA18?style=flat-square&logo=opentofu&logoColor=black"></a>
<a href="LICENSE"><img alt="License: proprietary" src="https://img.shields.io/badge/license-proprietary-lightgrey?style=flat-square"></a>
</p>

</div>

## Contents

- [Features](#features)
- [Install](#install)
- [Quick start](#quick-start)
- [Resources and data sources](#resources-and-data-sources)
- [Authentication](#authentication)
- [Compatibility](#compatibility)
- [Limitations](#limitations)
- [Things worth knowing](#things-worth-knowing)
- [FAQ](#faq)
- [Development](#development)
- [Support](#support)
- [Contributing and security](#contributing-and-security)
- [License](#license)

## Features

- One provider covers the platform: virtual machines, serverless apps,
  scheduled jobs, managed PostgreSQL, S3-compatible object storage, queues and
  topics, container registries, public ingress, secrets, SSH keys and access
  management.
- Work the platform does in the background, such as cloning an instance or
  creating a queue, is waited for, so a resource is ready when apply returns.
- A configuration says what it wants and the platform decides where it runs.
  There are no cluster or node names to fill in.
- `rso_quota` and `rso_cost_estimate` show the headroom and the price before
  you create anything.
- 18 of the 22 resources can be imported, with `terraform import`,
  `tofu import` or `import` blocks.
- The runnable configurations under [`examples/`](examples) are the
  acceptance test configurations, so an example that stops applying fails the
  build.
- One binary serves Terraform and OpenTofu, and CI tests it against several
  versions of each.

## Install

<table>
<tr><th>Terraform</th><th>OpenTofu</th></tr>
<tr>
<td>

```hcl
terraform {
  required_providers {
    rso = {
      source  = "theorigamicorporation/rso"
      version = "~> 0.1"
    }
  }
}
```

```sh
terraform init
```

</td>
<td>

```hcl
terraform {
  required_providers {
    rso = {
      source  = "theorigamicorporation/rso"
      version = "~> 0.1"
    }
  }
}
```

```sh
tofu init
```

</td>
</tr>
</table>

The block is identical. Terraform resolves the address against
`registry.terraform.io`, OpenTofu against `registry.opentofu.org`, and both
download the same signed release.

## Quick start

A serverless app with an HTTPS URL:

```hcl
provider "rso" {} # RSO_TENANT, RSO_SERVICE_ACCOUNT_NAME, RSO_SERVICE_ACCOUNT_SECRET

resource "rso_app" "hello" {
  name  = "hello"
  image = "ghcr.io/knative/helloworld-go:latest"
}

output "url" {
  value = rso_app.hello.url
}
```

Run `terraform plan` or `tofu plan` to see what will be created, then apply.

<details>
<summary><b>A queue fed by a topic, and a nightly job</b></summary>

```hcl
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
```

</details>

<details>
<summary><b>A virtual machine with your SSH key</b></summary>

```hcl
data "rso_instance_templates" "all" {}

resource "rso_instance" "vm" {
  name           = "web-1"
  template       = data.rso_instance_templates.all.by_name["ubuntu-26.04"]
  cpus           = 1
  memory_mb      = 1024
  root_disk_gb   = 20
  ssh_public_key = file("~/.ssh/id_ed25519.pub")
}
```

</details>

<details>
<summary><b>PostgreSQL and an S3 bucket</b></summary>

```hcl
resource "rso_postgres_cluster" "db" {
  name         = "db"
  storage_size = "5Gi"
}

resource "rso_postgres_database" "reports" {
  cluster = rso_postgres_cluster.db.name
  name    = "reports"
  owner   = "app"
}

resource "rso_bucket" "assets" {
  name = "assets"
}

resource "rso_bucket_key" "ci" {
  name = "ci"
}
```

</details>

Each directory under [`examples/`](examples) is a runnable configuration.
Every resource and data source has its own example under
[`examples/resources`](examples/resources) and
[`examples/data-sources`](examples/data-sources), and a page under
[`docs/`](docs/index.md).

## Resources and data sources

| Compute | Manages |
|---------|---------|
| [`rso_instance`](docs/resources/instance.md) | a virtual machine from an OS template; CPU, memory and root disk grow in place |
| [`rso_app`](docs/resources/app.md) | a serverless container app that scales to zero, with an HTTPS URL |
| [`rso_scheduled_job`](docs/resources/scheduled_job.md) | a container that runs on a cron schedule |
| [`rso_ssh_key`](docs/resources/ssh_key.md) | an SSH public key installed on instances |

| Data | Manages |
|------|---------|
| [`rso_postgres_cluster`](docs/resources/postgres_cluster.md) | managed PostgreSQL, a primary plus replicas |
| [`rso_postgres_database`](docs/resources/postgres_database.md) | an additional database in a cluster |
| [`rso_bucket`](docs/resources/bucket.md) | an S3-compatible object storage bucket |
| [`rso_bucket_key`](docs/resources/bucket_key.md) | an S3 access key for the tenant's buckets |
| [`rso_bucket_notification`](docs/resources/bucket_notification.md) | a message to a queue or topic when objects are created or removed |
| [`rso_docker_registry`](docs/resources/docker_registry.md) | a private container registry |
| [`rso_secret`](docs/resources/secret.md) | a secret for the tenant's workloads |

| Messaging | Manages |
|-----------|---------|
| [`rso_queue`](docs/resources/queue.md) | a durable message queue |
| [`rso_topic`](docs/resources/topic.md) | a topic that fans messages out to subscriptions |
| [`rso_topic_subscription`](docs/resources/topic_subscription.md) | delivery of a topic's messages into a queue, with a filter |
| [`rso_queue_webhook`](docs/resources/queue_webhook.md) | signed pushes of a topic's or queue's messages to a URL, with retries |
| [`rso_scheduled_message`](docs/resources/scheduled_message.md) | a message published on a cron schedule |
| [`rso_queue_credential`](docs/resources/queue_credential.md) | an AMQP login for workloads inside the platform |

| Networking | Manages |
|------------|---------|
| [`rso_external_service`](docs/resources/external_service.md) | a backend address and ports at the public edge |
| [`rso_ingress_route`](docs/resources/ingress_route.md) | a public HTTP(S) route to an external service, with a certificate |

| Access | Manages |
|--------|---------|
| [`rso_service_account`](docs/resources/service_account.md) | a machine identity for CI |
| [`rso_iam_role`](docs/resources/iam_role.md) | a custom role, a named set of permissions |
| [`rso_resource_labels`](docs/resources/resource_labels.md) | labels on an object, which access can be scoped to |

| Data source | Returns |
|-------------|---------|
| [`rso_instance_templates`](docs/data-sources/instance_templates.md) | the OS templates to clone from |
| [`rso_quota`](docs/data-sources/quota.md) | usage against the tenant's quotas |
| [`rso_cost_estimate`](docs/data-sources/cost_estimate.md) | what a configuration would cost |
| [`rso_queues`](docs/data-sources/queues.md) | the endpoints for publishing and consuming |
| [`rso_ssh_key`](docs/data-sources/ssh_key.md) | an SSH key by name |

## Authentication

Create a service account in the console (Service accounts), give it the access
the configuration needs, and export its credentials:

```sh
export RSO_TENANT=my-tenant
export RSO_SERVICE_ACCOUNT_NAME=ci
export RSO_SERVICE_ACCOUNT_SECRET='...'
```

Every provider argument can also be set from the environment:

| Attribute                | Environment variable         | Default |
|--------------------------|------------------------------|---------|
| `tenant`                 | `RSO_TENANT`                 | none    |
| `service_account_name`   | `RSO_SERVICE_ACCOUNT_NAME`   | none    |
| `service_account_secret` | `RSO_SERVICE_ACCOUNT_SECRET` | none    |
| `access_token`           | `RSO_ACCESS_TOKEN`           | none    |
| `region`                 | `RSO_REGION`                 | the platform's default region |
| `endpoint`               | `RSO_API_URL`                | `https://gateway.cloud.rso.dev/graphql` |
| `token_url`              | `RSO_TOKEN_URL`              | the RSO sign-in service |
| `client_id`              | `RSO_CLIENT_ID`              | the public client service accounts sign in through |

`access_token` takes a ready OAuth access token instead of a service account.
It is handy for a quick try, but the provider cannot renew it.

## Compatibility

| Tool | Versions tested in CI |
|---|---|
| Terraform | 1.13, 1.15 and the version in [`.tool-versions`](.tool-versions) |
| OpenTofu | 1.11, 1.12 and the version in [`.tool-versions`](.tool-versions) |

The provider uses plugin protocol 6, so Terraform 1.0 or OpenTofu 1.6 is the
oldest that can load it; versions older than the ones above are not tested.
It talks to the public RSO cloud API. Releases are built for Linux, Windows,
macOS and FreeBSD on amd64 and arm64, for Linux, Windows and FreeBSD on 386,
and for Linux and FreeBSD on arm.

## Limitations

- `rso_service_account`, `rso_bucket_key`, `rso_queue_credential` and
  `rso_secret` cannot be imported, because the platform shows their secrets
  only once.
- `rso_app` reads back only the name, image and URL. Changes to its
  environment, port, requests, limits or scale made outside Terraform do not
  show up as drift, and an import takes those values from the configuration.
- `rso_postgres_cluster` does not read back CPU and memory requests and
  limits, with the same effect.
- `rso_queue_webhook` does not read back its signing secret or headers.
- Bucket notifications announce changes from a few seconds after they are
  created. Objects that already exist are not announced.

## Things worth knowing

- Secrets live in the state. Service account tokens, bucket keys, queue
  credentials, webhook signing secrets and the content of `rso_secret` are
  shown once by the platform and kept in the state. Protect it.
- A request that exceeds a tenant quota fails at apply with the platform's
  `QUOTA_EXCEEDED` message. `data.rso_quota` shows the headroom first.
- Receiving over the HTTP API acknowledges a message when it is handed out.
  Use `rso_queue_webhook` or AMQP when a message must survive a crashed
  consumer.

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

Yes, for 18 of the 22 resources. Each docs page shows the import ID, usually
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

Toolchain versions are pinned in [`.tool-versions`](.tool-versions) and CI
reads the same file. Run `asdf install` to get the same Go, golangci-lint,
Terraform, OpenTofu, just and goreleaser. [`just`](https://just.systems) is the
entry point:

```sh
just              # list recipes
just test         # unit tests with the race detector
just testacc      # acceptance tests against the fake API, Terraform and OpenTofu
just lint         # golangci-lint
just cover        # coverage report with the 70% gate (CI enforces it)
just docs         # regenerate docs/
just docs-check   # fail if docs/ is out of date
just release-check  # goreleaser check and a snapshot build
just fake-server  # run the fake RSO API locally
just install      # install the provider and print dev_overrides snippets
```

The provider is a thin layer over the Go SDK
[`rsodev-go`](https://github.com/theorigamicorporation/rsodev-go) (`platform`
package), which owns sign-in, transport and the typed operations. The
acceptance tests apply the configurations under `examples/` against an
in-memory fake API (`internal/fakerso`), so no account is needed.
`just testacc-real` runs the same tests against the real platform and creates
billable resources named `tf-example-*`; see [CONTRIBUTING.md](CONTRIBUTING.md).

## Support

Report bugs and ask for resources in the
[issue tracker](https://github.com/theorigamicorporation/terraform-provider-rso/issues),
with the provider version and a minimal configuration. For anything else,
write to support@rso.dev.

## Contributing and security

Bug reports and pull requests are welcome; see
[CONTRIBUTING.md](CONTRIBUTING.md). Report security problems privately as
described in [SECURITY.md](SECURITY.md). This project follows the
[Contributor Covenant](CODE_OF_CONDUCT.md). Changes are listed in
[CHANGELOG.md](CHANGELOG.md).

## License

Proprietary. Copyright (c) 2026 The Origami Corporation. All rights reserved. See [LICENSE](LICENSE).

<div align="center">
<br>
<a href="https://rso.dev">RSO - Real Simple Operations</a>. Complex tech. Real simple operations.
<br>
<sub>Part of The Origami Corporation Ltd.</sub>
</div>

# Changelog

All notable changes are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[semantic versioning](https://semver.org/).

## Unreleased

## 0.5.0 - 2027-01-02

### Added

- `rso_exposed_host`: `target.app` publishes an app under another name, also one
  of your own domain. `waiting_for_dns` and `pending_reason` say why a host is
  not active yet.

### Changed

- `rso_exposed_host`: the apply no longer waits for a host whose DNS is hosted
  elsewhere and does not point at the platform yet, so that one apply can make
  the record from `dns_target`. A host the platform could not put in place is
  an error, not a warning.

## 0.4.1 - 2027-01-02

### Fixed

- `rso_instance`: when the platform no longer knows the task that creates an
  instance, the instance is taken over if it is there, and the apply fails if
  not. The error then no longer says that it was created.
- `rso_volume`: a disk of an instance with the same name is not taken for the
  volume.

## 0.4.0 - 2027-01-01

### Added

- `rso_ai_api_key`: `monthly_token_limit`, which changes in place without a new
  secret. A limit set in the console on a key Terraform manages shows in the
  plan as removed.
- `rso_ai_model_token_limit`: how many tokens a month the tenant may use of one
  model; `0` switches the model off.
- `rso_bucket_access`: lets an app, a worker or a scheduled job use buckets
  without an access key.
- `rso_bucket`: `versioning`, `public_read` with `public_url`,
  `lifecycle_rules`, `cors_rules` and `object_lock`. What is left out is not
  managed.
- `rso_bucket_key`: `buckets`, for a key that reaches only some buckets.
- `rso_app`: `visibility` with `internal_url`, `command`, `args`,
  `readiness_probe` and `liveness_probe`. What is left out stays as it is.
- `rso_postgres_pooler`: a connection pooler in front of a cluster.
- `rso_postgres_cluster`: `major_version`, `version`, `read_only_host` and
  `port`. Another major version is a new, empty cluster.
- `rso_metric_alert_channel`: a webhook or email for alerts, and `channel_ids`
  on `rso_metric_alert_rule`.
- `rso_middleware`: `ip_allow_list`, `rate_limit`, `headers` and `compress`.
- `rso_dns_record`: `SRV` and `CAA` records in a zone of your own.
- `rso_instance`: `image_id`, to clone an image of the tenant. `template` is
  now optional; exactly one of the two is needed.
- `rso_marketplace_instance`: an app of the marketplace.
- `rso_quota`: `default_limit` and `automatic_up_to`.

## 0.3.0 - 2026-12-25

### Added

- `rso_worker`: a container that runs all the time and serves no requests, with
  replicas, a health check, variables from secrets, and `paused`. Everything but
  the name changes in place.
- `rso_cache`: a managed Valkey cache. Memory and eviction policy change in
  place. The password stays in the platform's secret; the resource names the
  secret and its keys.
- `rso_kubernetes_cluster`: a managed Kubernetes cluster with its control plane
  and up to four pools of nodes, fixed or autoscaled. Version, number of nodes,
  autoscaling and the set of pools change in place. Destroy deletes everything
  on the cluster.
- `rso_kubernetes_kubeconfig`: data source with a kubeconfig for a cluster, for
  signing in with the `rso` command line tool or with a token that ends within
  the hour.
- `rso_instance_volume`: an additional disk of an instance. It grows, detaches
  and moves to another instance on the same host with its data. Destroy deletes
  the disk, or only detaches it with `keep_on_destroy`.
- `rso_instance_firewall`: an instance's firewall policies and ordered rules.
  Destroy turns the firewall off.
- `rso_instance_backup_schedule`: backs an instance up on a cron schedule.
  Destroy keeps the backups made so far.
- `rso_metric_alert_rule`: watches a metric of an app, instance, PostgreSQL
  cluster or volume.
- `rso_app`: `secret_env`, variables whose value is a key of a secret. They are
  read back: one set in the console and missing from the configuration shows in
  the plan as removed.

### Fixed

- `rso_app`: removing the last variable, or `image_pull_secret`, from the
  configuration removes it from the app. It stayed there before.
- `rso_app`: the plan names the variables set outside Terraform that an apply
  would remove. A variable that is null no longer drops all the others.
- `rso_scheduled_job`: an empty `value` of a variable no longer reads back as
  none, which showed as a change in every plan.

## 0.2.1 - 2026-12-18

### Added

- Every importable resource documents an `import` block next to the
  `terraform import` command, and `rso_app`, `rso_docker_registry` and
  `rso_postgres_cluster` have import examples.
- The docs name the defaults of `token_url` and `client_id`.
- README: compatibility, limitations, FAQ and support.

### Changed

- The provider is proprietary instead of MIT licensed: All Rights Reserved,
  see `LICENSE`.
- Security reports go to security@rso.dev, other questions to
  support@rso.dev.

## 0.2.0 - 2026-12-15

### Added

- `rso_ai_api_key`: a static key for the inference API, optionally limited
  to some models and with an expiry. The secret is known at creation only;
  every change replaces the key, destroy revokes it, and a key revoked
  elsewhere is created again.
- `rso_ai_models` data source: the models for inference, with the ones the
  platform provides (`managed`), their description, size and capabilities.

## 0.1.1 - 2026-12-02

### Changed

- Release assets are signed with the project's release key. No changes to
  the provider.

## 0.1.0 - 2026-12-02

First release.

### Added

- Provider configuration for the tenant, a service account or an access
  token, the region and the endpoints, all settable from `RSO_*` environment
  variables.
- Compute: `rso_instance`, `rso_app`, `rso_scheduled_job`, `rso_ssh_key`.
- Data: `rso_postgres_cluster`, `rso_postgres_database`, `rso_bucket`,
  `rso_bucket_key`, `rso_bucket_notification`, `rso_docker_registry`,
  `rso_secret`, `rso_volume`.
- Messaging: `rso_queue`, `rso_topic`, `rso_topic_subscription`,
  `rso_queue_webhook`, `rso_scheduled_message`, `rso_queue_credential`.
- Networking: `rso_external_service`, `rso_ingress_route`, `rso_middleware`,
  `rso_dns_record` and the `rso_dns_zones` data source.
- Domains of your own: `rso_domain` registers a domain and names the TXT
  record that proves it, `rso_domain_verification` waits until the platform
  has seen the record, so that one apply can register, publish the record
  and verify.
- `rso_dns_zone`: a DNS zone for a verified domain on the platform's name
  servers, with the name servers to set at the registrar and its status.
- `rso_exposed_host`: a public host name routed to an address in the
  tenant's network, with a certificate and an optional sign-in.
- `rso_dns_record`: `MX` records and the zone's own name in a zone of your
  own, and `ttl`: 60 to 86400 seconds in a zone of your own, null where the
  platform's default applies. Changing it creates a new record.
- A refused input is reported with the field and the reason the platform
  gave, not only its general message.
- A feature that is switched off on the platform (`NOT_CONFIGURED`) is
  reported as "Feature not enabled on this platform".
- Access: `rso_service_account`, `rso_iam_role`, `rso_resource_labels`.
- `rso_tenant`: an organisation. It is created, waited for until its setup is
  done (`timeout`, default `10m`) and imported by its id. Destroy is refused
  while the organisation holds anything, with the list of what is in the
  way; the platform never deletes resources for you, and deleting
  organisations is off on a platform unless its operator enables it.
- The provider's `tenant` is optional. Without one the provider manages
  organisations only, and every other resource and data source fails with
  "Missing tenant". `tenant` may be the `id` of an `rso_tenant` of the same
  configuration, in a provider alias: resources under the alias are planned
  before the organisation exists and created after it.
- Data sources: `rso_instance_templates`, `rso_quota`, `rso_cost_estimate`,
  `rso_queues`, `rso_ssh_key`.
- Import for every resource whose state can be read back from the platform.
- An in-memory API (`internal/fakerso`, `just fake-server`) that the
  acceptance tests and the examples run against.

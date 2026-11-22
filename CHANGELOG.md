# Changelog

All notable changes are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[semantic versioning](https://semver.org/).

## Unreleased

First release.

### Added

- Provider configuration for the tenant, a service account or an access
  token, the region and the endpoints, all settable from `RSO_*` environment
  variables.
- Compute: `rso_instance`, `rso_app`, `rso_scheduled_job`, `rso_ssh_key`.
- Data: `rso_postgres_cluster`, `rso_postgres_database`, `rso_bucket`,
  `rso_bucket_key`, `rso_bucket_notification`, `rso_docker_registry`,
  `rso_secret`.
- Messaging: `rso_queue`, `rso_topic`, `rso_topic_subscription`,
  `rso_queue_webhook`, `rso_scheduled_message`, `rso_queue_credential`.
- Networking: `rso_external_service`, `rso_ingress_route`.
- Access: `rso_service_account`, `rso_iam_role`, `rso_resource_labels`.
- Data sources: `rso_instance_templates`, `rso_quota`, `rso_cost_estimate`,
  `rso_queues`, `rso_ssh_key`.
- Import for every resource whose state can be read back from the platform,
  documented with an `import` block and a `terraform import` command.
- An in-memory API (`internal/fakerso`, `just fake-server`) that the
  acceptance tests and the examples run against.
- Release assets for the Terraform Registry and the OpenTofu Registry: zips
  per platform, a GPG-signed `SHA256SUMS` file and the registry manifest
  (plugin protocol 6).

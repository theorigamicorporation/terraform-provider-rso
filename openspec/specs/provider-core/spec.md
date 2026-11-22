# provider-core Specification

## Purpose
How the provider is configured, signs in, waits for the platform and imports resources.

## Requirements

### Requirement: Provider configuration
The provider SHALL accept `tenant`, `service_account_name`, `service_account_secret`, `access_token`, `region`, `endpoint`, `token_url` and `client_id`, each of which MAY instead come from an environment variable (`RSO_TENANT`, `RSO_SERVICE_ACCOUNT_NAME`, `RSO_SERVICE_ACCOUNT_SECRET`, `RSO_ACCESS_TOKEN`, `RSO_REGION`, `RSO_API_URL`, `RSO_TOKEN_URL`, `RSO_CLIENT_ID`). A value set in the configuration SHALL win over the environment. `service_account_secret` and `access_token` SHALL be sensitive.

#### Scenario: Configured only from the environment
- **WHEN** the provider block is empty and `RSO_TENANT`, `RSO_SERVICE_ACCOUNT_NAME` and `RSO_SERVICE_ACCOUNT_SECRET` are set
- **THEN** the provider signs in with that service account and scopes every request to that tenant

#### Scenario: Missing tenant
- **WHEN** neither `tenant` nor `RSO_TENANT` is set
- **THEN** configuration fails with an error on `tenant` that names `RSO_TENANT`

#### Scenario: Missing credentials
- **WHEN** there is no access token and the service account name or secret is missing
- **THEN** configuration fails and names both ways to sign in and their environment variables

### Requirement: Platform defaults
Without `endpoint`, `token_url` and `client_id` the provider SHALL use the public RSO cloud defaults from the SDK, and without `region` the platform's default region. Configurations SHALL NOT need cluster or node names.

#### Scenario: Region left out
- **WHEN** `region` and `RSO_REGION` are unset
- **THEN** requests carry no region and the platform's default applies

### Requirement: Background work is waited for
A resource whose creation or change the platform carries out in the background (cloning an instance, creating a queue, rolling out an app) SHALL only be reported as created or updated once the platform reports it ready.

#### Scenario: App URL
- **WHEN** an `rso_app` is created
- **THEN** apply returns once the platform reports the app's URL, and `url` is set

### Requirement: Import
Every resource whose state the platform can return SHALL support import by the ID shown on its docs page. Resources whose secret the platform shows only once (`rso_service_account`, `rso_bucket_key`, `rso_queue_credential`, `rso_secret`) SHALL NOT support import.

#### Scenario: Import by name
- **WHEN** `terraform import rso_queue.orders orders` runs for an existing queue
- **THEN** the queue is in the state and the next plan shows no change for a matching configuration

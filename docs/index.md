---
page_title: "Provider: RSO Cloud"
description: |-
  Manage RSO Cloud resources with Terraform or OpenTofu.
---

# RSO Cloud Provider

Manage [RSO Cloud](https://console.cloud.rso.dev) resources: virtual machines,
serverless apps, scheduled jobs, workers, managed PostgreSQL and caches, object storage, queues and
topics, container registries, public ingress and access management.

The same provider works with Terraform and OpenTofu under the source address
`theorigamicorporation/rso`.

## Example Usage

```terraform
terraform {
  required_providers {
    rso = {
      source = "theorigamicorporation/rso"
    }
  }
}

# Credentials come from the environment:
#   RSO_TENANT, RSO_SERVICE_ACCOUNT_NAME, RSO_SERVICE_ACCOUNT_SECRET
provider "rso" {}
```

## Authentication

Create a **service account** in the console (Service accounts) and give it the
access the configuration needs. Every argument can also be set through an
environment variable, which is the usual way to keep the secret out of the
configuration:

```sh
export RSO_TENANT=my-tenant
export RSO_SERVICE_ACCOUNT_NAME=ci
export RSO_SERVICE_ACCOUNT_SECRET='...'
```

A ready access token (`RSO_ACCESS_TOKEN`) works too, for a quick try; the
provider cannot renew it.

## Tenants

Everything except `rso_tenant` belongs to a tenant (an organisation), named by
`tenant` or `RSO_TENANT`. The argument is optional: a provider without a
tenant configures and can manage organisations, and any other resource or data
source under it fails with "Missing tenant".

### Creating an organisation and using it in one configuration

A provider configuration works in one tenant. To create an organisation and
resources inside it together, configure the provider twice: once without a
tenant for `rso_tenant`, and once as an alias whose `tenant` is the new
organisation's `id`:

```terraform
terraform {
  required_providers {
    rso = {
      source = "theorigamicorporation/rso"
    }
  }
}

# Without a tenant the provider manages organisations and nothing else.
# Sign in with a service account (RSO_SERVICE_ACCOUNT_NAME and
# RSO_SERVICE_ACCOUNT_SECRET): a ready access token cannot act in an
# organisation that was created after the token was issued.
provider "rso" {}

# A new organisation. Its name does not have to be unique; its id is what
# identifies it.
resource "rso_tenant" "acme" {
  name = "tf-example-acme"
}

# A second configuration of the provider, for what lives inside the new
# organisation. It is configured once the organisation is ready.
provider "rso" {
  alias  = "acme"
  tenant = rso_tenant.acme.id
}

resource "rso_bucket" "assets" {
  provider = rso.acme
  name     = "tf-example-assets"
}

output "tenant_id" {
  value = rso_tenant.acme.id
}
```

One `apply` from an empty state creates the organisation, waits until it is
ready and then creates what is inside it. What to expect, and where this
stops working:

- **The first plan.** The organisation's `id` is not known until it exists,
  so Terraform and OpenTofu configure the alias with an unknown `tenant`.
  The provider accepts that: resources under the alias are planned without a
  call to the platform (their computed attributes show as known after apply)
  and are created after the organisation. `RSO_TENANT` never stands in for a
  tenant that is not known yet.
- **Nothing can be read under the alias before the organisation exists.** A
  data source under the alias fails the first plan with "Tenant not known
  yet"; Terraform has no way to postpone it. Create the organisation first
  (`terraform apply -target=rso_tenant.<name>`), then apply the rest.
- **Replacing the organisation.** A new `name` or `region` creates another
  organisation with another `id`. Resources under the alias that are already
  in the state cannot be refreshed against an `id` that is not known, so the
  plan fails with "Tenant not known yet". Nothing moves between
  organisations, and the old one is not deleted while it holds anything:
  destroy what is inside it before changing the name or the region.
- **Use a service account.** An access token lists the organisations its
  bearer belonged to when it was issued. Each configuration of the provider
  signs in for itself, and the alias does so after the organisation exists,
  so its token lists the new organisation. A ready `access_token` cannot be
  renewed: the organisation is created, with a warning, and everything under
  the alias, and the organisation's deletion, fails with an authentication
  error until the provider is given a token issued afterwards.
- **Destroy.** Terraform destroys what is under the alias first and the
  organisation last. The platform refuses to delete an organisation that
  still holds anything, including what this configuration does not manage,
  and never deletes any of it; the error lists what is in the way. Deleting
  organisations is switched off on a platform unless its operator enables it:
  where it is off, destroy fails and changes nothing, and `terraform state rm`
  stops managing the organisation without deleting it.

## How it works

The provider talks to the platform API the console uses, scoped to one tenant.
The platform decides where things run: a configuration names what it wants,
never a cluster or a node. Operations the platform carries out in the
background (cloning an instance, creating a queue) are waited for, so a
resource is ready when the apply returns.

Secrets the platform shows once (service account tokens, bucket keys, queue
credentials) and secrets you pass in are stored in the state. Protect your
state.

## Import

Resources that can be imported show the expected ID on their page. Use
`terraform import` / `tofu import` or `import` blocks.

<!-- schema generated by tfplugindocs -->
## Schema

### Optional

- `access_token` (String, Sensitive) A ready OAuth access token, instead of a service account. `RSO_ACCESS_TOKEN`.
- `client_id` (String) OAuth2 client id. Defaults to the public client service accounts sign in through. `RSO_CLIENT_ID`.
- `endpoint` (String) GraphQL API endpoint. Defaults to `https://gateway.cloud.rso.dev/graphql`. `RSO_API_URL`.
- `region` (String) Region of the tenant to work in. Defaults to the platform's default region. `RSO_REGION`.
- `service_account_name` (String) Service account name. `RSO_SERVICE_ACCOUNT_NAME`.
- `service_account_secret` (String, Sensitive) Service account token, shown once when the account is created or rotated. `RSO_SERVICE_ACCOUNT_SECRET`.
- `tenant` (String) Tenant (organisation) id the resources belong to. `RSO_TENANT`. Optional: without it the provider manages organisations (`rso_tenant`) only, and every other resource and data source fails with "Missing tenant". It may be the `id` of an `rso_tenant` of the same configuration, in a provider alias; see the provider's documentation for what that implies.
- `token_url` (String) OAuth2 token endpoint. Defaults to `https://auth.theorigamicorporation.com/application/o/token/`. `RSO_TOKEN_URL`.

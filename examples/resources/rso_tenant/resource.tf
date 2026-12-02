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

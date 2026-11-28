# A domain of your own: register it, prove it with a TXT record and publish
# a host under it. The domain's DNS stays where it is hosted today.
variable "domain" {
  description = "A domain you control, in lower case."
  type        = string
  default     = "example.org"
}

variable "target_address" {
  description = "Address in the tenant's private network the host's traffic goes to."
  type        = string
  default     = "198.51.100.10"
}

resource "rso_domain" "own" {
  domain = var.domain
}

# The proof the platform asks for. Create this TXT record where the domain's
# DNS is hosted, with the provider of that DNS service, and name the record in
# depends_on of rso_domain_verification: one apply then does all of it.
output "challenge" {
  value = {
    name  = rso_domain.own.challenge_name
    type  = "TXT"
    value = rso_domain.own.challenge_value
  }
}

# Waits until the platform has seen the TXT record.
resource "rso_domain_verification" "own" {
  domain  = rso_domain.own.domain
  timeout = "10m"

  # depends_on = [<the TXT record>]
}

# A host under the verified domain. The platform routes it and obtains its
# certificate; the DNS record is yours to make.
resource "rso_exposed_host" "shop" {
  host = "tf-example-shop.${rso_domain_verification.own.domain}"

  target = {
    address = var.target_address
    port    = 8080
    scheme  = "HTTP"
  }
}

# Point the host at this: a CNAME record for a host name, A records for addresses.
output "shop_dns_target" {
  value = rso_exposed_host.shop.dns_target
}

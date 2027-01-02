# An app at a name of your own. The domain's DNS stays where it is hosted
# today; see the dns-zone example for one hosted on the platform.
variable "domain" {
  description = "A domain you control, in lower case."
  type        = string
  default     = "example.org"
}

resource "rso_app" "web" {
  name  = "tf-example-web"
  image = "docker.io/nginxinc/nginx-unprivileged:stable"
}

resource "rso_domain" "own" {
  domain = var.domain
}

# Waits until the platform has seen the TXT record that proves the domain. Make
# it with the provider of your DNS service and name it in depends_on.
resource "rso_domain_verification" "own" {
  domain = rso_domain.own.domain

  # depends_on = [<the TXT record>]
}

output "challenge" {
  value = {
    name  = rso_domain.own.challenge_name
    type  = "TXT"
    value = rso_domain.own.challenge_value
  }
}

resource "rso_exposed_host" "www" {
  host   = "www.${rso_domain_verification.own.domain}"
  target = { app = rso_app.web.name }
}

# Point the host at this, without a proxy in front: a CNAME record for a host
# name, A records for addresses. The certificate follows by itself.
output "www_dns_target" {
  value = rso_exposed_host.www.dns_target
}

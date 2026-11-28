resource "rso_dns_zone" "own" {
  domain = rso_domain_verification.own.domain
}

# Set these for the domain at its registrar.
output "nameservers" {
  value = rso_dns_zone.own.nameservers
}

resource "rso_dns_record" "www" {
  zone    = rso_dns_zone.own.domain
  name    = "www.example.org"
  type    = "A"
  content = "203.0.113.10"
}

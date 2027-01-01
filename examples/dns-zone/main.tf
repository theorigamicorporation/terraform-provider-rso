# Host the DNS of a domain of your own on the platform's name servers.
variable "domain" {
  description = "A domain you control, in lower case."
  type        = string
  default     = "example.org"
}

resource "rso_domain" "own" {
  domain = var.domain
}

# The domain has to be proved before its zone can be hosted: see the domain
# example for the TXT record this waits for.
resource "rso_domain_verification" "own" {
  domain = rso_domain.own.domain
}

resource "rso_dns_zone" "own" {
  domain = rso_domain_verification.own.domain
}

# Set these name servers for the domain at its registrar. The zone is PENDING
# until that is seen; it can be filled with records before.
output "nameservers" {
  value = rso_dns_zone.own.nameservers
}

# Once the domain is delegated, the platform looks for the proof in this zone.
resource "rso_dns_record" "challenge" {
  zone    = rso_dns_zone.own.domain
  name    = rso_domain.own.challenge_name
  type    = "TXT"
  content = rso_domain.own.challenge_value
}

# The zone's own name is the record at its top.
resource "rso_dns_record" "top" {
  zone    = rso_dns_zone.own.domain
  name    = rso_dns_zone.own.domain
  type    = "A"
  content = "203.0.113.10"
}

# A record in a zone of your own can say how long resolvers may keep it, in
# seconds (60 to 86400). Changing the ttl creates a new record.
resource "rso_dns_record" "www" {
  zone    = rso_dns_zone.own.domain
  name    = "www.${rso_dns_zone.own.domain}"
  type    = "CNAME"
  content = rso_dns_zone.own.domain
  ttl     = 300
}

resource "rso_dns_record" "mail" {
  zone    = rso_dns_zone.own.domain
  name    = rso_dns_zone.own.domain
  type    = "MX"
  content = "10 mail.${rso_dns_zone.own.domain}"
}

# Where a service runs: priority, weight, port and host name.
resource "rso_dns_record" "sip" {
  zone    = rso_dns_zone.own.domain
  name    = "_sip._tcp.${rso_dns_zone.own.domain}"
  type    = "SRV"
  content = "10 5 5060 sip.${rso_dns_zone.own.domain}"
}

# Which authority may issue certificates for the domain.
resource "rso_dns_record" "authority" {
  zone    = rso_dns_zone.own.domain
  name    = rso_dns_zone.own.domain
  type    = "CAA"
  content = "0 issue \"ca.example.net\""
}

resource "rso_domain" "own" {
  domain = "example.org"
}

# The TXT record, made with the provider of the DNS service the domain uses.
# Here: the hashicorp/dns provider, which updates a zone over RFC 2136.
resource "dns_txt_record_set" "rso_challenge" {
  zone = "example.org."
  name = "_rso-challenge"
  txt  = [rso_domain.own.challenge_value]
  ttl  = 300
}

# Waits until the platform has seen the record.
resource "rso_domain_verification" "own" {
  domain  = rso_domain.own.domain
  timeout = "15m"

  depends_on = [dns_txt_record_set.rso_challenge]
}

# Whatever needs the verified domain takes it from the verification.
resource "rso_dns_zone" "own" {
  domain = rso_domain_verification.own.domain
}

resource "rso_domain" "own" {
  domain = "example.org"
}

# The TXT record that proves the domain.
output "challenge" {
  value = {
    name  = rso_domain.own.challenge_name
    value = rso_domain.own.challenge_value
  }
}

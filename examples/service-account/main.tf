# A machine identity for CI. The token is only available at creation.
resource "rso_service_account" "ci" {
  name       = "tf-example-ci"
  expires_at = "2027-06-30T00:00:00Z"
}

output "ci_token" {
  value     = rso_service_account.ci.token
  sensitive = true
}

# A secret in the tenant's namespace. Values are write-only: they are stored in
# the Terraform state but never read back from the platform.
variable "database_password" {
  type      = string
  sensitive = true
  default   = "change-me"
}

resource "rso_secret" "app" {
  name = "tf-example-app"

  data = {
    DATABASE_PASSWORD = var.database_password
    API_BASE_URL      = "https://api.example.com"
  }
}

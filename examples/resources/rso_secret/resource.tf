resource "rso_secret" "app" {
  name = "app"

  data = {
    DATABASE_PASSWORD = var.database_password
  }
}

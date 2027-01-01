# An app that only what runs on the platform can reach, with a command of its
# own and health checks.
resource "rso_app" "api" {
  name       = "tf-example-api"
  image      = "registry.example.com/shop/api:2.0"
  visibility = "PRIVATE"

  command = ["/app/server"]
  args    = ["--log-level", "info"]

  readiness_probe = {
    type           = "HTTP"
    path           = "/ready"
    period_seconds = 10
  }

  liveness_probe = {
    type              = "TCP"
    failure_threshold = 5
  }
}

output "api_url" {
  value = rso_app.api.internal_url
}

# An alert when an app fails requests, sent to a webhook and by email.
variable "webhook_secret" {
  description = "Signs the requests of the webhook, 16 to 256 characters."
  type        = string
  sensitive   = true
  default     = "tf-example-change-me"
}

resource "rso_metric_alert_channel" "ops" {
  name   = "tf-example ops"
  type   = "WEBHOOK"
  url    = "https://hooks.example.com/alerts/tf-example"
  secret = var.webhook_secret
}

# The recipients are members of the tenant.
resource "rso_metric_alert_channel" "team" {
  name       = "tf-example team"
  type       = "EMAIL"
  recipients = ["ops@example.com"]
}

resource "rso_app" "web" {
  name  = "tf-example-alerts"
  image = "docker.io/nginxinc/nginx-unprivileged:stable"
}

resource "rso_metric_alert_rule" "errors" {
  name             = "tf-example web errors"
  kind             = "APP"
  resource_id      = rso_app.web.name
  metric           = "ERROR_RATE_PERCENT"
  threshold        = 5
  duration_minutes = 5
  channel_ids      = [rso_metric_alert_channel.ops.id, rso_metric_alert_channel.team.id]
}

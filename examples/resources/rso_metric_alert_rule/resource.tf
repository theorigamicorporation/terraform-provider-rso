resource "rso_metric_alert_rule" "errors" {
  name             = "web errors"
  kind             = "APP"
  resource_id      = rso_app.web.name
  metric           = "ERROR_RATE_PERCENT"
  threshold        = 5
  duration_minutes = 5
}

resource "rso_metric_alert_rule" "disk" {
  name             = "database disk"
  kind             = "POSTGRES"
  resource_id      = rso_postgres_cluster.main.name
  metric           = "DISK_PERCENT"
  threshold        = 80
  duration_minutes = 15
}

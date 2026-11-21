resource "rso_scheduled_job" "backup" {
  name      = "nightly-backup"
  image     = "ghcr.io/example/backup:1.4"
  args      = ["--target", "s3://backups"]
  schedule  = "15 1 * * *"
  cpu       = 0.5
  memory_mb = 512

  timeout_seconds = 1800
  retries         = 2

  env = [
    { name = "LOG_LEVEL", value = "info" },
    { name = "S3_SECRET_KEY", secret_name = rso_secret.backup.name, secret_key = "S3_SECRET_KEY" },
  ]
}

# A container that runs every night at 02:30 UTC.
resource "rso_scheduled_job" "report" {
  name      = "tf-example-report"
  image     = "busybox:1.36"
  command   = ["sh", "-c"]
  args      = ["echo building the nightly report; date -u"]
  schedule  = "30 2 * * *"
  cpu       = 0.25
  memory_mb = 128

  env = [
    { name = "REPORT_FORMAT", value = "csv" },
  ]
}

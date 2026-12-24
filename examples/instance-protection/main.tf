# An instance with a firewall, nightly backups and an alert when it runs hot.
data "rso_instance_templates" "all" {}

resource "rso_instance" "web" {
  name           = "tf-example-web"
  template       = data.rso_instance_templates.all.by_name["ubuntu-26.04"]
  cpus           = 1
  memory_mb      = 1024
  root_disk_gb   = 20
  ssh_public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyReplaceMeWithYourOwnPublicKey000 example"
}

resource "rso_instance_firewall" "web" {
  vmid = rso_instance.web.vmid

  # Matched top to bottom; what no rule matches is dropped.
  rules = [
    {
      direction         = "IN"
      action            = "ACCEPT"
      protocol          = "TCP"
      source            = "203.0.113.0/24"
      destination_ports = "22"
      comment           = "SSH from the office"
    },
    {
      direction         = "IN"
      action            = "ACCEPT"
      protocol          = "TCP"
      destination_ports = "80,443"
      comment           = "Web"
    },
    {
      direction = "IN"
      action    = "ACCEPT"
      protocol  = "ICMP"
    },
  ]
}

resource "rso_instance_backup_schedule" "nightly" {
  vmid      = rso_instance.web.vmid
  name      = "nightly"
  schedule  = "30 2 * * *" # UTC
  keep_last = 7
}

resource "rso_metric_alert_rule" "web_cpu" {
  name             = "tf-example web CPU"
  kind             = "VM"
  resource_id      = tostring(rso_instance.web.vmid)
  metric           = "CPU_PERCENT"
  threshold        = 90
  duration_minutes = 10
}

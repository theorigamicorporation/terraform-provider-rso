resource "rso_kubernetes_cluster" "main" {
  name    = "main"
  version = "1.33.4"

  control_plane = {
    replicas = 3
    vcpu     = 2
    ram_gb   = 4
    disk_gb  = 30
  }

  pools = {
    workers = {
      replicas = 3
      vcpu     = 4
      ram_gb   = 8
      disk_gb  = 40
    }
    burst = {
      vcpu    = 4
      ram_gb  = 8
      disk_gb = 40
      autoscaling = {
        min_replicas = 0
        max_replicas = 5
      }
    }
  }

  lifecycle {
    prevent_destroy = true
  }
}

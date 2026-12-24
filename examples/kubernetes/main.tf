# A Kubernetes cluster with a fixed pool and one that grows with the load.
# Destroying it deletes the cluster and everything on it.
resource "rso_kubernetes_cluster" "main" {
  name    = "tf-example"
  version = "1.33.4"

  pools = {
    workers = {
      replicas = 2
      vcpu     = 2
      ram_gb   = 4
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
}

data "rso_kubernetes_kubeconfig" "main" {
  cluster = rso_kubernetes_cluster.main.name
}

output "kubeconfig" {
  value     = data.rso_kubernetes_kubeconfig.main.kubeconfig
  sensitive = true
}

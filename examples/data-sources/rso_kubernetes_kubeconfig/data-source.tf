data "rso_kubernetes_kubeconfig" "main" {
  cluster = rso_kubernetes_cluster.main.name
}

# terraform output -raw kubeconfig > kubeconfig.yaml
output "kubeconfig" {
  value     = data.rso_kubernetes_kubeconfig.main.kubeconfig
  sensitive = true
}

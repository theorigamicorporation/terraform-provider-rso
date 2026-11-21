# A managed PostgreSQL cluster with one primary and one replica.
resource "rso_postgres_cluster" "db" {
  name         = "tf-example-db"
  instances    = 2
  storage_size = "5Gi"

  cpu_request    = "100m"
  memory_request = "256Mi"
  cpu_limit      = "500m"
  memory_limit   = "512Mi"
}

output "postgres_host" {
  value = rso_postgres_cluster.db.host
}

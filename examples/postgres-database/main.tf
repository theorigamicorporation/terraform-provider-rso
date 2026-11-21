# A second database in a managed PostgreSQL cluster, next to the default `app`.
resource "rso_postgres_cluster" "db" {
  name         = "tf-example-dbs"
  storage_size = "5Gi"
}

resource "rso_postgres_database" "reports" {
  cluster = rso_postgres_cluster.db.name
  name    = "tf-example-reports"
  owner   = "app"
}

output "database" {
  value = rso_postgres_database.reports.name
}

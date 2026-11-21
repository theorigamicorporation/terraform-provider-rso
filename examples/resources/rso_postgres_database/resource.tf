resource "rso_postgres_database" "reports" {
  cluster = rso_postgres_cluster.db.name
  name    = "reports"
}

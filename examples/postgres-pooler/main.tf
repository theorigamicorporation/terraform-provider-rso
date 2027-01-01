# A PostgreSQL cluster with a connection pooler in front of it, for an
# application that opens many short connections.
resource "rso_postgres_cluster" "shop" {
  name          = "tf-example-shop"
  major_version = 18
  storage_size  = "5Gi"
}

resource "rso_postgres_pooler" "shop" {
  cluster   = rso_postgres_cluster.shop.name
  pool_mode = "TRANSACTION"
  pool_size = 25
}

# The application connects here, with the user and password of the cluster.
output "pooler_host" {
  value = rso_postgres_pooler.shop.host
}

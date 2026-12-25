# Holds nothing over a restart.
resource "rso_cache" "pages" {
  name      = "pages"
  memory_mb = 256
}

# Keeps its data on a disk.
resource "rso_cache" "sessions" {
  name            = "sessions"
  major_version   = 9
  memory_mb       = 1024
  eviction_policy = "VOLATILE_TTL"
  persistent      = true
  disk_gb         = 10

  lifecycle {
    prevent_destroy = true
  }
}

# A worker reads the connection URL, password included, from the cache's secret.
resource "rso_worker" "mailer" {
  name      = "mailer"
  image     = "registry.example.com/shop/mailer:1.4"
  cpu       = 0.25
  memory_mb = 256

  env = [
    { name = "REDIS_URL", secret_name = rso_cache.sessions.secret_name, secret_key = rso_cache.sessions.url_key },
  ]
}

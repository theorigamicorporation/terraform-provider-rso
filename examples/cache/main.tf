# A cache for sessions that keeps its data over a restart, and an app and a
# worker that connect to it. The password stays in the cache's secret: they name
# the secret and the key with the connection URL.
resource "rso_cache" "sessions" {
  name            = "tf-example-sessions"
  memory_mb       = 512
  persistent      = true
  eviction_policy = "VOLATILE_TTL"
}

resource "rso_app" "shop" {
  name  = "tf-example-shop"
  image = "registry.example.com/shop/web:1.4"

  secret_env = [
    { name = "REDIS_URL", secret_name = rso_cache.sessions.secret_name, secret_key = rso_cache.sessions.url_key },
  ]
}

resource "rso_worker" "cleanup" {
  name      = "tf-example-cleanup"
  image     = "registry.example.com/shop/cleanup:1.4"
  cpu       = 0.1
  memory_mb = 128

  env = [
    { name = "REDIS_URL", secret_name = rso_cache.sessions.secret_name, secret_key = rso_cache.sessions.url_key },
  ]
}

output "cache_memory_for_keys" {
  value = "${rso_cache.sessions.usable_memory_mb} of ${rso_cache.sessions.memory_mb} MB"
}

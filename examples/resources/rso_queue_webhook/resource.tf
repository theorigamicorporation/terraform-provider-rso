# Push every "order.*" message of a topic to a URL.
resource "rso_queue_webhook" "orders" {
  name   = "orders-hook"
  topic  = rso_topic.events.name
  filter = "order.*"
  url    = "https://api.example.com/hooks/orders"
  secret = var.webhook_secret

  headers = {
    Authorization = "Bearer ${var.hook_token}"
  }
}

# Or drain a queue to a URL.
resource "rso_queue_webhook" "uploads" {
  name  = "uploads-hook"
  queue = rso_queue.uploads.name
  url   = "https://api.example.com/hooks/uploads"
}

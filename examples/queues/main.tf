# A queue fed by a topic, a webhook for the same topic, a message published on
# a schedule and an AMQP login for a worker inside the cluster.
resource "rso_queue" "orders" {
  name = "tf-example-orders"
}

resource "rso_topic" "events" {
  name = "tf-example-events"
}

# Only messages whose routing key starts with "order." reach the queue.
resource "rso_topic_subscription" "orders" {
  topic  = rso_topic.events.name
  queue  = rso_queue.orders.name
  filter = "order.*"
}

variable "webhook_secret" {
  type      = string
  sensitive = true
  default   = "change-me"
}

# Every message of the topic is also POSTed to a URL, signed with the secret.
resource "rso_queue_webhook" "notify" {
  name   = "tf-example-notify"
  topic  = rso_topic.events.name
  url    = "https://hooks.example.com/rso"
  secret = var.webhook_secret
}

# A heartbeat published to the topic every hour.
resource "rso_scheduled_message" "heartbeat" {
  name         = "tf-example-heartbeat"
  schedule     = "0 * * * *"
  topic        = rso_topic.events.name
  routing_key  = "system.heartbeat"
  body         = jsonencode({ type = "heartbeat" })
  content_type = "application/json"
}

resource "rso_queue_credential" "worker" {
  name = "tf-example-worker"
}

data "rso_queues" "this" {}

output "http_endpoint" {
  value = data.rso_queues.this.http_endpoint
}

output "amqp_uri" {
  value     = rso_queue_credential.worker.uri
  sensitive = true
}

# Messages published to the topic with a routing key such as "order.created"
# are copied into the queue.
resource "rso_topic_subscription" "orders" {
  topic  = rso_topic.events.name
  queue  = rso_queue.orders.name
  filter = "order.*"
}

# The platform's own events for the tenant (apps deployed, access changed, ...)
# arrive on the reserved topic "rso-events".
resource "rso_topic_subscription" "audit" {
  topic = "rso-events"
  queue = rso_queue.audit.name
}

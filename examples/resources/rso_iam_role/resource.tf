resource "rso_iam_role" "queue_publisher" {
  name        = "queue-publisher"
  description = "May publish to queues and topics, nothing else"
  permissions = ["queues.read", "queues.publish"]
}

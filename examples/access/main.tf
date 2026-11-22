# A custom role, and a label that access can be scoped to.
resource "rso_queue" "orders" {
  name = "tf-example-access-orders"
}

resource "rso_iam_role" "publisher" {
  name        = "tf-example-publisher"
  description = "May publish to queues and topics"
  permissions = ["queues.read", "queues.publish"]
}

resource "rso_resource_labels" "orders" {
  resource_type = "queue"
  name          = rso_queue.orders.name

  labels = {
    env  = "prod"
    team = "orders"
  }
}

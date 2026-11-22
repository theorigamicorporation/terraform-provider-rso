resource "rso_queue_credential" "worker" {
  name = "worker"
}

# Hand the connection string to an app as a secret.
resource "rso_secret" "amqp" {
  name = "worker-amqp"
  data = {
    AMQP_URL = rso_queue_credential.worker.uri
  }
}

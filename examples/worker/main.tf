# A worker that reads messages from a queue all the time. It gets the address
# of the queues from a secret, and is restarted when its check keeps failing.
resource "rso_queue" "mails" {
  name = "tf-example-mails"
}

resource "rso_queue_credential" "mailer" {
  name = "tf-example-mailer"
}

resource "rso_secret" "mailer" {
  name = "tf-example-mailer"
  data = {
    AMQP_URL = rso_queue_credential.mailer.uri
  }
}

resource "rso_worker" "mailer" {
  name      = "tf-example-mailer"
  image     = "registry.example.com/shop/mailer:1.4"
  args      = ["consume", "--prefetch", "10"]
  cpu       = 0.25
  memory_mb = 256
  replicas  = 2

  env = [
    { name = "QUEUE", value = rso_queue.mails.name },
    { name = "AMQP_URL", secret_name = rso_secret.mailer.name, secret_key = "AMQP_URL" },
  ]

  health_check = {
    command          = ["/app/healthy"]
    interval_seconds = 60
  }
}

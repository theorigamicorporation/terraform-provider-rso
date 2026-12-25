resource "rso_worker" "mailer" {
  name      = "mailer"
  image     = "registry.example.com/shop/mailer:1.4"
  args      = ["consume", "--prefetch", "10"]
  cpu       = 0.25
  memory_mb = 256
  replicas  = 2

  env = [
    { name = "QUEUE", value = "mails" },
    { name = "AMQP_URL", secret_name = rso_secret.amqp.name, secret_key = "AMQP_URL" },
  ]

  health_check = {
    command          = ["/app/healthy"]
    interval_seconds = 60
  }
}

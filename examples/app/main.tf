# A serverless app from a public image, always keeping one instance warm. It
# reads one of its variables from a secret.
resource "rso_secret" "hello" {
  name = "tf-example-hello"
  data = {
    api_token = "change-me"
  }
}

resource "rso_app" "hello" {
  name  = "tf-example-hello"
  image = "docker.io/nginxinc/nginx-unprivileged:stable"
  port  = 8080

  env = {
    TARGET = "Terraform"
  }

  secret_env = [
    { name = "API_TOKEN", secret_name = rso_secret.hello.name, secret_key = "api_token" },
  ]

  cpu_request    = "50m"
  memory_request = "64Mi"
  cpu_limit      = "250m"
  memory_limit   = "128Mi"

  min_scale = 1
  max_scale = 3
}

output "app_url" {
  value = rso_app.hello.url
}

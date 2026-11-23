# Publish a service running on an instance (or any address) under your own
# host name, with a certificate issued for it.
variable "backend_address" {
  description = "Address the traffic is forwarded to, e.g. an instance's IP."
  type        = string
  default     = "198.51.100.10"
}

variable "hostname" {
  description = "Public host name. Its DNS must point at the RSO edge."
  type        = string
  default     = "tf-example.example.com"
}

resource "rso_external_service" "web" {
  name          = "tf-example-web"
  external_name = var.backend_address

  ports = [{
    port        = 80
    target_port = 8080
  }]
}

resource "rso_ingress_route" "web" {
  name = "tf-example-web"

  routes = [{
    match = "Host(`${var.hostname}`)"
    services = [{
      external_service = rso_external_service.web.name
      port             = 80
    }]
  }]

  # Validation over HTTP works with any DNS provider; the default `dns` (validation through DNS)
  # needs the domain to be a zone the platform manages.
  certificate = "http"
}

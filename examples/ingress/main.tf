# Publish a service running on an instance (or any address) under your own
# host name, with a certificate issued for it.
variable "backend_address" {
  description = "Address the traffic is forwarded to, e.g. an instance's IP."
  type        = string
  default     = "10.0.0.10"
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

  # HTTP-01 works with any DNS provider; the default `letsencrypt` (DNS-01)
  # needs the domain to be a Cloudflare zone managed by the platform.
  cert_resolver = "letsencrypt-http"
}

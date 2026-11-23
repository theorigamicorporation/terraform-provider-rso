# Middlewares for ingress routes: send plain HTTP to HTTPS, and put a
# password in front of a path.
variable "admin_password" {
  description = "Password asked for under /admin."
  type        = string
  sensitive   = true
  default     = "tf-example-change-me"
}

resource "rso_middleware" "to_https" {
  name = "tf-example-to-https"

  redirect_scheme = {
    scheme    = "https"
    permanent = true
  }
}

resource "rso_middleware" "admin_auth" {
  name = "tf-example-admin-auth"

  basic_auth = {
    username = "admin"
    password = var.admin_password
  }
}

resource "rso_middleware" "strip_api" {
  name = "tf-example-strip-api"

  strip_prefix = {
    prefixes = ["/api"]
  }
}

resource "rso_external_service" "web" {
  name          = "tf-example-mw-web"
  external_name = "198.51.100.10"

  ports = [{
    port        = 80
    target_port = 8080
  }]
}

resource "rso_ingress_route" "admin" {
  name = "tf-example-admin"

  routes = [{
    match       = "Host(`tf-example.example.com`) && PathPrefix(`/admin`)"
    middlewares = [rso_middleware.admin_auth.name]
    services = [{
      external_service = rso_external_service.web.name
      port             = 80
    }]
  }]

  certificate = "http"
}

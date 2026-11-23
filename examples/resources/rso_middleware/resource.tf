# Redirect plain HTTP to HTTPS.
resource "rso_middleware" "to_https" {
  name = "to-https"

  redirect_scheme = {
    scheme    = "https"
    permanent = true
  }
}

# Ask for a password.
resource "rso_middleware" "admin_auth" {
  name = "admin-auth"

  basic_auth = {
    username = "admin"
    password = var.admin_password
  }
}

# Use it in a rule of an ingress route.
resource "rso_ingress_route" "admin" {
  name = "admin"

  routes = [{
    match       = "Host(`app.example.com`) && PathPrefix(`/admin`)"
    middlewares = [rso_middleware.admin_auth.name]
    services = [{
      external_service = rso_external_service.web.name
      port             = 80
    }]
  }]
}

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

# Middlewares that protect a host: an allow list, a rate limit, protective
# headers with CORS, and compression. A route names them in `middlewares`.
resource "rso_middleware" "office_only" {
  name = "tf-example-office-only"

  ip_allow_list = {
    source_ranges = ["203.0.113.7", "198.51.100.0/24"]
  }
}

resource "rso_middleware" "slow_down" {
  name = "tf-example-slow-down"

  rate_limit = {
    average        = 100
    period_seconds = 60
    burst          = 20
  }
}

resource "rso_middleware" "headers" {
  name = "tf-example-headers"

  headers = {
    request  = { X-Environment = "production" }
    response = { Server = "" } # removed

    cors = {
      allow_origins = ["https://www.example.com"]
      allow_methods = ["GET", "POST"]
    }

    security = {
      hsts_seconds         = 31536000
      frame_options        = "DENY"
      content_type_nosniff = true
    }
  }
}

resource "rso_middleware" "compress" {
  name     = "tf-example-compress"
  compress = {}
}

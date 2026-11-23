resource "rso_ingress_route" "web" {
  name = "web"

  routes = [{
    match = "Host(`app.example.com`)"
    services = [{
      external_service = rso_external_service.web.name
      port             = 80
    }]
  }]
}

# Plain HTTP on :80, no certificate.
resource "rso_ingress_route" "web_http" {
  name         = "web-http"
  certificate  = "none"
  entry_points = ["http"]

  routes = [{
    match = "Host(`app.example.com`)"
    services = [{
      external_service = rso_external_service.web.name
      port             = 80
    }]
  }]
}

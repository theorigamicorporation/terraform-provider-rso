resource "rso_external_service" "web" {
  name          = "web"
  external_name = "10.0.0.10"

  ports = [{
    port        = 80
    target_port = 8080
  }]
}

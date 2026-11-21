# A private container registry. Push with:
#   docker login <domain> -u <service account> -p <token>
resource "rso_docker_registry" "images" {
  name = "tf-example-images"
}

output "registry_domain" {
  value = rso_docker_registry.images.domain
}

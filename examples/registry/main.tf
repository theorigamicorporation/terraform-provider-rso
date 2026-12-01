# A private container registry. To push, ask the API for a short-lived user
# name and password (issueDockerRegistryCredentials, or
# `rso registry credentials <name> --push`) and give them to
#   docker login <domain> -u <username> --password-stdin
resource "rso_docker_registry" "images" {
  name = "tf-example-images"
}

output "registry_domain" {
  value = rso_docker_registry.images.domain
}

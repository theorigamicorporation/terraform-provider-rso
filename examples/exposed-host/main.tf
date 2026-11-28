# Publish a host under the tenant's platform domain: the platform routes it,
# obtains its certificate and keeps its DNS record.
variable "host" {
  description = "A name under the tenant's platform domain."
  type        = string
  default     = "tf-example-shop.acme.apps.example.net"
}

variable "target_address" {
  description = "Address in the tenant's private network the host's traffic goes to."
  type        = string
  default     = "198.51.100.10"
}

variable "admin_password" {
  description = "Password visitors sign in with."
  type        = string
  sensitive   = true
  default     = "tf-example-change-me"
}

resource "rso_exposed_host" "shop" {
  host = var.host

  target = {
    address = var.target_address
    port    = 8443
    scheme  = "HTTPS"
    # The target is an address inside the tenant's network, which a
    # certificate rarely names: accept the one it presents.
    insecure_skip_verify = true
  }

  basic_auth = {
    username = "admin"
    password = var.admin_password
  }
}

output "status" {
  value = rso_exposed_host.shop.status
}

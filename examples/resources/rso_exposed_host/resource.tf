# An app under a name of your own.
resource "rso_exposed_host" "www" {
  host   = "www.${rso_domain_verification.own.domain}"
  target = { app = rso_app.web.name }
}

# An address in the tenant's network, under a verified domain of your own.
resource "rso_exposed_host" "shop" {
  host = "shop.${rso_domain_verification.own.domain}"

  target = {
    address              = var.target_address
    port                 = 8443
    scheme               = "HTTPS"
    insecure_skip_verify = true
  }
}

# Where the DNS of the domain is hosted elsewhere, point the host at this.
output "shop_dns_target" {
  value = rso_exposed_host.shop.dns_target
}

# Ask visitors of a host to sign in.
resource "rso_exposed_host" "admin" {
  host = "admin.${rso_domain_verification.own.domain}"

  target = {
    address = var.target_address
    port    = 8080
    scheme  = "HTTP"
  }

  basic_auth = {
    username = "admin"
    password = var.admin_password
  }
}

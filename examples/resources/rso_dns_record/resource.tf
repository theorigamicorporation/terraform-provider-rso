data "rso_dns_zones" "all" {}

resource "rso_dns_record" "shop" {
  zone    = "example.com"
  name    = "shop.example.com"
  type    = "A"
  content = "203.0.113.10"
}

# Point a name at another host name.
resource "rso_dns_record" "www" {
  zone    = "example.com"
  name    = "www.example.com"
  type    = "CNAME"
  content = "shop.example.com"
}

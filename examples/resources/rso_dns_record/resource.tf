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

# In a zone of your own (rso_dns_zone) a record can carry a TTL, in seconds.
# The zones the platform offers use its default and refuse one.
resource "rso_dns_record" "api" {
  zone    = "example.org"
  name    = "api.example.org"
  type    = "A"
  content = "203.0.113.20"
  ttl     = 300
}

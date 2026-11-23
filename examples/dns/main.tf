# A DNS record in a zone the tenant manages.
data "rso_dns_zones" "all" {}

variable "zone" {
  description = "Zone to put the record in; one of data.rso_dns_zones.all.zones."
  type        = string
  default     = "example.com"
}

resource "rso_dns_record" "shop" {
  zone    = var.zone
  name    = "tf-example-shop.${var.zone}"
  type    = "A"
  content = "203.0.113.10"
}

resource "rso_dns_record" "verification" {
  zone    = var.zone
  name    = "tf-example-verify.${var.zone}"
  type    = "TXT"
  content = "site-verification=tf-example"
}

output "zones" {
  value = data.rso_dns_zones.all.zones
}

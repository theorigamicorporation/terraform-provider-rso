data "rso_dns_zones" "all" {}

output "dns_zones" {
  value = data.rso_dns_zones.all.zones
}

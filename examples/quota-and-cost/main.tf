# Check headroom and price before creating anything.
data "rso_quota" "current" {}

data "rso_cost_estimate" "small_vm" {
  instance_vcpu    = 1
  instance_ram_gb  = 2
  instance_disk_gb = 60
}

output "vcpu_remaining" {
  value = data.rso_quota.current.remaining["vcpu"]
}

output "small_vm_monthly" {
  value = "${data.rso_cost_estimate.small_vm.monthly} ${data.rso_cost_estimate.small_vm.currency}"
}

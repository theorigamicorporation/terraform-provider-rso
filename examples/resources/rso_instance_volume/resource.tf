resource "rso_instance_volume" "data" {
  vmid    = rso_instance.db.vmid
  size_gb = 100
}

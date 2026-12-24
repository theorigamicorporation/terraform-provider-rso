resource "rso_instance_backup_schedule" "nightly" {
  vmid      = rso_instance.db.vmid
  name      = "nightly"
  schedule  = "30 2 * * *"
  keep_last = 14
}

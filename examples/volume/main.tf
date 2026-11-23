# A block volume that keeps data across restarts.
resource "rso_volume" "data" {
  name    = "tf-example-data"
  size_gb = 10
}

output "volume_status" {
  value = rso_volume.data.status
}

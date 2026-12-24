# An instance with an additional disk for its data.
data "rso_instance_templates" "all" {}

resource "rso_instance" "db" {
  name           = "tf-example-db"
  template       = data.rso_instance_templates.all.by_name["ubuntu-26.04"]
  cpus           = 1
  memory_mb      = 1024
  root_disk_gb   = 20
  ssh_public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyReplaceMeWithYourOwnPublicKey000 example"
}

# Destroying this deletes the disk and everything on it.
resource "rso_instance_volume" "data" {
  vmid    = rso_instance.db.vmid
  size_gb = 50
}

output "data_device" {
  value = rso_instance_volume.data.device
}

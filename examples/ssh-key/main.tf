# Keep an SSH public key in the tenant's key store and install it on a new
# instance. Only the public half is ever sent: the private key stays with you.
data "rso_instance_templates" "all" {}

variable "ssh_public_key" {
  # The default is a throwaway key so the example runs as it is; replace it with your own.
  description = "Your SSH public key, e.g. the contents of ~/.ssh/id_ed25519.pub."
  type        = string
  default     = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJ/4g7K9F/BjZeVHGb0NYYA8TloE2/4ABewdmjFxga1a tf-example"
}

resource "rso_ssh_key" "laptop" {
  name       = "tf-example-laptop"
  public_key = var.ssh_public_key
}

resource "rso_instance" "vm" {
  name         = "tf-example-keyed-vm"
  template     = data.rso_instance_templates.all.by_name["ubuntu-26.04"]
  cpus         = 1
  memory_mb    = 1024
  root_disk_gb = 20
  ssh_key_ids  = [rso_ssh_key.laptop.id]
}

output "ssh_key_fingerprint" {
  value = rso_ssh_key.laptop.fingerprint
}

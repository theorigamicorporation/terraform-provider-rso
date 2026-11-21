# A key someone already added in the console.
data "rso_ssh_key" "ops" {
  name = "ops"
}

resource "rso_instance" "vm" {
  name        = "web-1"
  template    = "ubuntu-26.04"
  cpus        = 2
  memory_mb   = 4096
  ssh_key_ids = [data.rso_ssh_key.ops.id]
}

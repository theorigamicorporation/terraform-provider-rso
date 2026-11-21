resource "rso_ssh_key" "laptop" {
  name       = "work laptop"
  public_key = file("~/.ssh/id_ed25519.pub")
}

# Only the account that added it can install a personal key.
resource "rso_ssh_key" "ci" {
  name       = "ci"
  public_key = var.ci_public_key
  scope      = "personal"
}

# An app of the marketplace. `rso marketplace apps` lists the apps and plans.
resource "rso_marketplace_instance" "files" {
  app         = "nextcloud"
  plan        = "start"
  admin_email = "admin@example.com"
  slug        = "tf-example-files"
}

output "files_url" {
  value = rso_marketplace_instance.files.url
}

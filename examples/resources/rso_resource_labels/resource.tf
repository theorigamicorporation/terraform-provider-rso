resource "rso_resource_labels" "media" {
  resource_type = "bucket"
  name          = rso_bucket.media.name

  labels = {
    env  = "prod"
    team = "web"
  }
}

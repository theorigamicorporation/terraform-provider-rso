# Every image uploaded under uploads/ announces itself on a queue.
resource "rso_bucket" "media" {
  name = "tf-example-media"
}

resource "rso_queue" "uploads" {
  name = "tf-example-uploads"
}

resource "rso_bucket_notification" "images" {
  bucket     = rso_bucket.media.name
  events     = ["CREATED"]
  key_prefix = "uploads/"
  key_suffix = ".jpg"
  queue      = rso_queue.uploads.name
}

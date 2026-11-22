# Announce every new or removed object under uploads/ on a queue.
resource "rso_bucket_notification" "uploads" {
  bucket     = rso_bucket.media.name
  events     = ["CREATED", "REMOVED"]
  key_prefix = "uploads/"
  queue      = rso_queue.uploads.name
}

# Or fan the events out through a topic.
resource "rso_bucket_notification" "all" {
  bucket      = rso_bucket.media.name
  events      = ["CREATED"]
  topic       = rso_topic.events.name
  routing_key = "storage.media.created"
}

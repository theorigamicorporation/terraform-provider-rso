# Ask a worker to rebuild the search index every night at 03:00 UTC.
resource "rso_scheduled_message" "reindex" {
  name         = "nightly-reindex"
  schedule     = "0 3 * * *"
  queue        = rso_queue.jobs.name
  body         = jsonencode({ task = "reindex" })
  content_type = "application/json"
}

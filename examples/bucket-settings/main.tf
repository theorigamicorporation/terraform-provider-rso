# A bucket that keeps old versions, and one whose objects anyone
# can download. The key of the web site reaches only the second.
resource "rso_bucket" "documents" {
  name       = "tf-example-documents"
  versioning = true
}

resource "rso_bucket" "site" {
  name        = "tf-example-site"
  public_read = true

  cors_rules = [{
    allowed_origins = ["https://www.example.com"]
    allowed_methods = ["GET", "HEAD"]
    max_age_seconds = 3600
  }]
}

resource "rso_bucket_key" "site" {
  name = "tf-example-site"

  buckets = [
    { name = rso_bucket.site.name, access = "WRITE" },
  ]
}

output "site_url" {
  value = rso_bucket.site.public_url
}

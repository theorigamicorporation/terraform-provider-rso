# An S3-compatible bucket and an access key for it.
resource "rso_bucket" "assets" {
  name = "tf-example-assets"
}

resource "rso_bucket_key" "ci" {
  name = "tf-example-ci"
}

# Point any S3 client at these, with path-style addressing. `bucket` is the
# real name on the endpoint (the name above with your tenant's prefix):
#   AWS_DEFAULT_REGION=<region> aws --endpoint-url <endpoint> s3 ls s3://<bucket>/
output "bucket" {
  value = rso_bucket.assets.bucket
}

output "region" {
  value = rso_bucket.assets.region
}

output "endpoint" {
  value = rso_bucket.assets.endpoint
}

output "access_key_id" {
  value = rso_bucket_key.ci.access_key_id
}

output "secret_access_key" {
  value     = rso_bucket_key.ci.secret_access_key
  sensitive = true
}

# A bucket that keeps old versions for a month, and one whose objects anyone
# can download. The key of the web site reaches only the second.
resource "rso_bucket" "documents" {
  name       = "tf-example-documents"
  versioning = true

  lifecycle_rules = [
    { expire_old_versions_after_days = 30, abort_uploads_after_days = 7 },
    { prefix = "tmp/", expire_after_days = 1 },
  ]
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

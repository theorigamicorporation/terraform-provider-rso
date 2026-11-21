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

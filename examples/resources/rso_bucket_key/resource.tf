# A key for every bucket of the tenant.
resource "rso_bucket_key" "ci" {
  name = "tf-example-ci"
}

# A key that reaches one bucket only.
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

output "access_key_id" {
  value = rso_bucket_key.site.access_key_id
}

output "secret_access_key" {
  value     = rso_bucket_key.site.secret_access_key
  sensitive = true
}

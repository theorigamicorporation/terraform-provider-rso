# An app that reads one bucket and writes another, without an access key. The
# S3 libraries in it find their credentials by themselves.
resource "rso_bucket" "uploads" {
  name = "tf-example-uploads"
}

resource "rso_bucket" "templates" {
  name = "tf-example-templates"
}

resource "rso_app" "files" {
  name  = "tf-example-files"
  image = "registry.example.com/shop/files:1.4"

  env = {
    UPLOADS_BUCKET   = rso_bucket.uploads.bucket
    TEMPLATES_BUCKET = rso_bucket.templates.bucket
  }
}

resource "rso_bucket_access" "files" {
  kind = "APP"
  name = rso_app.files.name

  buckets = [
    { name = rso_bucket.uploads.name, access = "WRITE" },
    { name = rso_bucket.templates.name, access = "READ" },
  ]
}

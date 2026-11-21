data "rso_queues" "this" {}

output "queues_http_endpoint" {
  value = data.rso_queues.this.http_endpoint
}

data "rso_ai_models" "all" {}

output "managed_models" {
  value = [for model in data.rso_ai_models.all.models : model.name if model.managed]
}

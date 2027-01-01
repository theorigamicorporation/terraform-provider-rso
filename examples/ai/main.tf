# The models the tenant can run inference on. A managed model is provided by
# the platform and is always available.
data "rso_ai_models" "all" {}

# A static key for the inference API, for a program that cannot sign in. It
# is limited to one family of models and to two million tokens a month, and
# stops working at the end of June.
resource "rso_ai_api_key" "ci" {
  name       = "tf-example-inference"
  models     = ["qwen3"]
  expires_at = "2027-06-30T00:00:00Z"

  monthly_token_limit = 2000000
}

# All keys and users of the tenant together may use this much of one model.
resource "rso_ai_model_token_limit" "qwen" {
  model               = "qwen3:8b"
  monthly_token_limit = 3000000
}

output "managed_models" {
  value = [for model in data.rso_ai_models.all.models : model.name if model.managed]
}

# The key is only available at creation. A client sends it as
# "Authorization: Bearer <key>".
output "inference_api_key" {
  value     = rso_ai_api_key.ci.secret
  sensitive = true
}

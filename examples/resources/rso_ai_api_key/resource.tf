# A static key for the inference API, for a program that cannot sign in. It
# is limited to one family of models and to two million tokens a month, and
# stops working at the end of June.
resource "rso_ai_api_key" "ci" {
  name       = "tf-example-inference"
  models     = ["qwen3"]
  expires_at = "2027-06-30T00:00:00Z"

  monthly_token_limit = 2000000
}

# The key is only available at creation. A client sends it as
# "Authorization: Bearer <key>".
output "inference_api_key" {
  value     = rso_ai_api_key.ci.secret
  sensitive = true
}

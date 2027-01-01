# All keys and users of the tenant together may use this much of one model.
resource "rso_ai_model_token_limit" "qwen" {
  model               = "qwen3:8b"
  monthly_token_limit = 3000000
}

# 0 switches a model off for the tenant.
resource "rso_ai_model_token_limit" "off" {
  model               = "example-large"
  monthly_token_limit = 0
}

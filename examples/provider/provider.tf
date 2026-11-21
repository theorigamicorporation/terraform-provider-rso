terraform {
  required_providers {
    rso = {
      source = "theorigamicorporation/rso"
    }
  }
}

# Credentials come from the environment:
#   RSO_TENANT, RSO_SERVICE_ACCOUNT_NAME, RSO_SERVICE_ACCOUNT_SECRET
provider "rso" {}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The ai example: the models data source and an inference key. A key cannot
// be changed, so every argument replaces it, with a new secret.
func TestAccAIAPIKey(t *testing.T) {
	api := newAccAPI(t)
	var id, secret string
	remember := func(s *terraform.State) error {
		attrs := s.RootModule().Resources["rso_ai_api_key.ci"].Primary.Attributes
		id, secret = attrs["id"], attrs["secret"]
		return nil
	}
	replaced := func(s *terraform.State) error {
		attrs := s.RootModule().Resources["rso_ai_api_key.ci"].Primary.Attributes
		if attrs["id"] == id || attrs["secret"] == secret {
			return fmt.Errorf("the key was not replaced: id %s", attrs["id"])
		}
		return remember(s)
	}
	replace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectResourceAction("rso_ai_api_key.ci", plancheck.ResourceActionReplace),
	}}
	renamed := strings.Replace(example(t, "ai"), `"tf-example-inference"`, `"tf-example-inference-2"`, 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "ai"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("rso_ai_api_key.ci", "id"),
					resource.TestMatchResourceAttr("rso_ai_api_key.ci", "secret", regexp.MustCompile(`^rso_ai_`)),
					resource.TestMatchResourceAttr("rso_ai_api_key.ci", "preview", regexp.MustCompile(`^rso_ai_`)),
					resource.TestCheckResourceAttrSet("rso_ai_api_key.ci", "created_at"),
					resource.TestCheckResourceAttr("rso_ai_api_key.ci", "models.#", "1"),
					resource.TestCheckResourceAttr("rso_ai_api_key.ci", "models.0", "qwen3"),
					resource.TestCheckResourceAttr("rso_ai_api_key.ci", "expires_at", "2027-06-30T00:00:00Z"),
					resource.TestCheckResourceAttrSet("data.rso_ai_models.all", "models.#"),
					remember,
				),
			},
			{
				// Nothing changed: the secret and the rest of the state stay.
				Config: example(t, "ai"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("rso_ai_api_key.ci", plancheck.ResourceActionNoop),
				}},
			},
			{Config: renamed, ConfigPlanChecks: replace, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("rso_ai_api_key.ci", "name", "tf-example-inference-2"), replaced)},
			{
				Config:           strings.Replace(renamed, `models     = ["qwen3"]`, `models     = ["qwen3", "qwen3-coder:30b"]`, 1),
				ConfigPlanChecks: replace,
				Check:            resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr("rso_ai_api_key.ci", "models.#", "2"), replaced),
			},
			{
				// Without the limits: every model, no expiry.
				Config:           "resource \"rso_ai_api_key\" \"ci\" {\n  name = \"tf-example-inference-2\"\n}\n",
				ConfigPlanChecks: replace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("rso_ai_api_key.ci", "models.#"),
					resource.TestCheckNoResourceAttr("rso_ai_api_key.ci", "expires_at"),
					replaced,
				),
			},
		},
	})
	if api != nil && len(api.AIAPIKeyNames()) != 0 {
		t.Fatalf("not revoked: %v", api.AIAPIKeyNames())
	}
}

// A key revoked outside Terraform is gone from the state at the next refresh
// and created again, under the name the revocation freed.
func TestAccAIAPIKeyRevokedElsewhere(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: revokes the key behind the provider's back")
	}
	var id string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "ai"),
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources["rso_ai_api_key.ci"].Primary.ID
					return nil
				},
			},
			{
				PreConfig: func() {
					if !api.RevokeAIAPIKey(id) {
						t.Errorf("no key %q to revoke", id)
					}
				},
				Config: example(t, "ai"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("rso_ai_api_key.ci", plancheck.ResourceActionCreate),
				}},
				Check: func(s *terraform.State) error {
					if now := s.RootModule().Resources["rso_ai_api_key.ci"].Primary.ID; now == id {
						return fmt.Errorf("the revoked key %s is still in the state", id)
					}
					return nil
				},
			},
		},
	})
}

func TestAccAIAPIKeyRefusedInputs(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only")
	}
	config := func(body string) string { return "resource \"rso_ai_api_key\" \"bad\" {\n" + body + "\n}\n" }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config(`name = "Not A Name"`), PlanOnly: true, ExpectError: regexp.MustCompile(`Invalid name`)},
			{Config: config("name = \"ok\"\nexpires_at = \"next week\""), PlanOnly: true, ExpectError: regexp.MustCompile(`Invalid expires_at`)},
			// What only the platform can tell is reported with its field.
			{Config: config("name = \"ok\"\nexpires_at = \"2020-01-01T00:00:00Z\""), ExpectError: regexp.MustCompile(`expiresAt: The expiry must be in the future`)},
			{Config: config("name = \"ok\"\nmodels = [\"not a model\"]"), ExpectError: regexp.MustCompile(`models: Models must be model names`)},
		},
	})
}

// The models data source tells the platform's models from the tenant's.
func TestAccAIModels(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: asserts the models of the fake API")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: example(t, "ai"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.#", "2"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.0.name", "example-large"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.0.managed", "true"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.0.loaded", "true"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.0.status", "READY"),
				resource.TestCheckResourceAttrSet("data.rso_ai_models.all", "models.0.description"),
				resource.TestCheckNoResourceAttr("data.rso_ai_models.all", "models.0.parameter_size"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.0.size", "0"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.0.capabilities.#", "2"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.1.name", "qwen3:8b"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.1.managed", "false"),
				resource.TestCheckNoResourceAttr("data.rso_ai_models.all", "models.1.description"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.1.parameter_size", "8.2B"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.1.quantization", "Q4_K_M"),
				resource.TestCheckResourceAttr("data.rso_ai_models.all", "models.1.size", "5225388164"),
			),
		}},
	})
}

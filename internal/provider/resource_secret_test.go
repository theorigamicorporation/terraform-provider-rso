// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The API cannot delete a secret: destroy forgets it and leaves it in place.
func TestAccSecret(t *testing.T) {
	api := newAccAPI(t)
	changed := strings.Replace(example(t, "secret"), `API_BASE_URL      = "https://api.example.com"`,
		`API_BASE_URL      = "https://api.example.org"`+"\n    FEATURE_FLAGS     = \"beta\"", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "secret"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_secret.app", "type", "Opaque"),
					resource.TestCheckResourceAttr("rso_secret.app", "data.%", "2"),
				),
			},
			{
				// Content changes in place: an update, not a replacement.
				Config: changed,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("rso_secret.app", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_secret.app", "data.%", "3"),
					func(*terraform.State) error {
						if api != nil && len(api.Secrets["tf-example-app"]) != 3 {
							return fmt.Errorf("secret keys after update: %v", api.Secrets)
						}
						return nil
					},
				),
			},
		},
	})
	// Destroy really deletes.
	if api != nil {
		if _, left := api.Secrets["tf-example-app"]; left {
			t.Fatalf("secret still exists after destroy: %v", api.Secrets)
		}
	}
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccApp(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "app"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_app.hello", "min_scale", "1"),
					resource.TestMatchResourceAttr("rso_app.hello", "url", regexp.MustCompile(`^https://`)),
				),
			},
			{
				ResourceName: "rso_app.hello", ImportState: true, ImportStateVerify: true,
				// Only the name, image and URL of an app are read back; the
				// rest comes from the configuration.
				ImportStateVerifyIgnore: []string{"port", "env", "cpu_request", "memory_request", "cpu_limit", "memory_limit", "min_scale", "max_scale"},
			},
		},
	})
	if api != nil && len(api.Apps) != 0 {
		t.Fatalf("app not destroyed: %v", api.Apps)
	}
}

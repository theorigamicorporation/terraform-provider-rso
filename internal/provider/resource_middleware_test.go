// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccMiddleware(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "middleware"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_middleware.to_https", "type", "redirectScheme"),
					resource.TestCheckResourceAttr("rso_middleware.to_https", "redirect_scheme.permanent", "true"),
					resource.TestCheckResourceAttr("rso_middleware.admin_auth", "type", "basicAuth"),
					resource.TestCheckResourceAttr("rso_middleware.strip_api", "strip_prefix.prefixes.0", "/api"),
					resource.TestCheckResourceAttr("rso_ingress_route.admin", "routes.0.middlewares.0", "tf-example-admin-auth"),
				),
			},
			{ResourceName: "rso_middleware.to_https", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_middleware.strip_api", ImportState: true, ImportStateVerify: true},
		},
	})
	if api != nil && len(api.Middlewares) != 0 {
		t.Fatalf("middlewares not destroyed: %v", api.Middlewares)
	}
}

func TestAccMiddlewareNeedsExactlyOneBlock(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "rso_middleware" "both" {
  name            = "both"
  strip_prefix    = { prefixes = ["/a"] }
  redirect_scheme = { scheme = "https" }
}`,
			ExpectError: regexp.MustCompile(`Set exactly one of`),
		}},
	})
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func exposedHostConfig(target, rest string) string {
	return fmt.Sprintf(`
resource "rso_exposed_host" "shop" {
  host   = "tf-example-shop.acme.apps.example.net"
  target = %s
%s
}`, target, rest)
}

func TestAccExposedHost(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: the host is under the fake tenant's platform domain")
	}
	api.PendingReads = 2 // the host is put in place after it was accepted
	const host = "tf-example-shop.acme.apps.example.net"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "exposed-host"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "id", host),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "status", "ACTIVE"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "dns_managed", "true"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "dns_target.#", "0"),
					resource.TestCheckNoResourceAttr("rso_exposed_host.shop", "domain"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "target.insecure_skip_verify", "true"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "basic_auth.username", "admin"),
				),
			},
			{
				// The password is never read back.
				ResourceName: "rso_exposed_host.shop", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"basic_auth"},
			},
			{
				// Another port, in place. Left out, the certificate setting is kept; the sign-in goes with its block.
				Config: exposedHostConfig(`{ address = "198.51.100.10", port = 9443, scheme = "HTTPS" }`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "target.port", "9443"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "target.insecure_skip_verify", "true"),
					resource.TestCheckNoResourceAttr("rso_exposed_host.shop", "basic_auth.username"),
					func(*terraform.State) error {
						if user := api.Exposures[host]["basicAuthUser"]; user != nil {
							return fmt.Errorf("the sign-in was not removed: %v", user)
						}
						return nil
					},
				),
			},
			{
				Config: exposedHostConfig(`{ address = "198.51.100.11", port = 8080, scheme = "HTTP" }`, `  tls = "NONE"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "target.address", "198.51.100.11"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "target.insecure_skip_verify", "false"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "tls", "NONE"),
				),
			},
		},
	})
	if len(api.Exposures) != 0 {
		t.Fatalf("hosts not withdrawn: %v", api.Exposures)
	}
}

func TestAccExposedHostRefusals(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// A new HTTPS target has to say whether its certificate is checked.
				Config:      exposedHostConfig(`{ address = "198.51.100.10", port = 8443, scheme = "HTTPS" }`, ""),
				ExpectError: regexp.MustCompile(`Could not publish the host`),
			},
			{
				Config:      exposedHostConfig(`{ address = "198.51.100.10", port = 8080, scheme = "http" }`, ""),
				ExpectError: regexp.MustCompile(`Invalid value`),
			},
			{
				Config:      exposedHostConfig(`{ address = "198.51.100.10", port = 8080, scheme = "HTTP", insecure_skip_verify = true }`, ""),
				ExpectError: regexp.MustCompile(`insecure_skip_verify is about the certificate`),
			},
			{
				// Not the tenant's name to publish.
				Config: `
resource "rso_exposed_host" "foreign" {
  host   = "shop.example.org"
  target = { address = "198.51.100.10", port = 8080, scheme = "HTTP" }
}`,
				ExpectError: regexp.MustCompile(`Could not publish the host`),
			},
		},
	})
}

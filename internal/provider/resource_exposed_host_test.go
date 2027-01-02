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
			refusedPlan(exposedHostConfig(`{ app = "web", port = 80 }`, ""), "With app, leave port out"),
			refusedPlan(exposedHostConfig(`{ app = "web", insecure_skip_verify = true }`, ""), "With app, leave insecure_skip_verify"),
			refusedPlan(exposedHostConfig(`{ address = "198.51.100.10", port = 80 }`, ""), "scheme is missing"),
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

func TestAccExposedHostForAnApp(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: needs a domain of your own")
	}
	const address, host = "rso_exposed_host.www", "www.example.org"
	config := example(t, "app-domain")
	to := func(target string) string {
		return strings.Replace(config, "{ app = rso_app.web.name }", target, 1)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// The apply ends while the host waits for its DNS.
				Config: config, Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "target.app", "tf-example-web"),
					resource.TestCheckResourceAttr(address, "target.port", "443"),
					resource.TestCheckResourceAttr(address, "status", "PENDING"),
					resource.TestCheckResourceAttr(address, "waiting_for_dns", "true"),
					resource.TestCheckResourceAttr(address, "dns_target.#", "1"),
				),
			},
			{
				PreConfig: func() { api.Change(func() { api.HostDNS[host] = true }) },
				Config:    config, ConfigPlanChecks: planned(address, plancheck.ResourceActionNoop),
				Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(address, "status", "ACTIVE"), resource.TestCheckResourceAttr(address, "waiting_for_dns", "false")),
			},
			{Config: withoutOutputs(config)},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{
				Config: to(`{ address = "198.51.100.10", port = 8080, scheme = "HTTP" }`), ConfigPlanChecks: planned(address, plancheck.ResourceActionUpdate),
				Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckNoResourceAttr(address, "target.app"), resource.TestCheckResourceAttr(address, "target.address", "198.51.100.10")),
			},
			// The platform gives the change up: the next apply tries again.
			{PreConfig: func() { api.Change(func() { api.HostRefused = "Give the sign-in again" }) }, Config: config, ExpectError: regexp.MustCompile("Give the sign-in again")},
			{
				PreConfig: func() { api.Change(func() { api.HostRefused = "" }) },
				Config:    config, ConfigPlanChecks: planned(address, plancheck.ResourceActionUpdate), Check: resource.TestCheckResourceAttr(address, "target.app", "tf-example-web"),
			},
			{Config: to(`{ app = "missing" }`), ExpectError: regexp.MustCompile("no public app")},
		},
	})
}

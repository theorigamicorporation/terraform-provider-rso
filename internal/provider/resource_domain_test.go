// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The example registers a domain, waits for its verification and publishes a
// host under it in one apply. The fake API misses the TXT record once first.
func TestAccDomain(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: verifying a domain needs a real domain and its DNS")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "domain"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_domain.own", "id", "example.org"),
					resource.TestCheckResourceAttr("rso_domain.own", "status", "PENDING"),
					resource.TestCheckResourceAttr("rso_domain.own", "challenge_name", "_rso-challenge.example.org"),
					resource.TestCheckResourceAttrSet("rso_domain.own", "challenge_value"),
					resource.TestCheckResourceAttr("rso_domain_verification.own", "status", "VERIFIED"),
					resource.TestCheckResourceAttrSet("rso_domain_verification.own", "verified_at"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "host", "tf-example-shop.example.org"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "domain", "example.org"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "dns_managed", "false"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "dns_target.0", "edge.example.net"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "tls", "AUTO"),
					resource.TestCheckResourceAttr("rso_exposed_host.shop", "target.insecure_skip_verify", "false"),
				),
			},
			// The import steps start from an empty state, where the outputs have nothing to show.
			{Config: withoutOutputs(example(t, "domain"))},
			{ResourceName: "rso_domain.own", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_domain_verification.own", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_exposed_host.shop", ImportState: true, ImportStateVerify: true},
			{
				// A longer timeout changes nothing on the platform.
				Config: `
resource "rso_domain" "own" {
  domain = "example.org"
}

resource "rso_domain_verification" "own" {
  domain  = rso_domain.own.domain
  timeout = "20m"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_domain.own", "status", "VERIFIED"),
					resource.TestCheckResourceAttr("rso_domain_verification.own", "timeout", "20m"),
				),
			},
		},
	})
	if checks := countOf(api.Requests, "verifyDomain"); checks != 2 {
		t.Fatalf("the domain was checked %d times, want 2: one miss, one hit", checks)
	}
	if len(api.Domains) != 0 || len(api.Exposures) != 0 {
		t.Fatalf("not destroyed: domains %v, hosts %v", api.Domains, api.Exposures)
	}
}

func countOf(requests []string, operation string) int {
	n := 0
	for _, request := range requests {
		if request == operation {
			n++
		}
	}
	return n
}

// A verification that was lost (the TXT record went away) is done again at
// the next apply, with the new challenge.
func TestAccDomainVerificationIsRepeatedWhenLost(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only")
	}
	config := `
resource "rso_domain" "own" {
  domain = "example.org"
}

resource "rso_domain_verification" "own" {
  domain = rso_domain.own.domain
}`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					api.Domains["example.org"]["status"] = "LAPSED"
					api.Domains["example.org"]["challengeValue"] = "rso-verify-another"
				},
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_domain.own", "challenge_value", "rso-verify-another"),
					resource.TestCheckResourceAttr("rso_domain_verification.own", "status", "VERIFIED"),
				),
			},
		},
	})
}

func TestAccDomainVerificationTimesOut(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only")
	}
	api.DomainMisses = 1 << 30 // the record never shows
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "rso_domain" "own" {
  domain = "example.org"
}

resource "rso_domain_verification" "own" {
  domain  = rso_domain.own.domain
  timeout = "1s"
}`,
			ExpectError: regexp.MustCompile(`(?s)Domain not verified yet.*_rso-challenge\.example\.org`),
		}},
	})
	if !slices.Contains(api.Requests, "verifyDomain") {
		t.Fatal("the platform was never asked to look for the record")
	}
}

func TestAccDomainVerificationNeedsARegisteredDomain(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      `resource "rso_domain_verification" "none" { domain = "example.org" }`,
				ExpectError: regexp.MustCompile(`Domain not registered`),
			},
			{
				Config: `
resource "rso_domain_verification" "none" {
  domain  = "example.org"
  timeout = "soon"
}`,
				ExpectError: regexp.MustCompile(`Invalid timeout`),
			},
			{
				Config:      `resource "rso_domain" "shouting" { domain = "Example.ORG." }`,
				ExpectError: regexp.MustCompile(`Invalid name`),
			},
		},
	})
}

// Where the feature is switched off the platform answers NOT_CONFIGURED,
// which gets a diagnostic of its own.
func TestAccDomainOnAPlatformWithoutTheFeature(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only")
	}
	api.NamingOff = true
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      `resource "rso_domain" "own" { domain = "example.org" }`,
				ExpectError: regexp.MustCompile(`(?s)Feature not enabled on this platform.*Could not register the domain`),
			},
			{
				Config:      `resource "rso_domain_verification" "own" { domain = "example.org" }`,
				ExpectError: regexp.MustCompile(`Feature not enabled on this platform`),
			},
			{
				Config: `
resource "rso_exposed_host" "shop" {
  host   = "tf-example-shop.acme.apps.example.net"
  target = { address = "198.51.100.10", port = 8080, scheme = "HTTP" }
}`,
				ExpectError: regexp.MustCompile(`(?s)Feature not enabled on this platform.*Could not publish the host`),
			},
		},
	})
}

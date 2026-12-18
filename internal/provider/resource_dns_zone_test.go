// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccDNSZone(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: a zone of your own needs a real domain")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "dns-zone"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_dns_zone.own", "id", "example.org"),
					resource.TestCheckResourceAttr("rso_dns_zone.own", "status", "PENDING"),
					resource.TestCheckResourceAttr("rso_dns_zone.own", "nameservers.#", "2"),
					resource.TestCheckResourceAttr("rso_dns_zone.own", "nameservers.0", "ns1.dns.example.net"),
					resource.TestCheckResourceAttr("rso_dns_record.challenge", "name", "_rso-challenge.example.org"),
					resource.TestCheckResourceAttr("rso_dns_record.top", "name", "example.org"),
					resource.TestCheckResourceAttr("rso_dns_record.mail", "content", "10 mail.example.org"),
					resource.TestCheckNoResourceAttr("rso_dns_record.mail", "ttl"),
					resource.TestCheckResourceAttr("rso_dns_record.www", "ttl", "300"),
				),
			},
			// The import steps start from an empty state, where the output has nothing to show.
			{Config: withoutOutputs(example(t, "dns-zone"))},
			{ResourceName: "rso_dns_zone.own", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_dns_record.mail", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_dns_record.www", ImportState: true, ImportStateVerify: true},
			{
				// The delegation was seen: the status follows, nothing is planned.
				PreConfig: func() { api.Zones["example.org"]["status"] = "ACTIVE" },
				Config:    example(t, "dns-zone"),
				Check:     resource.TestCheckResourceAttr("rso_dns_zone.own", "status", "ACTIVE"),
			},
		},
	})
	// Destroy takes the records first, then the zone, then the domain.
	if len(api.DNSRecords) != 0 || len(api.Zones) != 0 || len(api.Domains) != 0 {
		t.Fatalf("not destroyed: records %v, zones %v, domains %v", api.DNSRecords, api.Zones, api.Domains)
	}
}

func TestAccDNSZoneNeedsAVerifiedDomain(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "rso_domain" "own" {
  domain = "example.org"
}

resource "rso_dns_zone" "own" {
  domain = rso_domain.own.domain
}`,
			ExpectError: regexp.MustCompile(`Could not create the DNS zone`),
		}},
	})
}

// A zone the platform offers to every tenant is not one to manage.
func TestAccDNSZoneImportOfAnOfferedZoneIsAnError(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: withoutOutputs(example(t, "dns-zone"))},
			{
				ResourceName:  "rso_dns_zone.own",
				ImportState:   true,
				ImportStateId: "example.com",
				ExpectError:   regexp.MustCompile(`Not a zone of your own`),
			},
		},
	})
}

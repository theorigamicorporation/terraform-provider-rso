// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: MIT

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccDNS(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: DNS management needs a zone of the tenant")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "dns"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.rso_dns_zones.all", "available", "true"),
					resource.TestCheckResourceAttr("data.rso_dns_zones.all", "zones.0", "example.com"),
					resource.TestCheckResourceAttrSet("rso_dns_record.shop", "id"),
					resource.TestCheckResourceAttr("rso_dns_record.shop", "name", "tf-example-shop.example.com"),
					resource.TestCheckResourceAttr("rso_dns_record.verification", "type", "TXT"),
				),
			},
			{ResourceName: "rso_dns_record.shop", ImportState: true, ImportStateVerify: true},
			{
				// The content changes in place: the record keeps its id.
				Config: example(t, "dns") + `
resource "rso_dns_record" "moved" {
  zone    = var.zone
  name    = "tf-example-moved.${var.zone}"
  type    = "A"
  content = "203.0.113.20"
}`,
				Check: resource.TestCheckResourceAttr("rso_dns_record.moved", "content", "203.0.113.20"),
			},
			{
				Config: example(t, "dns") + `
resource "rso_dns_record" "moved" {
  zone    = var.zone
  name    = "tf-example-moved.${var.zone}"
  type    = "A"
  content = "203.0.113.21"
}`,
				Check: resource.TestCheckResourceAttr("rso_dns_record.moved", "content", "203.0.113.21"),
			},
		},
	})
	if len(api.DNSRecords) != 0 {
		t.Fatalf("records not destroyed: %v", api.DNSRecords)
	}
}

func TestAccDNSRecordOutsideZoneIsAnError(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "rso_dns_record" "foreign" {
  zone    = "example.com"
  name    = "shop.example.org"
  type    = "A"
  content = "203.0.113.10"
}`,
			ExpectError: regexp.MustCompile(`Could not create the DNS record`),
		}},
	})
}

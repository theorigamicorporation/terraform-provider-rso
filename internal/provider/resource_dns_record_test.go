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

// ownZoneRecord is a zone of the tenant's own with one record in it; ttl is
// the record's ttl line, or empty.
func ownZoneRecord(ttl string) string {
	return `
resource "rso_domain" "own" {
  domain = "example.org"
}

resource "rso_domain_verification" "own" {
  domain = rso_domain.own.domain
}

resource "rso_dns_zone" "own" {
  domain = rso_domain_verification.own.domain
}

resource "rso_dns_record" "api" {
  zone    = rso_dns_zone.own.domain
  name    = "api.example.org"
  type    = "A"
  content = "203.0.113.20"
  ` + ttl + `
}`
}

func TestAccDNSRecordTTL(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: a ttl needs a zone of your own")
	}
	action := func(want plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("rso_dns_record.api", want)}}
	}
	var first string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// Without a ttl the platform's default applies: null, and it stays so.
				Config: ownZoneRecord(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("rso_dns_record.api", "ttl"),
					resource.TestCheckResourceAttrWith("rso_dns_record.api", "id", func(id string) error { first = id; return nil }),
				),
			},
			{Config: ownZoneRecord(""), ConfigPlanChecks: action(plancheck.ResourceActionNoop)},
			{
				// The platform cannot change a ttl: the record is replaced.
				Config:           ownZoneRecord("ttl = 300"),
				ConfigPlanChecks: action(plancheck.ResourceActionReplace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_dns_record.api", "ttl", "300"),
					resource.TestCheckResourceAttrWith("rso_dns_record.api", "id", func(id string) error {
						if id == first {
							return fmt.Errorf("the record was not replaced: %s", id)
						}
						return nil
					}),
				),
			},
			{
				// The content still changes in place and the ttl stays.
				Config:           strings.Replace(ownZoneRecord("ttl = 300"), "203.0.113.20", "203.0.113.21", 1),
				ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
				Check:            resource.TestCheckResourceAttr("rso_dns_record.api", "ttl", "300"),
			},
			{
				Config:           strings.Replace(ownZoneRecord("ttl = 3600"), "203.0.113.20", "203.0.113.21", 1),
				ConfigPlanChecks: action(plancheck.ResourceActionReplace),
				Check:            resource.TestCheckResourceAttr("rso_dns_record.api", "ttl", "3600"),
			},
			{
				// Taking the ttl out of the configuration keeps the one the record has.
				Config:           strings.Replace(ownZoneRecord(""), "203.0.113.20", "203.0.113.21", 1),
				ConfigPlanChecks: action(plancheck.ResourceActionNoop),
				Check:            resource.TestCheckResourceAttr("rso_dns_record.api", "ttl", "3600"),
			},
		},
	})
	if len(api.DNSRecords) != 0 {
		t.Fatalf("records not destroyed: %v", api.DNSRecords)
	}
}

func TestAccDNSRecordTTLOutOfRangeIsAnError(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	steps := []resource.TestStep{}
	for _, ttl := range []string{"ttl = 59", "ttl = 86401"} {
		steps = append(steps, resource.TestStep{
			Config: ownZoneRecord(ttl), PlanOnly: true,
			ExpectError: regexp.MustCompile(`ttl is a number of seconds from 60 to 86400`),
		})
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: steps})
}

// A zone the platform offers keeps the platform's default: the API refuses a
// ttl there, and its reason is what the user reads.
func TestAccDNSRecordTTLInAnOfferedZoneIsAnError(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "rso_dns_record" "shop" {
  zone    = "example.com"
  name    = "tf-example-shop.example.com"
  type    = "A"
  content = "203.0.113.10"
  ttl     = 300
}`,
			ExpectError: regexp.MustCompile(`Could not create the DNS record:[\s\S]*ttl:\s+The\s+time\s+to\s+live\s+can\s+only\s+be\s+set\s+in\s+a\s+zone\s+of\s+your\s+own`),
		}},
	})
	if len(api.DNSRecords) != 0 {
		t.Fatalf("a refused record was kept: %v", api.DNSRecords)
	}
}

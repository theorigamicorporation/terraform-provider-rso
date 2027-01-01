// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccQuotaAndCost(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "quota-and-cost"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.rso_quota.current", "limit.vcpu"),
					resource.TestCheckResourceAttrSet("data.rso_quota.current", "default_limit.vcpu"),
					resource.TestCheckResourceAttrSet("data.rso_quota.current", "automatic_up_to.vcpu"),
					resource.TestCheckResourceAttrSet("data.rso_cost_estimate.small_vm", "monthly"),
				),
			},
		},
	})
}

func TestAccQuotaExceededSurfacesAsAPlanError(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `resource "rso_instance" "big" {
  name      = "big"
  template  = "ubuntu-26.04"
  cpus      = 128
  memory_mb = 1024
}`,
			ExpectError: regexp.MustCompile(`QUOTA_EXCEEDED`),
		}},
	})
}

// A quota whose every raise waits for approval has no automatic limit.
func TestAccQuotaAutomatic(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `data "rso_quota" "q" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.rso_quota.q", "automatic_up_to.vcpu", "32"),
				resource.TestCheckResourceAttr("data.rso_quota.q", "default_limit.vms", "10"),
				resource.TestCheckNoResourceAttr("data.rso_quota.q", "automatic_up_to.vms"),
			),
		}},
	})
}

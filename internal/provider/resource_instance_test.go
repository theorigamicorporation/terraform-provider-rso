// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccInstance(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "instance"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("rso_instance.vm", "vmid"),
					resource.TestCheckResourceAttr("rso_instance.vm", "cpus", "1"),
					resource.TestCheckResourceAttr("rso_instance.vm", "memory_mb", "1024"),
				),
			},
		},
	})
	if api != nil && len(api.VMs) != 0 {
		t.Fatalf("instance not destroyed: %v", api.VMs)
	}
}

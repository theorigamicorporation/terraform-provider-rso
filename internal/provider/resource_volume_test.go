// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccVolume(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "volume"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_volume.data", "name", "tf-example-data"),
					resource.TestCheckResourceAttr("rso_volume.data", "size_gb", "10"),
					resource.TestCheckResourceAttrSet("rso_volume.data", "status"),
				),
			},
			{ResourceName: "rso_volume.data", ImportState: true, ImportStateVerify: true},
		},
	})
	if api != nil && len(api.Volumes) != 0 {
		t.Fatalf("volume not destroyed: %v", api.Volumes)
	}
}

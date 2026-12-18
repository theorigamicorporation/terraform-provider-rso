// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccRegistry(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "registry"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_docker_registry.images", "name", "tf-example-images"),
					resource.TestCheckResourceAttrSet("rso_docker_registry.images", "domain"),
					resource.TestCheckResourceAttr("rso_docker_registry.images", "status", "READY"),
				),
			},
			{ResourceName: "rso_docker_registry.images", ImportState: true, ImportStateVerify: true},
		},
	})
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccPostgres(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "postgres"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_postgres_cluster.db", "instances", "2"),
					resource.TestCheckResourceAttr("rso_postgres_cluster.db", "storage_size", "5Gi"),
					resource.TestMatchResourceAttr("rso_postgres_cluster.db", "host", regexp.MustCompile(`^tf-example-db-rw\.`)),
				),
			},
			{
				ResourceName: "rso_postgres_cluster.db", ImportState: true, ImportStateVerify: true,
				// Requests and limits are not read back.
				ImportStateVerifyIgnore: []string{"cpu_request", "memory_request", "cpu_limit", "memory_limit"},
			},
		},
	})
}

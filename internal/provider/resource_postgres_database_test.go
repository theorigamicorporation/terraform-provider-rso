// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestAccPostgresDatabase(t *testing.T) {
	api := newAccAPI(t)
	dropOnDestroy := strings.Replace(example(t, "postgres-database"), `name    = "tf-example-reports"`,
		`name    = "tf-example-reports"`+"\n  reclaim_policy = \"delete\"", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "postgres-database"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_postgres_database.reports", "id", "tf-example-dbs/tf-example-reports"),
					resource.TestCheckResourceAttr("rso_postgres_database.reports", "owner", "app"),
					resource.TestCheckResourceAttr("rso_postgres_database.reports", "reclaim_policy", "retain"),
				),
			},
			{ResourceName: "rso_postgres_database.reports", ImportState: true, ImportStateVerify: true},
			{
				// The reclaim policy changes in place; with "delete" the destroy
				// below also drops the data, so a live run leaves nothing behind.
				Config: dropOnDestroy,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("rso_postgres_database.reports", plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr("rso_postgres_database.reports", "reclaim_policy", "delete"),
			},
		},
	})
	if api != nil && len(api.Databases) != 0 {
		t.Fatalf("database still exists after destroy: %v", api.Databases)
	}
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The access example: a custom role and labels on a queue.
func TestAccAccess(t *testing.T) {
	api := newAccAPI(t)
	changed := strings.Replace(example(t, "access"), `permissions = ["queues.read", "queues.publish"]`, `permissions = ["queues.read", "queues.publish", "queues.consume"]`, 1)
	changed = strings.Replace(changed, `team = "orders"`, `team = "checkout"`, 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "access"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_iam_role.publisher", "permissions.#", "2"),
					resource.TestCheckResourceAttr("rso_resource_labels.orders", "id", "queue/tf-example-access-orders"),
					resource.TestCheckResourceAttr("rso_resource_labels.orders", "labels.env", "prod"),
				),
			},
			{ResourceName: "rso_iam_role.publisher", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_resource_labels.orders", ImportState: true, ImportStateVerify: true},
			{
				Config: changed,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_iam_role.publisher", "permissions.#", "3"),
					resource.TestCheckResourceAttr("rso_resource_labels.orders", "labels.team", "checkout"),
					func(*terraform.State) error {
						if api != nil && api.Labels["queue/tf-example-access-orders"]["team"] != "checkout" {
							return fmt.Errorf("labels on the platform: %v", api.Labels)
						}
						return nil
					},
				),
			},
		},
	})
	if api != nil && (len(api.Roles) != 0 || len(api.Labels) != 0) {
		t.Fatalf("not destroyed: %v %v", api.Roles, api.Labels)
	}
}

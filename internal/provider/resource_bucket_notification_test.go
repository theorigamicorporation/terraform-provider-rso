// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccBucketNotification(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "bucket-notification"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("rso_bucket_notification.images", "id"),
					resource.TestCheckResourceAttr("rso_bucket_notification.images", "events.#", "1"),
					resource.TestCheckResourceAttr("rso_bucket_notification.images", "key_suffix", ".jpg"),
					resource.TestCheckNoResourceAttr("rso_bucket_notification.images", "topic"),
				),
			},
			{
				ResourceName: "rso_bucket_notification.images", ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs := s.RootModule().Resources["rso_bucket_notification.images"]
					return fmt.Sprintf("%s/%s", rs.Primary.Attributes["bucket"], rs.Primary.ID), nil
				},
			},
		},
	})
	if api != nil && len(api.Notifications) != 0 {
		t.Fatalf("notification not destroyed: %v", api.Notifications)
	}
}

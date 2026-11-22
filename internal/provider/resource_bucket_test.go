// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccObjectStorage(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "object-storage"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_bucket.assets", "name", "tf-example-assets"),
					resource.TestMatchResourceAttr("rso_bucket.assets", "bucket", regexp.MustCompile(`-tf-example-assets$`)),
					resource.TestMatchResourceAttr("rso_bucket.assets", "endpoint", regexp.MustCompile(`^https://`)),
					resource.TestCheckResourceAttrSet("rso_bucket_key.ci", "access_key_id"),
					resource.TestCheckResourceAttrSet("rso_bucket_key.ci", "secret_access_key"),
				),
			},
		},
	})
	if api != nil && (len(api.Buckets) != 0 || len(api.BucketKeys) != 0) {
		t.Fatalf("object storage not destroyed: %v %v", api.Buckets, api.BucketKeys)
	}
}

func TestAccBucketImport(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `resource "rso_bucket" "b" {
  name = "imported"
}`},
			{ResourceName: "rso_bucket.b", ImportState: true, ImportStateVerify: true},
		},
	})
}

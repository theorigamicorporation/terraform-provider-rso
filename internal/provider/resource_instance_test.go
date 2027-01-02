// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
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

func TestAccInstanceFromImage(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	config := func(source string) string {
		return "resource \"rso_instance\" \"i\" {\n  name = \"copy\"\n  cpus = 1\n  memory_mb = 1024\n" + source + "\n}\n"
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(config(""), "exactly one of template and image_id"),
			refusedPlan(config("template = \"ubuntu-26.04\"\nimage_id = 9001"), "exactly one of template and image_id"),
			{Config: config("image_id = 9001"), Check: resource.TestCheckResourceAttr("rso_instance.i", "image_id", "9001")},
		},
	})
}

// The platform forgot the task: the instance is taken when it is there, and
// one that is not there is not reported as created.
func TestAccInstanceTaskForgotten(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	api.ForgetTasks = true
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PreConfig: func() { api.Change(func() { api.LoseInstances = true }) }, Config: anInstance("web"), ExpectError: regexp.MustCompile("as far as is known")},
			{PreConfig: func() { api.Change(func() { api.LoseInstances = false }) }, Config: anInstance("web"), Check: resource.TestCheckResourceAttrSet("rso_instance.web", "vmid")},
		},
	})
}

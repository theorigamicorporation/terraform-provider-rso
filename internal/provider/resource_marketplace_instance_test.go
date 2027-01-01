// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestAccMarketplaceInstance(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: an installed app is billed and its data is kept")
	}
	const address = "rso_marketplace_instance.files"
	config := func(app, plan, rest string) string {
		return "resource \"rso_marketplace_instance\" \"files\" {\n  app = \"" + app + "\"\n  plan = \"" + plan + "\"\n  admin_email = \"admin@example.com\"\n" + rest + "\n}\n"
	}
	update := planned(address, plancheck.ResourceActionUpdate)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(config("nextcloud", "start", `slug = "-no"`), "Invalid slug"),
			refusedPlan(config("nextcloud", "start", `timeout = "soon"`), "(?i)timeout"),
			{Config: example(t, "marketplace"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "state", "ACTIVE"), resource.TestMatchResourceAttr(address, "url", regexp.MustCompile(`^https://tf-example-files\.`)))},
			{Config: withoutOutputs(example(t, "marketplace"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{Config: config("nextcloud", "team", "custom_domains = [\"files.example.org\"]"), ConfigPlanChecks: update,
				Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(address, "plan", "team"), resource.TestCheckResourceAttr(address, "slug", "tf-example-files"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{Config: config("nextcloud", "team", "custom_domains = [\"cloud.example.org\"]"), ConfigPlanChecks: update},
			{Config: config("nextcloud", "team", ""), ConfigPlanChecks: update, Check: resource.TestCheckNoResourceAttr(address, "custom_domains.#")},
			// Terminated in the console: it is gone for Terraform, and a new one is installed.
			{PreConfig: func() {
				api.Change(func() {
					for _, instance := range api.Marketplace {
						if hosts, _ := instance["customDomains"].([]any); len(hosts) != 0 {
							t.Errorf("still attached: %v", hosts)
						}
						instance["state"] = "TERMINATED"
					}
				})
			}, Config: config("nextcloud", "team", ""), ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate)},
			{PreConfig: func() { api.Change(func() { api.MarketplaceFails = "no room" }) }, Config: config("forgejo", "start", ""), ExpectError: regexp.MustCompile("no room")},
		},
	})
	for id, instance := range api.Marketplace {
		if instance["state"] != "TERMINATED" {
			t.Errorf("%s was not terminated: %v", id, instance["state"])
		}
	}
}

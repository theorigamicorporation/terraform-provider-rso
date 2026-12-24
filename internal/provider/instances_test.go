// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// anInstance is an instance to hang things on; the fake API numbers them
// from 1001.
func anInstance(name string) string {
	return fmt.Sprintf(`
resource "rso_instance" "%[1]s" {
  name           = "%[1]s"
  template       = "ubuntu-26.04"
  cpus           = 1
  memory_mb      = 1024
  root_disk_gb   = 20
  ssh_public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyReplaceMeWithYourOwnPublicKey000 example"
}
`, name)
}

// refusedPlan is a step whose plan has to fail with an error.
func refusedPlan(config, pattern string) resource.TestStep {
	return resource.TestStep{Config: config, PlanOnly: true, ExpectError: regexp.MustCompile(pattern)}
}

// planned is the check that a step plans an action for a resource.
func planned(address string, action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)}}
}

// firewall, backup schedule and alert rule in one configuration.
func TestAccInstanceProtection(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "instance-protection"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_instance_firewall.web", "enabled", "true"),
					resource.TestCheckResourceAttr("rso_instance_firewall.web", "policy_in", "DROP"),
					resource.TestCheckResourceAttr("rso_instance_firewall.web", "policy_out", "ACCEPT"),
					resource.TestCheckResourceAttr("rso_instance_firewall.web", "rules.#", "3"),
					resource.TestCheckResourceAttr("rso_instance_firewall.web", "rules.0.destination_ports", "22"),
					resource.TestCheckResourceAttr("rso_instance_firewall.web", "rules.2.protocol", "ICMP"),
					resource.TestCheckResourceAttr("rso_instance_backup_schedule.nightly", "enabled", "true"),
					resource.TestCheckResourceAttrSet("rso_instance_backup_schedule.nightly", "id"),
					resource.TestCheckResourceAttr("rso_metric_alert_rule.web_cpu", "threshold", "90"),
				),
			},
			{ResourceName: "rso_instance_firewall.web", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_instance_backup_schedule.nightly", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: func(s *terraform.State) (string, error) {
				attributes := s.RootModule().Resources["rso_instance_backup_schedule.nightly"].Primary.Attributes
				return attributes["vmid"] + "/" + attributes["name"], nil
			}},
			{ResourceName: "rso_instance_backup_schedule.nightly", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: func(s *terraform.State) (string, error) {
				attributes := s.RootModule().Resources["rso_instance_backup_schedule.nightly"].Primary.Attributes
				return attributes["vmid"] + "/" + attributes["id"], nil
			}},
			{ResourceName: "rso_metric_alert_rule.web_cpu", ImportState: true, ImportStateVerify: true},
		},
	})
	if api != nil && len(api.BackupSchedules)+len(api.AlertRules) != 0 {
		t.Fatalf("not destroyed: %v, %v", api.BackupSchedules, api.AlertRules)
	}
}

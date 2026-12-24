// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func backupConfig(name, schedule, rest string) string {
	return anInstance("db") + fmt.Sprintf(`
resource "rso_instance_backup_schedule" "b" {
  vmid     = rso_instance.db.vmid
  name     = %q
  schedule = %q
  %s
}
`, name, schedule, rest)
}

func TestAccInstanceBackupSchedule(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_instance_backup_schedule.b"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(backupConfig("nightly", "*/30 * * * *", ""), "at most one run every 60"),
			refusedPlan(backupConfig("nightly", "0 0 31 2 *", ""), "never runs"),
			refusedPlan(backupConfig("-nightly", "0 0 * * *", ""), "Invalid name"),
			refusedPlan(backupConfig("nightly", "0 0 * * *", "keep_last = 31"), "1 to 30"),
			// The spacing of the expression is the user's own.
			{Config: backupConfig("nightly", "30  2 * * *", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "schedule", "30  2 * * *"), resource.TestCheckResourceAttr(address, "keep_last", "7"))},
			{Config: backupConfig("weekly 1", "0 3 * * 7", "keep_last = 30\n enabled = false"), ConfigPlanChecks: planned(address, plancheck.ResourceActionUpdate),
				Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(address, "name", "weekly 1"),
					resource.TestCheckResourceAttr(address, "keep_last", "30"), resource.TestCheckResourceAttr(address, "enabled", "false"))},
			{
				PreConfig: func() { api.Change(func() { clear(api.BackupSchedules) }) },
				Config:    backupConfig("nightly", "30 2 * * *", ""), ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate),
			},
			{
				// An empty list of a platform without the feature is no answer.
				PreConfig: func() { api.Change(func() { api.BackupSchedulesOff = true }) },
				Config:    backupConfig("nightly", "30 2 * * *", ""), ExpectError: regexp.MustCompile("Feature not enabled"),
			},
			{PreConfig: func() { api.Change(func() { api.BackupSchedulesOff = false }) }, Config: backupConfig("nightly", "30 2 * * *", "")},
			{ResourceName: address, ImportState: true, ImportStateId: "nightly", ExpectError: regexp.MustCompile("Invalid import id")},
			{ResourceName: address, ImportState: true, ImportStateId: "1001/other", ExpectError: regexp.MustCompile("(?i)non-existent")},
		},
	})
}

func alertConfig(kind, id, metric, threshold, minutes string) string {
	return fmt.Sprintf(`
resource "rso_metric_alert_rule" "a" {
  name             = "tf example"
  kind             = %q
  resource_id      = %q
  metric           = %q
  threshold        = %s
  duration_minutes = %s
}
`, kind, id, metric, threshold, minutes)
}

func TestAccMetricAlertRule(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_metric_alert_rule.a"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(alertConfig("INSTANCE", "1001", "CPU_PERCENT", "90", "5"), "is not one of APP"),
			refusedPlan(alertConfig("VM", "1001", "DISK_PERCENT", "90", "5"), "not a metric of the kind"),
			refusedPlan(alertConfig("VM", "web", "CPU_PERCENT", "90", "5"), "vmid of"),
			refusedPlan(alertConfig("VOLUME", "Data", "DISK_PERCENT", "90", "5"), "name of"),
			refusedPlan(alertConfig("APP", "web", "CPU_PERCENT", "101", "5"), "1 to 100"),
			refusedPlan(alertConfig("APP", "web", "ERROR_RATE_PERCENT", "0", "5"), "0.1 to 100"),
			refusedPlan(alertConfig("APP", "web", "CPU_PERCENT", "90", "61"), "1 to 60"),
			{Config: alertConfig("APP", "web", "LATENCY_P95_SECONDS", "0.25", "5"), Check: resource.TestCheckResourceAttr(address, "threshold", "0.25")},
			{Config: alertConfig("POSTGRES", "main", "RESTARTS", "0", "60"), ConfigPlanChecks: planned(address, plancheck.ResourceActionUpdate),
				Check: resource.TestCheckResourceAttr(address, "threshold", "0")},
			{
				PreConfig: func() { api.Change(func() { clear(api.AlertRules) }) },
				Config:    alertConfig("VM", "1001", "CPU_PERCENT", "90", "5"), ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate),
			},
		},
	})
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccScheduledJob(t *testing.T) {
	api := newAccAPI(t)
	suspended := strings.Replace(example(t, "scheduled-job"), `memory_mb = 128`, "memory_mb = 256\n  suspended = true", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "scheduled-job"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_scheduled_job.report", "schedule", "30 2 * * *"),
					resource.TestCheckResourceAttr("rso_scheduled_job.report", "concurrency", "FORBID"),
					resource.TestCheckResourceAttr("rso_scheduled_job.report", "suspended", "false"),
					resource.TestCheckResourceAttr("rso_scheduled_job.report", "env.0.name", "REPORT_FORMAT"),
					// Defaults the platform chose.
					resource.TestCheckResourceAttrSet("rso_scheduled_job.report", "timeout_seconds"),
					resource.TestCheckResourceAttrSet("rso_scheduled_job.report", "retries"),
				),
			},
			{ResourceName: "rso_scheduled_job.report", ImportState: true, ImportStateVerify: true},
			{
				Config: suspended,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_scheduled_job.report", "memory_mb", "256"),
					resource.TestCheckResourceAttr("rso_scheduled_job.report", "suspended", "true"),
					func(*terraform.State) error {
						if api != nil && api.Jobs["tf-example-report"]["suspended"] != true {
							return fmt.Errorf("job on the platform: %v", api.Jobs["tf-example-report"])
						}
						return nil
					},
				),
			},
		},
	})
	if api != nil && len(api.Jobs) != 0 {
		t.Fatalf("job not destroyed: %v", api.Jobs)
	}
}

func TestAccScheduledJobBadSchedule(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      strings.Replace(example(t, "scheduled-job"), `"30 2 * * *"`, `"nightly"`, 1),
			ExpectError: regexp.MustCompile(`five-field cron`),
		}},
	})
}

// An empty value is a value: it must not read back as none, which would show
// as a change in every plan. A variable without any value stays without one.
func TestAccScheduledJobEmptyValue(t *testing.T) {
	newAccAPI(t)
	config := `
resource "rso_scheduled_job" "j" {
  name      = "tf-example-empty"
  image     = "docker.io/library/busybox:stable"
  cpu       = 0.1
  memory_mb = 64
  schedule  = "0 3 * * *"
  env       = [{ name = "EMPTY", value = "" }, { name = "NONE" }, { name = "KEY", secret_name = "s", secret_key = "k" }]
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{RefreshState: true},
			{Config: config, PlanOnly: true, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("rso_scheduled_job.j", "env.0.value", ""),
				resource.TestCheckNoResourceAttr("rso_scheduled_job.j", "env.1.value"),
				resource.TestCheckNoResourceAttr("rso_scheduled_job.j", "env.2.value"))},
		},
	})
}

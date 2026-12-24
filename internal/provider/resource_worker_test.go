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

func workerConfig(arguments string) string {
	return fmt.Sprintf(`
resource "rso_worker" "w" {
  name      = "tf-example"
  image     = "registry.example.com/shop/mailer:1.4"
  cpu       = 0.25
  memory_mb = 256
  %s
}
`, arguments)
}

func TestAccWorkerExample(t *testing.T) {
	api := newAccAPI(t)
	const address = "rso_worker.mailer"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: example(t, "worker"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "replicas", "2"), resource.TestCheckResourceAttr(address, "paused", "false"),
				resource.TestCheckResourceAttr(address, "env.1.secret_key", "AMQP_URL"), resource.TestCheckNoResourceAttr(address, "env.1.value"),
				resource.TestCheckResourceAttr(address, "health_check.interval_seconds", "60"),
				resource.TestCheckResourceAttr(address, "health_check.failure_threshold", "3"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
		},
	})
	if api != nil && len(api.Workers) != 0 {
		t.Fatalf("worker not destroyed: %v", api.Workers)
	}
}

func TestAccWorkerLife(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_worker.w"
	update, none := planned(address, plancheck.ResourceActionUpdate), planned(address, plancheck.ResourceActionNoop)
	// holds checks fields of the worker on the platform, and how often its
	// definition was sent.
	holds := func(sent int, want map[string]any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if n := api.Asked("updateWorker"); n != sent {
				return fmt.Errorf("the definition was sent %d times, want %d", n, sent)
			}
			for field, value := range want {
				if got := fmt.Sprint(api.Workers["tf-example"][field]); got != fmt.Sprint(value) {
					return fmt.Errorf("%s is %s, want %v", field, got, value)
				}
			}
			return nil
		}
	}
	console := func(field string, value any) func() {
		return func() { api.Change(func() { api.Workers["tf-example"][field] = value }) }
	}
	full := `
  replicas     = 3
  command      = ["/app/mailer"]
  env          = [{ name = "EMPTY", value = "" }, { name = "LEVEL", value = "info" }]
  health_check = { command = ["/ok"], start_delay_seconds = 0 }
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: workerConfig(""), Check: holds(0, map[string]any{"replicas": 1, "paused": false, "healthCheck": nil})},
			{Config: workerConfig(full), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(holds(1, map[string]any{"replicas": 3}),
				resource.TestCheckResourceAttr(address, "env.0.value", ""), resource.TestCheckResourceAttr(address, "health_check.start_delay_seconds", "0"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			// One update says both what it is and whether it runs.
			{Config: workerConfig(full + "paused = true"), ConfigPlanChecks: update, Check: holds(2, map[string]any{"paused": true, "replicas": 3})},
			{Config: workerConfig("paused = true\nargs = [\"a\"]"), ConfigPlanChecks: update,
				Check: holds(3, map[string]any{"paused": true, "replicas": 1, "args": "[a]", "command": "[]", "env": "[]", "healthCheck": nil})},
			// Paused in the console, or started there: the plan says so.
			{PreConfig: console("paused", false), Config: workerConfig("paused = true\nargs = [\"a\"]"), ConfigPlanChecks: update, Check: holds(4, map[string]any{"paused": true})},
			{Config: workerConfig(""), ConfigPlanChecks: update, Check: holds(5, map[string]any{"paused": false, "args": "[]"})},
			// What was added in the console shows, and goes with the apply.
			{PreConfig: console("healthCheck", map[string]any{"command": []any{"/other"}, "intervalSeconds": 30, "timeoutSeconds": 5, "failureThreshold": 3, "startDelaySeconds": 10}),
				Config: workerConfig(""), ConfigPlanChecks: update, Check: holds(6, map[string]any{"healthCheck": nil})},
			{PreConfig: console("env", []any{map[string]any{"name": "X", "value": "1", "secretName": nil, "secretKey": nil}}),
				Config: workerConfig(""), ConfigPlanChecks: update, Check: holds(7, map[string]any{"env": "[]"})},
			// What the platform counts is no drift; nor are empty lists.
			{PreConfig: console("restarts", 7), Config: workerConfig(""), ConfigPlanChecks: none},
			{Config: workerConfig("args = []\nenv = []\nimage_pull_secrets = []")},
			{Config: workerConfig("args = []\nenv = []\nimage_pull_secrets = []"), ConfigPlanChecks: none},
			{PreConfig: func() { api.Change(func() { clear(api.Workers) }) }, Config: workerConfig(""), ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate)},
		},
	})
}

// One request makes a paused worker, and one changes it and lets it run.
func TestAccWorkerCreatedPaused(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	paused := func(value string) resource.TestCheckFunc {
		return resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr("rso_worker.w", "paused", value), func(*terraform.State) error {
			if got := fmt.Sprint(api.Workers["tf-example"]["paused"]); got != value || api.Asked("setWorkerPaused") != 0 {
				return fmt.Errorf("paused is %s, want %s; asked %d times for the pause alone", got, value, api.Asked("setWorkerPaused"))
			}
			return nil
		})
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: workerConfig("paused = true"), Check: paused("true")},
			{Config: workerConfig("paused = true\nreplicas = 3"), Check: paused("true")},
			{Config: workerConfig("replicas = 2"), Check: paused("false")},
			{Config: workerConfig("replicas = 2"), ConfigPlanChecks: planned("rso_worker.w", plancheck.ResourceActionNoop)},
		},
	})
}

// The platform leaves out pull secrets of its own where it needs none.
func TestAccWorkerPullSecretOfThePlatform(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	api.OwnPullSecrets["platform"] = true
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: workerConfig(`image_pull_secrets = ["mine", "platform"]`), ExpectNonEmptyPlan: true},
			{Config: workerConfig(`image_pull_secrets = ["mine"]`), Check: resource.TestCheckResourceAttr("rso_worker.w", "image_pull_secrets.#", "1")},
		},
	})
}

func TestAccWorkerRefused(t *testing.T) {
	api := newAccAPI(t)
	steps := []resource.TestStep{
		refusedPlan(`resource "rso_worker" "w" {
  name      = "Mailer"
  image     = "a b"
  cpu       = 0.25
  memory_mb = 256
}`, "(?s)Invalid name.*Invalid image|Invalid image.*Invalid name"),
		refusedPlan(workerConfig("replicas = 0"), "set paused = true"),
		refusedPlan(workerConfig(`env = [{ name = "A" }]`), "either a value"),
		refusedPlan(workerConfig(`env = [{ name = "A", value = "x", secret_name = "s", secret_key = "k" }]`), "either a value"),
		refusedPlan(workerConfig(`env = [{ name = "A", secret_name = "s" }]`), "either a value"),
		refusedPlan(workerConfig(`env = [{ name = "A", value = "1" }, { name = "A", value = "2" }]`), "more than once"),
		refusedPlan(workerConfig(`image_pull_secrets = ["a", "a"]`), "is there twice"),
		refusedPlan(workerConfig(`health_check = { command = [] }`), "Command missing"),
		refusedPlan(workerConfig(`health_check = { command = ["/ok"], interval_seconds = 4 }`), "5 to 3600"),
		refusedPlan(workerConfig(`health_check = { command = ["/ok"], timeout_seconds = 31 }`), "may not take longer"),
		refusedPlan(`resource "rso_worker" "w" {
  name      = "tf-example"
  image     = "i"
  cpu       = 0.0005
  memory_mb = 256
}`, "steps of"),
	}
	if api != nil {
		steps = append(steps, refusedPlan(workerConfig("replicas = 11"), "1 to 10"), resource.TestStep{
			PreConfig: func() { api.Change(func() { api.WorkloadsOff = true }) },
			Config:    workerConfig("replicas = 11"), ExpectError: regexp.MustCompile("Feature not enabled"),
		})
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: steps})
}

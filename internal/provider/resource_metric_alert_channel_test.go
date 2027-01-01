// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func channelConfig(body string) string {
	return "resource \"rso_metric_alert_channel\" \"c\" {\n  name = \"tf example\"\n" + body + "\n}\n"
}

func TestAccMetricAlertChannel(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_metric_alert_channel.c"
	update := planned(address, plancheck.ResourceActionUpdate)
	const hook = "type = \"WEBHOOK\"\nurl = \"https://hooks.example.com/a/b\"\n"
	secret := func(want any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			for _, c := range api.AlertChannels {
				if c["secret"] != want {
					return fmt.Errorf("the secret is %v, want %v", c["secret"], want)
				}
			}
			return nil
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(channelConfig(`type = "SMS"`), "is not one of WEBHOOK"),
			refusedPlan(channelConfig(`type = "WEBHOOK"`), "needs a url"),
			refusedPlan(channelConfig("type = \"WEBHOOK\"\nurl = \"http://hooks.example.com\""), "start with https"),
			refusedPlan(channelConfig(hook+`secret = "short"`), "16 to 256"),
			refusedPlan(channelConfig("type = \"EMAIL\"\nrecipients = []"), "needs recipients"),
			refusedPlan(channelConfig("type = \"EMAIL\"\nrecipients = [\"a@example.com\"]\nurl = \"https://x.example.com\""), "Only a WEBHOOK"),
			{Config: channelConfig(hook + `secret = "0123456789abcdef"`), Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(address, "destination", "https://hooks.example.com"), secret("0123456789abcdef"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"url", "secret"}},
			{Config: channelConfig(hook + "enabled = false"), ConfigPlanChecks: update, Check: secret("")},
			{Config: channelConfig(hook + `secret = "0123456789abcdef"`), ConfigPlanChecks: update, Check: secret("0123456789abcdef")},
			// The secret was removed in the console: it is set again.
			{PreConfig: func() {
				api.Change(func() {
					for _, c := range api.AlertChannels {
						c["secret"] = ""
					}
				})
			}, Config: channelConfig(hook + `secret = "0123456789abcdef"`), ConfigPlanChecks: update, Check: secret("0123456789abcdef")},
			{Config: channelConfig("type = \"EMAIL\"\nrecipients = [\"b@example.com\", \"a@example.com\"]"), ConfigPlanChecks: planned(address, plancheck.ResourceActionReplace)},
			{Config: channelConfig("type = \"EMAIL\"\nrecipients = [\"a@example.com\"]"), ConfigPlanChecks: update},
			{PreConfig: func() { api.Change(func() { clear(api.AlertChannels) }) }, Config: channelConfig("type = \"EMAIL\"\nrecipients = [\"a@example.com\"]"),
				ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate)},
		},
	})
}

func TestAccMetricAlertRuleChannels(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_metric_alert_rule.errors"
	rule := func(rest string) string {
		return fmt.Sprintf(`
resource "rso_metric_alert_rule" "errors" {
  name             = "tf example"
  kind             = "APP"
  resource_id      = "web"
  metric           = "CPU_PERCENT"
  threshold        = 90
  duration_minutes = 5
  %s
}
`, rest)
	}
	update, none := planned(address, plancheck.ResourceActionUpdate), planned(address, plancheck.ResourceActionNoop)
	channels := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			for _, r := range api.AlertRules {
				if ids, _ := r["channelIds"].([]any); len(ids) != want {
					return fmt.Errorf("the rule has the channels %v, want %d", ids, want)
				}
			}
			return nil
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: example(t, "alert-channel"), Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(address, "channel_ids.#", "2"), channels(2))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{Config: rule(""), ConfigPlanChecks: update, Check: channels(0)},
			// Chosen in the console, they stay until the configuration names some.
			{PreConfig: func() {
				api.Change(func() {
					for _, r := range api.AlertRules {
						r["channelIds"] = []any{"console"}
					}
				})
			}, Config: rule(""), ConfigPlanChecks: none, Check: channels(1)},
			{Config: rule("enabled = false"), ConfigPlanChecks: update, Check: channels(1)},
			{Config: rule("channel_ids = []"), ConfigPlanChecks: update, Check: channels(0)},
			{Config: rule("channel_ids = []"), ConfigPlanChecks: none},
		},
	})
}

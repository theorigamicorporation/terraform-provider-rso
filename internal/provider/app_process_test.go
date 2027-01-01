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

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
)

func TestAccPrivateApp(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: the image does not exist")
	}
	const address = "rso_app.api"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: example(t, "private-app"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "url", ""),
				resource.TestMatchResourceAttr(address, "internal_url", regexp.MustCompile(`\.svc\.cluster\.local$`)),
				resource.TestCheckResourceAttr(address, "readiness_probe.path", "/ready"),
				resource.TestCheckNoResourceAttr(address, "readiness_probe.port"),
			)},
			{Config: example(t, "private-app"), ConfigPlanChecks: planned(address, plancheck.ResourceActionNoop)},
		},
	})
}

func TestAccAppProcess(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_app.a"
	update, none := planned(address, plancheck.ResourceActionUpdate), planned(address, plancheck.ResourceActionNoop)
	has := func(field, want string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := fmt.Sprint(fakerso.AppContainer(api.Apps["tf-example"])[field]); got != want {
				return fmt.Errorf("%s is %s, want %s", field, got, want)
			}
			return nil
		}
	}
	console := func(field string, value any) func() {
		return func() {
			api.Change(func() { fakerso.AppContainer(api.Apps["tf-example"])[field] = value })
		}
	}
	tcp := map[string]any{"type": "TCP", "periodSeconds": 5.0}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(appConfig(`visibility = "INTERNAL"`), "is not one of PUBLIC"),
			refusedPlan(appConfig(`liveness_probe = { type = "EXEC" }`), "is not one of HTTP"),
			refusedPlan(appConfig(`liveness_probe = { type = "TCP", path = "/" }`), "Only an HTTP check"),
			refusedPlan(appConfig(`liveness_probe = { type = "HTTP", path = "up" }`), "starts with a slash"),
			{Config: appConfig(""), Check: resource.TestCheckResourceAttr(address, "visibility", "PUBLIC")},
			// Made private, given a command and a check in the console: an apply
			// that is about something else leaves all of it.
			{PreConfig: func() {
				console("command", []any{"/console"})()
				console("livenessProbe", tcp)()
				api.Change(func() { api.Apps["tf-example"]["visibility"] = "PRIVATE" })
			}, Config: appConfig(""), ConfigPlanChecks: none, Check: resource.TestCheckResourceAttr(address, "visibility", "PRIVATE")},
			{Config: appConfig("max_scale = 2"), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(
				has("command", "[/console]"), has("livenessProbe", fmt.Sprint(tcp)), resource.TestCheckResourceAttr(address, "visibility", "PRIVATE"))},
			{Config: appConfig(`visibility = "PUBLIC"`), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(
				resource.TestMatchResourceAttr(address, "url", regexp.MustCompile("^https://")), resource.TestCheckNoResourceAttr(address, "internal_url"))},
			// Named in the configuration, they are the configuration's.
			{Config: appConfig("command = [\"/mine\", \"-v\"]\nliveness_probe = { type = \"HTTP\", period_seconds = 30 }"), ConfigPlanChecks: update, Check: has("command", "[/mine -v]")},
			{PreConfig: console("command", []any{"/console"}), Config: appConfig("command = [\"/mine\", \"-v\"]\nliveness_probe = { type = \"HTTP\", period_seconds = 30 }"),
				ConfigPlanChecks: update, Check: has("command", "[/mine -v]")},
			{PreConfig: console("livenessProbe", nil), Config: appConfig("command = [\"/mine\", \"-v\"]\nliveness_probe = { type = \"HTTP\", period_seconds = 30 }"),
				ConfigPlanChecks: update, Check: has("livenessProbe", "map[periodSeconds:30 type:HTTP]")},
			// Taken out again, they go.
			{Config: appConfig(""), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(has("command", "[]"), has("livenessProbe", "<nil>"))},
			{Config: appConfig(""), ConfigPlanChecks: none},
		},
	})
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
)

func TestAccApp(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "app"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_app.hello", "min_scale", "1"),
					resource.TestMatchResourceAttr("rso_app.hello", "url", regexp.MustCompile(`^https://`)),
				),
			},
			{
				ResourceName: "rso_app.hello", ImportState: true, ImportStateVerify: true,
				// Only the name, image, URL and secret_env of an app are read back; the
				// rest comes from the configuration.
				ImportStateVerifyIgnore: []string{"port", "env", "cpu_request", "memory_request", "cpu_limit", "memory_limit", "min_scale", "max_scale"},
			},
		},
	})
	if api != nil && len(api.Apps) != 0 {
		t.Fatalf("app not destroyed: %v", api.Apps)
	}
}

func appConfig(arguments string) string {
	return fmt.Sprintf(`
resource "rso_app" "a" {
  name  = "tf-example"
  image = "registry.example.com/shop/web:1.4"
  %s
}
`, arguments)
}

func TestAccAppSecretEnv(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_app.a"
	update, none := planned(address, plancheck.ResourceActionUpdate), planned(address, plancheck.ResourceActionNoop)
	literal := func(name, value string) any { return map[string]any{"name": name, "value": value} }
	secret := func(name, secret, key string) any {
		return map[string]any{"name": name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secret, "key": key}}}
	}
	has := func(want ...any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			got, _ := fakerso.AppContainer(api.Apps["tf-example"])["env"].([]any)
			if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
				return fmt.Errorf("the app has the variables %v, want %v", got, want)
			}
			return nil
		}
	}
	console := func(env ...any) func() {
		return func() { api.Change(func() { fakerso.AppContainer(api.Apps["tf-example"])["env"] = env }) }
	}
	const both = `
  env        = { LEVEL = "info" }
  secret_env = [{ name = "REDIS_URL", secret_name = "sessions-valkey", secret_key = "url" }]
`
	redis := secret("REDIS_URL", "sessions-valkey", "url")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Without secret_env nothing changes, also after a refresh.
			{Config: appConfig(`env = { LEVEL = "info" }`), Check: resource.ComposeTestCheckFunc(has(literal("LEVEL", "info")), resource.TestCheckNoResourceAttr(address, "secret_env.#"))},
			{Config: appConfig(`env = { LEVEL = "info" }`), ConfigPlanChecks: none},
			{Config: appConfig(both), ConfigPlanChecks: update, Check: has(redis, literal("LEVEL", "info"))},
			{Config: appConfig(both), ConfigPlanChecks: none},
			{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"port", "env", "min_scale"}},
			// Another key, or a literal instead, set in the console.
			{PreConfig: console(secret("REDIS_URL", "sessions-valkey", "host"), literal("LEVEL", "info")), Config: appConfig(both), ConfigPlanChecks: update, Check: has(redis, literal("LEVEL", "info"))},
			{PreConfig: console(literal("REDIS_URL", "x"), literal("LEVEL", "info")), Config: appConfig(both), ConfigPlanChecks: update, Check: has(redis, literal("LEVEL", "info"))},
			// Both kinds go when the configuration no longer has them.
			{Config: appConfig(""), ConfigPlanChecks: update, Check: has()},
			{Config: appConfig(""), ConfigPlanChecks: none},
			// Set in the console and not in the configuration: the plan says what would be lost.
			{PreConfig: console(secret("TOKEN", "s", "k")), Config: appConfig(""), PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: appConfig(`secret_env = [{ name = "TOKEN", secret_name = "s", secret_key = "k" }]`), ConfigPlanChecks: none, Check: has(secret("TOKEN", "s", "k"))},
			{Config: appConfig(""), ConfigPlanChecks: update, Check: has()},
			// A literal is not read back: an apply that is not about variables leaves it alone.
			{PreConfig: console(literal("PLAIN", "1")), Config: appConfig("max_scale = 2"), ConfigPlanChecks: update, Check: has(literal("PLAIN", "1"))},
			{Config: appConfig("max_scale = 2\nsecret_env = []")},
			{Config: appConfig("max_scale = 2\nsecret_env = []"), ConfigPlanChecks: none},
		},
	})
}

func TestAccAppPullSecretRemoved(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	has := func(want ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			var got []string
			secrets, _ := fakerso.AppSpec(api.Apps["tf-example"])["imagePullSecrets"].([]any)
			for _, secret := range secrets {
				got = append(got, fmt.Sprint(secret.(map[string]any)["name"]))
			}
			if !slices.Equal(got, want) {
				return fmt.Errorf("the app has the pull secrets %v, want %v", got, want)
			}
			return nil
		}
	}
	console := func() {
		api.Change(func() {
			fakerso.AppSpec(api.Apps["tf-example"])["imagePullSecrets"] = []any{map[string]any{"name": "console"}}
		})
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: appConfig(`image_pull_secret = "regcred"`), Check: has("regcred")},
			{Config: appConfig(""), ConfigPlanChecks: planned("rso_app.a", plancheck.ResourceActionUpdate), Check: has()},
			// One that was never in the configuration stays when something else changes.
			{PreConfig: console, Config: appConfig("max_scale = 2"), Check: has("console")},
		},
	})
}

func TestAccAppVariableSetTwice(t *testing.T) {
	newAccAPI(t)
	one := `{ name = "A", secret_name = "s", secret_key = "k" }`
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: []resource.TestStep{
		refusedPlan(appConfig(`env = { A = "1" }`+"\nsecret_env = ["+one+"]"), "Variable set twice"),
		refusedPlan(appConfig("secret_env = ["+one+", "+one+"]"), "Variable set twice"),
		refusedPlan(appConfig(`secret_env = [{ name = "A", secret_name = "", secret_key = "k" }]`), "must not be empty"),
	}})
}

// A state written before secret_env existed is read as it is, with none.
func TestAppStateWithoutSecretEnv(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories["rso"]()
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	old := `{"id":"web","name":"web","image":"i","port":8080,"env":{"A":"1"},"cpu_request":null,"memory_request":null,"cpu_limit":null,
		"memory_limit":null,"min_scale":0,"max_scale":null,"image_pull_secret":null,"url":"https://web.example.test"}`
	answer, err := server.UpgradeResourceState(context.Background(), &tfprotov6.UpgradeResourceStateRequest{
		TypeName: "rso_app", Version: 0, RawState: &tfprotov6.RawState{JSON: []byte(old)}})
	if err != nil || len(answer.Diagnostics) > 0 {
		t.Fatalf("%v %v", err, answer.Diagnostics)
	}
	value, err := answer.UpgradedState.Unmarshal(schemas.ResourceSchemas["rso_app"].ValueType())
	if err != nil {
		t.Fatal(err)
	}
	attributes, env := map[string]tftypes.Value{}, map[string]tftypes.Value{}
	if err := value.As(&attributes); err != nil {
		t.Fatal(err)
	}
	if err := attributes["env"].As(&env); err != nil || len(env) != 1 || !attributes["secret_env"].IsNull() {
		t.Fatalf("%v %v", err, attributes)
	}
}

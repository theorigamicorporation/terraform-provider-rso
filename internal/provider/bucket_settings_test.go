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

func TestAccBucketSettingsExample(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: one of the buckets is public")
	}
	config := example(t, "bucket-settings")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("rso_bucket.documents", "versioning", "true"),
				resource.TestCheckNoResourceAttr("rso_bucket.documents", "public_url"),
				resource.TestMatchResourceAttr("rso_bucket.site", "public_url", regexp.MustCompile(`^https://`)),
				resource.TestCheckResourceAttr("rso_bucket_key.site", "buckets.#", "1"),
			)},
			{Config: withoutOutputs(config)},
			{ResourceName: "rso_bucket.documents", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_bucket.site", ImportState: true, ImportStateVerify: true},
			{Config: withoutOutputs(config), ConfigPlanChecks: planned("rso_bucket.site", plancheck.ResourceActionNoop)},
		},
	})
	if len(api.Buckets) != 0 || len(api.BucketKeys) != 0 {
		t.Fatalf("not destroyed: %v %v", api.Buckets, api.BucketKeys)
	}
}

func bucketConfig(rest string) string {
	return "resource \"rso_bucket\" \"b\" {\n  name = \"settings\"\n" + rest + "\n}\n"
}

func TestAccBucketSettings(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_bucket.b"
	update, none := planned(address, plancheck.ResourceActionUpdate), planned(address, plancheck.ResourceActionNoop)
	has := func(setting string, want any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := fmt.Sprint(api.BucketSettings["settings"][setting]); got != fmt.Sprint(want) {
				return fmt.Errorf("%s is %s, want %v", setting, got, want)
			}
			return nil
		}
	}
	console := func(setting string, value any) func() {
		return func() { api.Change(func() { api.BucketSettings["settings"][setting] = value }) }
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(bucketConfig("lifecycle_rules = [{ prefix = \"a/\" }]"), "Rule does nothing"),
			refusedPlan(bucketConfig("lifecycle_rules = [{ expire_after_days = 0 }]"), "1 to 3650"),
			refusedPlan(bucketConfig("cors_rules = [{ allowed_origins = [\"*\"], allowed_methods = [\"PATCH\"] }]"), "is not one of GET"),
			refusedPlan(bucketConfig("versioning = false\nobject_lock = {}"), "Object lock needs versioning"),
			// A bucket without settings asks for none and changes none, whatever the console does.
			{Config: bucketConfig("")},
			{PreConfig: console("publicRead", true), Config: bucketConfig(""), ConfigPlanChecks: none, Check: has("publicRead", true)},
			// Named in the configuration, it is the configuration's.
			{Config: bucketConfig("public_read = false"), ConfigPlanChecks: update, Check: has("publicRead", false)},
			{PreConfig: console("publicRead", true), Config: bucketConfig("public_read = false"), ConfigPlanChecks: update, Check: has("publicRead", false)},
			{Config: bucketConfig("public_read = true"), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(has("publicRead", true), resource.TestCheckResourceAttrSet(address, "public_url"))},
			// Taken out again, it is switched off: a bucket does not stay public unseen.
			{Config: bucketConfig(""), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(has("publicRead", false), resource.TestCheckNoResourceAttr(address, "public_url"))},
			{Config: bucketConfig("versioning = false"), ConfigPlanChecks: update, Check: has("versioning", "OFF")},
			{Config: bucketConfig("versioning = true"), ConfigPlanChecks: update, Check: has("versioning", "ENABLED")},
			{Config: bucketConfig(""), ConfigPlanChecks: update, Check: has("versioning", "SUSPENDED")},
			{PreConfig: console("versioning", "ENABLED"), Config: bucketConfig("versioning = false"), ConfigPlanChecks: update, Check: has("versioning", "SUSPENDED")},
			// An empty list in a rule reads back as it was written.
			{Config: bucketConfig("cors_rules = [{ allowed_origins = [\"*\"], allowed_methods = [\"GET\"], allowed_headers = [] }]"), ConfigPlanChecks: update},
			{Config: bucketConfig("cors_rules = [{ allowed_origins = [\"*\"], allowed_methods = [\"GET\"], allowed_headers = [] }]"), ConfigPlanChecks: none},
			{PreConfig: console("corsRules", []any{}), Config: bucketConfig("cors_rules = [{ allowed_origins = [\"*\"], allowed_methods = [\"GET\"] }]"), ConfigPlanChecks: update},
			{Config: bucketConfig("lifecycle_rules = [{ prefix = \"\", expire_after_days = 3 }]"), ConfigPlanChecks: update, Check: has("corsRules", "[]")},
			{Config: bucketConfig("lifecycle_rules = [{ prefix = \"\", expire_after_days = 3 }]"), ConfigPlanChecks: none},
			{Config: bucketConfig(""), ConfigPlanChecks: update, Check: has("lifecycleRules", "[]")},
			// Object lock is for a new bucket; its days change in place.
			{Config: bucketConfig("object_lock = { default_retention_days = 30 }"), ConfigPlanChecks: planned(address, plancheck.ResourceActionReplace), Check: has("versioning", "ENABLED")},
			{Config: bucketConfig("object_lock = { default_retention_days = 7 }\nlifecycle_rules = [{ expire_old_versions_after_days = 30, abort_uploads_after_days = 7 }, { prefix = \"tmp/\", expire_after_days = 1 }]"), ConfigPlanChecks: update},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{Config: bucketConfig("object_lock = {}"), ConfigPlanChecks: update, Check: has("objectLock", "map[defaultRetentionDays:<nil>]")},
			{Config: bucketConfig("object_lock = {}"), ConfigPlanChecks: none},
		},
	})
}

func TestAccBucketKeyLimited(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_bucket_key.k"
	config := func(rest string) string {
		return bucketConfig("") + "resource \"rso_bucket_key\" \"k\" {\n  name = \"k\"\n" + rest + "\n}\n"
	}
	replace, none := planned(address, plancheck.ResourceActionReplace), planned(address, plancheck.ResourceActionNoop)
	const read = `buckets = [{ name = rso_bucket.b.name, access = "READ" }]`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(config("buckets = []"), "at least one bucket"),
			refusedPlan(config(`buckets = [{ name = "a", access = "ALL" }]`), "is not one of READ"),
			refusedPlan(config(`buckets = [{ name = "a", access = "READ" }, { name = "a", access = "WRITE" }]`), "Bucket named twice"),
			{Config: config(read), Check: resource.TestCheckResourceAttr(address, "buckets.#", "1")},
			{Config: config(read), ConfigPlanChecks: none},
			{Config: config(`buckets = [{ name = rso_bucket.b.name, access = "WRITE" }]`), ConfigPlanChecks: replace},
			{Config: config(""), ConfigPlanChecks: replace, Check: resource.TestCheckNoResourceAttr(address, "buckets.#")},
			{Config: config(""), ConfigPlanChecks: none},
		},
	})
}

func TestAccBucketAccess(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_bucket_access.files"
	config := example(t, "bucket-access")
	access := func(body string) string { return "resource \"rso_bucket_access\" \"files\" {\n" + body + "\n}\n" }
	app := appConfig("") + bucketConfig("")
	on := func(buckets string) string {
		return app + access("kind = \"APP\"\nname = rso_app.a.name\nbuckets = "+buckets)
	}
	update := planned(address, plancheck.ResourceActionUpdate)
	enabled := 0
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(access("kind = \"INSTANCE\"\nname = \"a\"\nbuckets = []"), "is not one of APP"),
			{Config: access("kind = \"WORKER\"\nname = \"missing\"\nbuckets = []"), ExpectError: regexp.MustCompile("NOT_FOUND")},
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "id", "APP/tf-example-files"), resource.TestCheckResourceAttr(address, "buckets.#", "2"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{ResourceName: address, ImportState: true, ImportStateId: "app/tf-example-files", ExpectError: regexp.MustCompile("Invalid import id")},
			{Config: on(`[{ name = rso_bucket.b.name, access = "READ" }]`), Check: func(*terraform.State) error { enabled = api.Asked("enableAppIdentity"); return nil }},
			// Another list deploys nothing again.
			{Config: on(`[{ name = rso_bucket.b.name, access = "WRITE" }]`), ConfigPlanChecks: update, Check: func(*terraform.State) error {
				if now := api.Asked("enableAppIdentity"); now != enabled {
					return fmt.Errorf("switched on again")
				}
				return nil
			}},
			{Config: on("[]"), ConfigPlanChecks: update},
			// Switched off in the console: it is made again.
			{PreConfig: func() { api.Change(func() { clear(api.BucketAccess) }) }, Config: on("[]"), ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate)},
			{Config: app, ConfigPlanChecks: planned(address, plancheck.ResourceActionDestroy), Check: func(*terraform.State) error {
				if len(api.BucketAccess) != 0 {
					return fmt.Errorf("still has access: %v", api.BucketAccess)
				}
				return nil
			}},
			// Access given in the console is not overwritten.
			{
				PreConfig: func() {
					api.Change(func() {
						api.BucketAccess["app/tf-example"] = []any{map[string]any{"name": "settings", "access": "WRITE"}}
					})
				},
				Config: on("[]"), ExpectError: regexp.MustCompile("Bucket access exists"),
			},
			// The buckets are refused after it was switched on: the next apply makes it anew.
			{
				PreConfig: func() { api.Change(func() { clear(api.BucketAccess); api.RefuseBucketAccess = true }) },
				Config:    on("[]"), ExpectError: regexp.MustCompile("cannot be set now"),
			},
			{PreConfig: func() { api.Change(func() { api.RefuseBucketAccess = false }) }, Config: on("[]"), ConfigPlanChecks: planned(address, plancheck.ResourceActionReplace)},
		},
	})
}

// The fake API has workers and scheduled jobs too: each kind has its own calls.
func TestAccBucketAccessOfOtherKinds(t *testing.T) {
	if newAccAPI(t) == nil {
		t.Skip("needs the fake API")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: bucketConfig("") + `
resource "rso_worker" "w" {
  name      = "mailer"
  image     = "registry.example.com/shop/mailer:1.4"
  cpu       = 0.25
  memory_mb = 256
}

resource "rso_scheduled_job" "j" {
  name     = "nightly"
  schedule = "0 2 * * *"
  image    = "registry.example.com/shop/report:1.0"

  cpu       = 0.25
  memory_mb = 128
}

resource "rso_bucket_access" "w" {
  kind    = "WORKER"
  name    = rso_worker.w.name
  buckets = [{ name = rso_bucket.b.name, access = "READ" }]
}

resource "rso_bucket_access" "j" {
  kind    = "SCHEDULED_JOB"
  name    = rso_scheduled_job.j.name
  buckets = [{ name = rso_bucket.b.name, access = "WRITE" }]
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("rso_bucket_access.w", "id", "WORKER/mailer"),
				resource.TestCheckResourceAttr("rso_bucket_access.j", "buckets.#", "1"),
			),
		}},
	})
}

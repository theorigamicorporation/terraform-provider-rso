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

func cacheConfig(memory int, arguments string) string {
	return fmt.Sprintf(`
resource "rso_cache" "c" {
  name      = "tf-example"
  memory_mb = %d
  %s
}
`, memory, arguments)
}

func TestAccCacheExample(t *testing.T) {
	api := newAccAPI(t)
	const address = "rso_cache.sessions"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: withoutOutputs(example(t, "cache")), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "status", "READY"), resource.TestCheckResourceAttrSet(address, "version"),
				resource.TestCheckResourceAttr(address, "disk_gb", "2"), resource.TestCheckResourceAttr(address, "usable_memory_mb", "153"),
				resource.TestCheckResourceAttr(address, "secret_name", "tf-example-sessions-valkey"),
				resource.TestCheckResourceAttr("rso_worker.cleanup", "env.0.secret_name", "tf-example-sessions-valkey"),
				resource.TestCheckResourceAttr("rso_worker.cleanup", "env.0.secret_key", "url"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
		},
	})
	if api != nil && len(api.Caches) != 0 {
		t.Fatalf("cache not destroyed: %v", api.Caches)
	}
}

func TestAccCacheLife(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_cache.c"
	update, replace, none := planned(address, plancheck.ResourceActionUpdate), planned(address, plancheck.ResourceActionReplace), planned(address, plancheck.ResourceActionNoop)
	attribute := func(name, value string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr(address, name, value)
	}
	updates := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if n := api.Asked("updateCache"); n != want {
				return fmt.Errorf("the cache was changed %d times, want %d", n, want)
			}
			return nil
		}
	}
	console := func(field string, value any) func() {
		return func() { api.Change(func() { api.Caches["tf-example"][field] = value }) }
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cacheConfig(256, ""), Check: resource.ComposeTestCheckFunc(attribute("major_version", "9"), attribute("persistent", "false"),
				attribute("eviction_policy", "ALLKEYS_LRU"), attribute("usable_memory_mb", "115"), resource.TestCheckNoResourceAttr(address, "disk_gb"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{Config: cacheConfig(128, `eviction_policy = "NOEVICTION"`), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(updates(1), attribute("usable_memory_mb", "57"), attribute("status", "READY"))},
			// Naming what it has already changes nothing, and neither does another timeout.
			{Config: cacheConfig(128, "eviction_policy = \"NOEVICTION\"\nmajor_version = 9"), ConfigPlanChecks: none},
			{Config: cacheConfig(128, "eviction_policy = \"NOEVICTION\"\ntimeout = \"20m\""), ConfigPlanChecks: update, Check: updates(1)},
			// Changed in the console: the plan puts it back. A new release and the state are no drift.
			{PreConfig: console("evictionPolicy", "VOLATILE_LRU"), Config: cacheConfig(128, `eviction_policy = "NOEVICTION"`), ConfigPlanChecks: update, Check: updates(2)},
			{PreConfig: console("version", "9.1.6"), Config: cacheConfig(128, `eviction_policy = "NOEVICTION"`), ConfigPlanChecks: none},
			// The secret and the disk of the old one go a little later than it does.
			{PreConfig: func() { api.Change(func() { api.CacheLeftovers = 2 }) }, Config: cacheConfig(512, "persistent = true"), ConfigPlanChecks: replace,
				Check: resource.ComposeTestCheckFunc(attribute("disk_gb", "2"), attribute("usable_memory_mb", "153"))},
			refusedPlan(cacheConfig(256, "persistent = true"), "Memory cannot shrink"),
			refusedPlan(cacheConfig(1024, "persistent = true"), "Disk too small for the memory"),
			{Config: cacheConfig(512, "persistent = true\ndisk_gb = 10"), ConfigPlanChecks: replace, Check: attribute("disk_gb", "10")},
			// Without disk_gb it keeps the one it has, which has room for more memory.
			{Config: cacheConfig(1024, "persistent = true"), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(updates(3), attribute("disk_gb", "10"))},
			// A size the platform no longer offers may stay.
			{PreConfig: console("memoryMb", int64(1000)), Config: cacheConfig(1000, "persistent = true"), ConfigPlanChecks: none},
			{Config: cacheConfig(1024, "persistent = true\nmajor_version = 8"), ConfigPlanChecks: replace, Check: attribute("version", "8.1.13")},
			{PreConfig: func() { api.Change(func() { clear(api.Caches); delete(api.Secrets, "tf-example-valkey") }) }, Config: cacheConfig(128, ""),
				ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate)},
		},
	})
}

func TestAccCacheNotReady(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	status := func(value string) func() { return func() { api.Change(func() { api.CacheStatus = value }) } }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PreConfig: status("UNSCHEDULABLE"), Config: cacheConfig(256, `timeout = "300ms"`), ExpectError: regexp.MustCompile(`(?s)UNSCHEDULABLE.*No\s+machine`)},
			// It is in the state, and replaced once it can be.
			{PreConfig: status(""), Config: cacheConfig(256, ""), Check: resource.TestCheckResourceAttr("rso_cache.c", "status", "READY")},
			{PreConfig: status("INCOMPLETE"), Config: cacheConfig(512, ""), ExpectError: regexp.MustCompile(`(?s)was\s+changed.*INCOMPLETE`)},
			// The change was made: nothing is left to do.
			{PreConfig: status(""), Config: cacheConfig(512, ""), ConfigPlanChecks: planned("rso_cache.c", plancheck.ResourceActionNoop)},
		},
	})
	if n := api.Asked("createCache"); n != 2 {
		t.Errorf("%d caches created, want 2", n)
	}
}

func TestAccCacheRefused(t *testing.T) {
	api := newAccAPI(t)
	steps := []resource.TestStep{
		refusedPlan(cacheConfig(256, "disk_gb = 10"), "Disk without persistence"),
		refusedPlan(cacheConfig(256, `eviction_policy = "allkeys-lru"`), "Unknown value"),
		refusedPlan(cacheConfig(300, ""), "Size not offered"),
		refusedPlan(cacheConfig(256, "major_version = 7"), "Version not offered"),
		refusedPlan(cacheConfig(1024, "persistent = true\ndisk_gb = 3"), "at least 4 GB"),
		refusedPlan(cacheConfig(1024, "persistent = true\ndisk_gb = 101"), "at most 100 GB"),
	}
	if api != nil {
		steps = append(steps,
			resource.TestStep{PreConfig: func() {
				api.Change(func() {
					api.Caches["tf-example"] = map[string]any{"name": "tf-example", "status": "READY"}
				})
			}, Config: cacheConfig(256, ""), ExpectError: regexp.MustCompile("already exists")},
			// Its secret's name is taken: that does not pass, and is not asked again.
			resource.TestStep{PreConfig: func() {
				api.Change(func() { clear(api.Caches); api.Secrets["tf-example-valkey"] = []string{"mine"} })
			}, Config: cacheConfig(256, ""), ExpectError: regexp.MustCompile(`already\s+has\s+a\s+secret`)},
			resource.TestStep{PreConfig: func() {
				if n := api.Asked("createCache"); n != 2 {
					t.Errorf("asked %d times for a cache, want once for each of the two names that are taken", n)
				}
				api.Change(func() { delete(api.Secrets, "tf-example-valkey"); api.WorkloadsOff = true })
			},
				Config: cacheConfig(256, ""), ExpectError: regexp.MustCompile("Feature not enabled")})
	}
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: steps})
}

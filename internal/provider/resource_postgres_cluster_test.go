// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestAccPostgres(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "postgres"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_postgres_cluster.db", "instances", "2"),
					resource.TestCheckResourceAttr("rso_postgres_cluster.db", "storage_size", "5Gi"),
					resource.TestMatchResourceAttr("rso_postgres_cluster.db", "host", regexp.MustCompile(`^tf-example-db-rw\.`)),
					resource.TestMatchResourceAttr("rso_postgres_cluster.db", "read_only_host", regexp.MustCompile(`^tf-example-db-ro\.`)),
					resource.TestCheckResourceAttr("rso_postgres_cluster.db", "port", "5432"),
					resource.TestCheckResourceAttrSet("rso_postgres_cluster.db", "major_version"),
				),
			},
			{
				ResourceName: "rso_postgres_cluster.db", ImportState: true, ImportStateVerify: true,
				// Requests and limits are not read back.
				ImportStateVerifyIgnore: []string{"cpu_request", "memory_request", "cpu_limit", "memory_limit"},
			},
		},
	})
}

func TestAccPostgresVersion(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_postgres_cluster.v"
	config := func(rest string) string {
		return "resource \"rso_postgres_cluster\" \"v\" {\n  name = \"versions\"\n  storage_size = \"5Gi\"\n" + rest + "\n}\n"
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config("major_version = 17"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "version", "17.1"), resource.TestCheckNoResourceAttr(address, "read_only_host"))},
			// Left out, the version stays; another change does not touch it.
			{Config: config("instances = 2"), ConfigPlanChecks: planned(address, plancheck.ResourceActionUpdate), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "major_version", "17"), resource.TestCheckResourceAttrSet(address, "read_only_host"))},
			{Config: config("instances = 2\nmajor_version = 18"), ConfigPlanChecks: planned(address, plancheck.ResourceActionReplace)},
		},
	})
}

func TestAccPostgresPooler(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_postgres_pooler.shop"
	cluster := "resource \"rso_postgres_cluster\" \"shop\" {\n  name = \"tf-example-shop\"\n  major_version = 18\n  storage_size = \"5Gi\"\n}\n"
	config := func(rest string) string {
		return cluster + "resource \"rso_postgres_pooler\" \"shop\" {\n  cluster = rso_postgres_cluster.shop.name\n" + rest + "\n}\n"
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(config(`type = "RX"`), "is not one of RW, RO"),
			refusedPlan(config(`pool_mode = "STATEMENT"`), "is not one of SESSION"),
			refusedPlan(config(`instances = 6`), "1 to 5"),
			{Config: example(t, "postgres-pooler"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "type", "RW"), resource.TestCheckResourceAttr(address, "pool_size", "25"),
				resource.TestCheckResourceAttr(address, "instances", "1"), resource.TestMatchResourceAttr(address, "host", regexp.MustCompile(`^tf-example-shop-pooler-rw`)))},
			{Config: withoutOutputs(example(t, "postgres-pooler"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
			{ResourceName: address, ImportState: true, ImportStateId: "tf-example-shop", ExpectError: regexp.MustCompile("Invalid import id")},
			// What is left out stays as it is.
			{Config: config("instances = 2"), ConfigPlanChecks: planned(address, plancheck.ResourceActionUpdate), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "pool_mode", "TRANSACTION"), resource.TestCheckResourceAttr(address, "pool_size", "25"))},
			{Config: config("instances = 2\ntype = \"RO\""), ConfigPlanChecks: planned(address, plancheck.ResourceActionReplace)},
			{PreConfig: func() { api.Change(func() { clear(api.Poolers) }) }, Config: config("type = \"RO\""), ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate)},
			{Config: cluster, ConfigPlanChecks: planned(address, plancheck.ResourceActionDestroy)},
		},
	})
}

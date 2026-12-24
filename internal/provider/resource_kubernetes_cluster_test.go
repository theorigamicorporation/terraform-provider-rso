// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func fixedPool(name string, replicas, vcpu int) string {
	return fmt.Sprintf("%s = { replicas = %d, vcpu = %d, ram_gb = 4, disk_gb = 40 }\n", name, replicas, vcpu)
}

func autoscaledPool(name string, lowest, highest int) string {
	return fmt.Sprintf("%s = { vcpu = 2, ram_gb = 4, disk_gb = 40, autoscaling = { min_replicas = %d, max_replicas = %d } }\n", name, lowest, highest)
}

func clusterConfig(arguments string, pools ...string) string {
	return fmt.Sprintf(`
resource "rso_kubernetes_cluster" "k" {
  name = "tf-example"
  %s
  pools = {
    %s
  }
}
`, arguments, strings.Join(pools, ""))
}

func TestAccKubernetesClusterExample(t *testing.T) {
	api := newAccAPI(t)
	const address = "rso_kubernetes_cluster.main"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: withoutOutputs(example(t, "kubernetes")), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(address, "version", "1.33.4"), resource.TestCheckResourceAttr(address, "status", "READY"),
				resource.TestCheckResourceAttr(address, "control_plane.replicas", "1"), resource.TestCheckResourceAttrSet(address, "endpoint"),
				resource.TestCheckNoResourceAttr(address, "pools.burst.replicas"),
				resource.TestCheckResourceAttrSet("data.rso_kubernetes_kubeconfig.main", "kubeconfig"))},
			{ResourceName: address, ImportState: true, ImportStateVerify: true},
		},
	})
	if api != nil && len(api.Clusters) != 0 {
		t.Fatalf("cluster not destroyed: %v", api.Clusters)
	}
}

func TestAccKubernetesClusterLife(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_kubernetes_cluster.k"
	update := planned(address, plancheck.ResourceActionUpdate)
	holds := func(want string) resource.TestCheckFunc {
		return func(_ *terraform.State) error {
			out := []string{}
			for _, pool := range api.Clusters["tf-example"].Pools {
				text := fmt.Sprintf("%s:%v", pool["name"], pool["replicas"])
				if bounds, ok := pool["autoscaling"].(map[string]any); ok {
					text += fmt.Sprintf("(%v-%v)", bounds["minReplicas"], bounds["maxReplicas"])
				}
				out = append(out, text)
			}
			slices.Sort(out)
			if got := strings.Join(out, " "); got != want {
				return fmt.Errorf("the platform holds %q, want %q", got, want)
			}
			return nil
		}
	}
	version := func(v string) resource.TestCheckFunc { return resource.TestCheckResourceAttr(address, "version", v) }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: clusterConfig(`version = "1.32.9"`, fixedPool("a", 10, 2), fixedPool("b", 5, 2)), Check: resource.ComposeTestCheckFunc(holds("a:10 b:5"), version("1.32.9"))},
			// b can only grow once a is smaller.
			{Config: clusterConfig(`version = "1.33.4"`, fixedPool("a", 2, 2), fixedPool("b", 15, 2)), ConfigPlanChecks: update,
				Check: resource.ComposeTestCheckFunc(holds("a:2 b:15"), version("1.33.4"))},
			// Without a version it stays what it is.
			{Config: clusterConfig("", autoscaledPool("a", 3, 5), fixedPool("b", 15, 2)), ConfigPlanChecks: update,
				Check: resource.ComposeTestCheckFunc(holds("a:3(3-5) b:15"), version("1.33.4"))},
			{
				// What the autoscaler does is no drift.
				PreConfig: func() { api.Change(func() { api.Clusters["tf-example"].Pools[0]["replicas"] = 5.0 }) },
				Config:    clusterConfig("", autoscaledPool("a", 3, 5), fixedPool("b", 15, 2)), ConfigPlanChecks: planned(address, plancheck.ResourceActionNoop),
			},
			{Config: clusterConfig("", fixedPool("a", 1, 2), fixedPool("b", 15, 2)), ConfigPlanChecks: update, Check: holds("a:1 b:15")},
			// Another size is another pool; there is no room for both at once.
			refusedPlan(clusterConfig("", fixedPool("a", 1, 2), fixedPool("b", 15, 4)), "Node size cannot change"),
			{Config: clusterConfig("", fixedPool("a", 1, 2), fixedPool("c", 15, 4)), ConfigPlanChecks: update, Check: holds("a:1 c:15")},
			{Config: clusterConfig("", autoscaledPool("d", 0, 2), fixedPool("c", 15, 4)), ConfigPlanChecks: update, Check: holds("c:15 d:1(0-2)")},
			refusedPlan(clusterConfig(`version = "1.33.3"`, fixedPool("c", 1, 4)), "cannot go back"),
			refusedPlan(clusterConfig(`version = "1.35.0"`, fixedPool("c", 1, 4)), "one minor version at a time"),
			refusedPlan(clusterConfig(`version = "1.34.9"`, fixedPool("c", 1, 4)), "does not offer"),
			{Config: clusterConfig("control_plane = { replicas = 1 }", autoscaledPool("d", 0, 2), fixedPool("c", 15, 4)), ConfigPlanChecks: planned(address, plancheck.ResourceActionNoop)},
			{Config: clusterConfig("control_plane = { replicas = 3, ram_gb = 8 }", fixedPool("c", 1, 4)), ConfigPlanChecks: planned(address, plancheck.ResourceActionReplace),
				Check: resource.ComposeTestCheckFunc(holds("c:1"), resource.TestCheckResourceAttr(address, "control_plane.ram_gb", "8"),
					resource.TestCheckResourceAttr(address, "control_plane.vcpu", "2"))},
			{
				PreConfig: func() { api.Change(func() { clear(api.Clusters) }) },
				Config:    clusterConfig("", fixedPool("c", 1, 4)), ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate),
			},
		},
	})
}

func TestAccKubernetesKubeconfig(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	kubeconfig := func(name, arguments string) string {
		return fmt.Sprintf("data \"rso_kubernetes_kubeconfig\" %q {\n cluster = rso_kubernetes_cluster.k.name\n %s\n}\n", name, arguments)
	}
	content := func(kind string) *regexp.Regexp { return regexp.MustCompile("tf-example\n# " + kind) }
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: clusterConfig("", fixedPool("a", 1, 2)) + kubeconfig("exec", "") + kubeconfig("session", `kind = "SESSION"`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestMatchResourceAttr("data.rso_kubernetes_kubeconfig.exec", "kubeconfig", content("EXEC")),
				resource.TestMatchResourceAttr("data.rso_kubernetes_kubeconfig.session", "kubeconfig", content("SESSION"))),
		}},
	})
}

func TestAccKubernetesClusterFailure(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{PreConfig: func() { api.Change(func() { api.ClusterFailure = "no room for the node" }) },
				Config: clusterConfig("", fixedPool("a", 1, 2)), ExpectError: regexp.MustCompile("no room for the node")},
			// It is in the state, and replaced once it can be.
			{PreConfig: func() { api.Change(func() { api.ClusterFailure = "" }) },
				Config: clusterConfig("", fixedPool("a", 1, 2)), Check: resource.TestCheckResourceAttr("rso_kubernetes_cluster.k", "status", "READY")},
			{Config: clusterConfig(`timeout = "1ms"`, fixedPool("a", 2, 2)), ExpectError: regexp.MustCompile("(?i)timeout|deadline")},
			{Config: clusterConfig("", fixedPool("a", 2, 2))},
		},
	})
	if n := api.Asked("createTenantCluster"); n != 2 {
		t.Errorf("%d clusters created, want 2", n)
	}
}

func TestAccKubernetesClusterValidation(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(strings.Replace(clusterConfig("", fixedPool("a", 1, 2)), "tf-example", "Main", 1), "Invalid name"),
			refusedPlan(clusterConfig(`version = "v1.33.4"`, fixedPool("a", 1, 2)), "without a v"),
			refusedPlan(clusterConfig(""), "1 to 4 pools"),
			refusedPlan(clusterConfig("", fixedPool("a", 1, 2), fixedPool("b", 1, 2), fixedPool("c", 1, 2), fixedPool("d", 1, 2), fixedPool("e", 1, 2)), "1 to 4 pools"),
			refusedPlan(clusterConfig("", fixedPool("a", 11, 2), autoscaledPool("b", 0, 10)), "come to"),
			refusedPlan(clusterConfig("", fixedPool("a", 1, 17)), "2 to 16"),
			refusedPlan(clusterConfig("", `"my-pool" = { replicas = 1, vcpu = 2, ram_gb = 4, disk_gb = 40 }`), "Invalid pool name"),
			refusedPlan(clusterConfig("", `a = { vcpu = 2, ram_gb = 4, disk_gb = 40 }`), "needs replicas"),
			refusedPlan(clusterConfig("", `a = { replicas = 1, vcpu = 2, ram_gb = 4, disk_gb = 40, autoscaling = { min_replicas = 1, max_replicas = 2 } }`), "remove replicas"),
			refusedPlan(clusterConfig("", autoscaledPool("a", 3, 2)), "cannot be larger"),
			refusedPlan(clusterConfig("control_plane = { replicas = 2 }", fixedPool("a", 1, 2)), "3 for high"),
			refusedPlan(clusterConfig("control_plane = { ram_gb = 2 }", fixedPool("a", 1, 2)), "4 to 64"),
			refusedPlan(clusterConfig("", fixedPool("a", 1, 2))+`
data "rso_kubernetes_kubeconfig" "k" {
  cluster = "tf-example"
  kind    = "ADMIN"
}`, "is not one of EXEC"),
		},
	})
}

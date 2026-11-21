package provider_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/mockapi"
	"github.com/theorigamicorporation/terraform-provider-rso/internal/provider"
)

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"rso": providerserver.NewProtocol6WithError(provider.New("test")()),
}

// example returns examples/<name>/main.tf: the published examples are the test
// configurations, so an example that stops applying fails the build.
func example(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "examples", name, "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// The suite runs against the in-memory API unless RSO_ACC_LIVE=1, in which
// case it uses the real credentials already in the environment.
func setup(t *testing.T) *mockapi.Server {
	t.Helper()
	t.Setenv("TF_ACC", "1")
	if os.Getenv("RSO_ACC_LIVE") == "1" {
		return nil
	}
	api := mockapi.New()
	t.Cleanup(api.Close)
	t.Setenv("RSO_API_URL", api.URL)
	t.Setenv("RSO_ACCESS_TOKEN", "test-token")
	t.Setenv("RSO_TENANT", "acme")
	return api
}

func TestExampleRegistry(t *testing.T) {
	setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "registry"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_docker_registry.images", "name", "tf-example-images"),
					resource.TestCheckResourceAttrSet("rso_docker_registry.images", "domain"),
					resource.TestCheckResourceAttr("rso_docker_registry.images", "status", "READY"),
				),
			},
			{ResourceName: "rso_docker_registry.images", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestExampleApp(t *testing.T) {
	api := setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "app"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_app.hello", "min_scale", "1"),
					resource.TestMatchResourceAttr("rso_app.hello", "url", regexp.MustCompile(`^https://`)),
				),
			},
		},
	})
	if api != nil && len(api.Apps) != 0 {
		t.Fatalf("app not destroyed: %v", api.Apps)
	}
}

func TestExamplePostgres(t *testing.T) {
	setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "postgres"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_postgres_cluster.db", "instances", "2"),
					resource.TestCheckResourceAttr("rso_postgres_cluster.db", "storage_size", "5Gi"),
					resource.TestMatchResourceAttr("rso_postgres_cluster.db", "host", regexp.MustCompile(`^tf-example-db-rw\.`)),
				),
			},
		},
	})
}

func TestExampleInstance(t *testing.T) {
	api := setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "instance"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("rso_instance.vm", "vmid"),
					resource.TestCheckResourceAttr("rso_instance.vm", "cpus", "1"),
					resource.TestCheckResourceAttr("rso_instance.vm", "memory_mb", "1024"),
				),
			},
		},
	})
	if api != nil && len(api.VMs) != 0 {
		t.Fatalf("instance not destroyed: %v", api.VMs)
	}
}

func TestExampleServiceAccount(t *testing.T) {
	setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "service-account"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("rso_service_account.ci", "token"),
					resource.TestCheckResourceAttr("rso_service_account.ci", "status", "ACTIVE"),
				),
			},
		},
	})
}

func TestExampleObjectStorage(t *testing.T) {
	api := setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "object-storage"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_bucket.assets", "name", "tf-example-assets"),
					resource.TestMatchResourceAttr("rso_bucket.assets", "bucket", regexp.MustCompile(`-tf-example-assets$`)),
					resource.TestMatchResourceAttr("rso_bucket.assets", "endpoint", regexp.MustCompile(`^https://`)),
					resource.TestCheckResourceAttrSet("rso_bucket_key.ci", "access_key_id"),
					resource.TestCheckResourceAttrSet("rso_bucket_key.ci", "secret_access_key"),
				),
			},
		},
	})
	if api != nil && (len(api.Buckets) != 0 || len(api.BucketKeys) != 0) {
		t.Fatalf("object storage not destroyed: %v %v", api.Buckets, api.BucketKeys)
	}
}

func TestBucketImport(t *testing.T) {
	if setup(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: `resource "rso_bucket" "b" {
  name = "imported"
}`},
			{ResourceName: "rso_bucket.b", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestExampleQuotaAndCost(t *testing.T) {
	setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "quota-and-cost"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("data.rso_quota.current", "limit.vcpu"),
					resource.TestCheckResourceAttrSet("data.rso_cost_estimate.small_vm", "monthly"),
				),
			},
		},
	})
}

func TestQuotaExceededSurfacesAsAPlanError(t *testing.T) {
	if setup(t) == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: `resource "rso_instance" "big" {
  name      = "big"
  template  = "ubuntu-26.04"
  cpus      = 128
  memory_mb = 1024
}`,
			ExpectError: regexp.MustCompile(`QUOTA_EXCEEDED`),
		}},
	})
}

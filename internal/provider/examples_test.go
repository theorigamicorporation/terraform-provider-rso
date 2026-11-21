package provider_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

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

func TestExampleSSHKey(t *testing.T) {
	api := setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "ssh-key"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("rso_ssh_key.laptop", "fingerprint", regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)),
					resource.TestCheckResourceAttr("rso_ssh_key.laptop", "key_type", "ssh-ed25519"),
					resource.TestCheckResourceAttr("rso_ssh_key.laptop", "scope", "tenant"),
					resource.TestCheckResourceAttr("rso_instance.vm", "ssh_key_ids.#", "1"),
					resource.TestCheckResourceAttrPair("rso_instance.vm", "ssh_key_ids.0", "rso_ssh_key.laptop", "id"),
				),
			},
			{
				// The name changes in place; the key and the instance stay.
				Config: strings.Replace(example(t, "ssh-key"), `"tf-example-laptop"`, `"tf-example-laptop-renamed"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("rso_ssh_key.laptop", plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction("rso_instance.vm", plancheck.ResourceActionNoop),
					},
				},
				Check: resource.TestCheckResourceAttr("rso_ssh_key.laptop", "name", "tf-example-laptop-renamed"),
			},
		},
	})
	if api != nil && (len(api.SSHKeys) != 0 || len(api.VMs) != 0) {
		t.Fatalf("not destroyed: keys %v, vms %v", api.SSHKeys, api.VMs)
	}
}

// A personal key goes through its own operations, never the shared ones.
func TestPersonalSSHKey(t *testing.T) {
	api := setup(t)
	if api == nil {
		t.Skip("mock only: asserts which operations were called")
	}
	key := regexp.MustCompile(`default\s+= "(ssh-ed25519 [^"]+)"`).FindStringSubmatch(example(t, "ssh-key"))[1]
	config := func(name string) string {
		return fmt.Sprintf(`
resource "rso_ssh_key" "mine" {
  name       = %q
  scope      = "personal"
  public_key = %q
}`, name, key)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: config("mine"), Check: resource.TestCheckResourceAttr("rso_ssh_key.mine", "scope", "personal")},
			{Config: config("mine-renamed"), Check: resource.TestCheckResourceAttr("rso_ssh_key.mine", "name", "mine-renamed")},
		},
	})
	called := " " + strings.Join(api.Requests, " ") + " "
	for _, op := range []string{"addPersonalSshKey", "renamePersonalSshKey", "deletePersonalSshKey"} {
		if !strings.Contains(called, " "+op+" ") {
			t.Fatalf("%s was not called: %s", op, called)
		}
	}
	for _, op := range []string{"addSshKey", "renameSshKey", "deleteSshKey"} {
		if strings.Contains(called, " "+op+" ") {
			t.Fatalf("%s must not be called for a personal key: %s", op, called)
		}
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

func TestExampleIngress(t *testing.T) {
	api := setup(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "ingress"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_external_service.web", "ports.0.protocol", "TCP"),
					resource.TestCheckResourceAttr("rso_ingress_route.web", "cert_resolver", "letsencrypt-http"),
					resource.TestCheckResourceAttr("rso_ingress_route.web", "entry_points.0", "websecure"),
					resource.TestCheckResourceAttr("rso_ingress_route.web", "routes.0.services.0.external_service", "tf-example-web"),
				),
			},
			{ResourceName: "rso_external_service.web", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_ingress_route.web", ImportState: true, ImportStateVerify: true},
		},
	})
	if api != nil && (len(api.ExternalServices) != 0 || len(api.IngressRoutes) != 0) {
		t.Fatalf("ingress not destroyed: %v %v", api.ExternalServices, api.IngressRoutes)
	}
}

func TestIngressRouteWithoutTLS(t *testing.T) {
	api := setup(t)
	if api == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: example(t, "ingress") + `
resource "rso_ingress_route" "plain" {
  name          = "plain"
  cert_resolver = "none"
  entry_points  = ["web"]
  routes = [{
    match       = "Host(` + "`plain.example.com`" + `)"
    middlewares = ["redirect"]
    services = [{
      external_service = rso_external_service.web.name
      port             = 80
      scheme           = "http"
    }]
  }]
}`,
			Check: func(*terraform.State) error {
				in := api.IngressRoutes["plain"]
				if v, present := in["certResolver"]; !present || v != nil {
					return fmt.Errorf("certResolver must be sent as an explicit null, got %v (present=%v)", v, present)
				}
				return nil
			},
		}},
	})
}

// The API cannot delete a secret: destroy forgets it and leaves it in place.
func TestExampleSecret(t *testing.T) {
	api := setup(t)
	changed := strings.Replace(example(t, "secret"), `API_BASE_URL      = "https://api.example.com"`,
		`API_BASE_URL      = "https://api.example.org"`+"\n    FEATURE_FLAGS     = \"beta\"", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "secret"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_secret.app", "type", "Opaque"),
					resource.TestCheckResourceAttr("rso_secret.app", "data.%", "2"),
				),
			},
			{
				// Content changes in place: an update, not a replacement.
				Config: changed,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("rso_secret.app", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_secret.app", "data.%", "3"),
					func(*terraform.State) error {
						if api != nil && len(api.Secrets["tf-example-app"]) != 3 {
							return fmt.Errorf("secret keys after update: %v", api.Secrets)
						}
						return nil
					},
				),
			},
		},
	})
	// Destroy really deletes.
	if api != nil {
		if _, left := api.Secrets["tf-example-app"]; left {
			t.Fatalf("secret still exists after destroy: %v", api.Secrets)
		}
	}
}

func TestExamplePostgresDatabase(t *testing.T) {
	api := setup(t)
	dropOnDestroy := strings.Replace(example(t, "postgres-database"), `name    = "tf-example-reports"`,
		`name    = "tf-example-reports"`+"\n  reclaim_policy = \"delete\"", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "postgres-database"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_postgres_database.reports", "id", "tf-example-dbs/tf-example-reports"),
					resource.TestCheckResourceAttr("rso_postgres_database.reports", "owner", "app"),
					resource.TestCheckResourceAttr("rso_postgres_database.reports", "reclaim_policy", "retain"),
				),
			},
			{ResourceName: "rso_postgres_database.reports", ImportState: true, ImportStateVerify: true},
			{
				// The reclaim policy changes in place; with "delete" the destroy
				// below also drops the data, so a live run leaves nothing behind.
				Config: dropOnDestroy,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("rso_postgres_database.reports", plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr("rso_postgres_database.reports", "reclaim_policy", "delete"),
			},
		},
	})
	if api != nil && len(api.Databases) != 0 {
		t.Fatalf("database still exists after destroy: %v", api.Databases)
	}
}

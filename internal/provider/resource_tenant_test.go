// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
)

// newTenantAccAPI starts the fake API for a test of organisations: the
// provider has no tenant and signs in as a service account, because only a
// sign-in gets a token that can act in an organisation made a moment ago.
func newTenantAccAPI(t *testing.T) *fakerso.Server {
	t.Helper()
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only: creates and deletes organisations")
	}
	t.Setenv("RSO_TENANT", "")
	t.Setenv("RSO_ACCESS_TOKEN", "")
	t.Setenv("RSO_TOKEN_URL", api.TokenURL())
	t.Setenv("RSO_SERVICE_ACCOUNT_NAME", "ci")
	t.Setenv("RSO_SERVICE_ACCOUNT_SECRET", "test-secret")
	return api
}

const tenantConfig = `
resource "rso_tenant" "acme" {
  name = "tf-example-acme"
}`

// noOrganisationsLeft is the CheckDestroy of the tests: what was created is
// gone from the platform, not only from the state.
func noOrganisationsLeft(api *fakerso.Server) func(*terraform.State) error {
	return func(*terraform.State) error {
		if ids := api.TenantIDs(); len(ids) != 0 {
			return fmt.Errorf("organisations not deleted: %v", ids)
		}
		return nil
	}
}

func TestAccTenant(t *testing.T) {
	api := newTenantAccAPI(t)
	api.TenantSetupPolls = 3
	var id string
	two := 2
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             noOrganisationsLeft(api),
		Steps: []resource.TestStep{
			{
				// Created, and waited for through SETTING_UP.
				Config: tenantConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_tenant.acme", "name", "tf-example-acme"),
					resource.TestCheckResourceAttr("rso_tenant.acme", "region", "BG_CENTRAL_1"),
					resource.TestCheckResourceAttr("rso_tenant.acme", "status", "READY"),
					resource.TestCheckResourceAttr("rso_tenant.acme", "timeout", "10m"),
					resource.TestCheckResourceAttrWith("rso_tenant.acme", "id", func(value string) error {
						id = value
						if ids := api.TenantIDs(); !slices.Contains(ids, value) {
							return fmt.Errorf("the id %s is none of the organisations %v", value, ids)
						}
						return nil
					}),
				),
			},
			{ResourceName: "rso_tenant.acme", ImportState: true, ImportStateVerify: true},
			{
				// A longer timeout changes nothing on the platform.
				Config: `
resource "rso_tenant" "acme" {
  name    = "tf-example-acme"
  timeout = "20m"
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("rso_tenant.acme", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_tenant.acme", "timeout", "20m"),
					resource.TestCheckResourceAttrWith("rso_tenant.acme", "id", func(value string) error {
						if value != id {
							return fmt.Errorf("the id changed from %s to %s", id, value)
						}
						return nil
					}),
				),
			},
			{
				// There is no rename: another name is another organisation,
				// and the old one is deleted.
				Config: `
resource "rso_tenant" "acme" {
  name   = "tf-example-acme-two"
  region = "EU_WEST_1"
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("rso_tenant.acme", plancheck.ResourceActionReplace),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_tenant.acme", "region", "EU_WEST_1"),
					resource.TestCheckResourceAttrWith("rso_tenant.acme", "id", func(value string) error {
						if ids := api.TenantIDs(); value == id || len(ids) != 1 || ids[0] != value {
							return fmt.Errorf("replaced %s by %s, organisations now %v: want only the new one", id, value, ids)
						}
						id = value
						return nil
					}),
				),
			},
			{
				// Destroy is refused while the organisation holds anything,
				// and says what.
				PreConfig: func() {
					api.BlockTenantDeletion(id,
						fakerso.TenantBlocker{Kind: "INSTANCES", Count: &two, Names: []string{"web", "db"}},
						fakerso.TenantBlocker{Kind: "BUCKETS"})
				},
				Config: `
resource "rso_tenant" "acme" {
  name   = "tf-example-acme-two"
  region = "EU_WEST_1"
}`,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)Organisation still holds resources.*INSTANCES \(2\): web, db.*BUCKETS \(could not be counted\).*never\s+deletes`),
			},
			{
				// Deleting is off on a platform unless its operator enables it.
				PreConfig: func() {
					api.BlockTenantDeletion(id)
					api.SetTenantDeletionOff(true)
				},
				Config: `
resource "rso_tenant" "acme" {
  name   = "tf-example-acme-two"
  region = "EU_WEST_1"
}`,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)Deleting organisations is switched off on this platform.*terraform\s+state\s+rm`),
			},
			{
				// A deletion that stopped half way is finished by the next destroy.
				PreConfig: func() {
					api.SetTenantDeletionOff(false)
					api.FailTenantDeletion(id, 1)
				},
				Config: `
resource "rso_tenant" "acme" {
  name   = "tf-example-acme-two"
  region = "EU_WEST_1"
}`,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)Organisation only partly deleted.*Run\s+the\s+destroy\s+again`),
			},
		},
	})
	if left := api.TenantIDs(); len(left) != 0 {
		t.Fatalf("not destroyed: %v", left)
	}
}

// A setup that fails is an error that says why, and the organisation stays
// in the state (tainted), so the destroy at the end of the test finds it.
func TestAccTenantSetupFailureIsReportedAndTracked(t *testing.T) {
	api := newTenantAccAPI(t)
	api.TenantSetupFailure = "the private network could not be made"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if !slices.Contains(api.Requests, "deleteTenant") {
				return errors.New("the organisation whose setup failed was not in the state: nothing deleted it")
			}
			return noOrganisationsLeft(api)(nil)
		},
		Steps: []resource.TestStep{{
			Config:      tenantConfig,
			ExpectError: regexp.MustCompile(`(?s)Organisation not set up.*FAILED:\s+the\s+private\s+network\s+could\s+not\s+be\s+made.*tainted`),
		}},
	})
}

func TestAccTenantSetupTimeout(t *testing.T) {
	api := newTenantAccAPI(t)
	api.TenantSetupPolls = 1 << 20
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             noOrganisationsLeft(api),
		Steps: []resource.TestStep{{
			Config: `
resource "rso_tenant" "acme" {
  name    = "tf-example-acme"
  timeout = "200ms"
}`,
			ExpectError: regexp.MustCompile(`(?s)Organisation not ready yet.*SETTING_UP.*Raise\s+timeout`),
		}},
	})
}

func TestAccTenantArgumentsAreChecked(t *testing.T) {
	newTenantAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "rso_tenant" "acme" {
  name = "ab"
}`,
				ExpectError: regexp.MustCompile(`Invalid name`),
			},
			{
				Config: `
resource "rso_tenant" "acme" {
  name    = "tf-example-acme"
  timeout = "soon"
}`,
				ExpectError: regexp.MustCompile(`Invalid timeout`),
			},
		},
	})
}

// The provider configures without a tenant and manages organisations;
// anything that belongs to a tenant says what is missing.
func TestAccProviderWithoutTenant(t *testing.T) {
	api := newTenantAccAPI(t)
	missing := regexp.MustCompile(`(?s)Missing tenant.*needs\s+a\s+tenant.*RSO_TENANT.*rso_tenant\.<name>\.id`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             noOrganisationsLeft(api),
		Steps: []resource.TestStep{
			{
				Config: tenantConfig,
				Check:  resource.TestCheckResourceAttr("rso_tenant.acme", "status", "READY"),
			},
			{
				Config: tenantConfig + `
resource "rso_docker_registry" "images" {
  name = "tf-example-images"
}`,
				ExpectError: missing,
			},
			{
				Config: tenantConfig + `
data "rso_quota" "current" {}`,
				ExpectError: missing,
			},
		},
	})
	if slices.Contains(api.Requests, "createDockerRegistry") || slices.Contains(api.Requests, "quota") {
		t.Fatalf("a tenant-scoped call was sent without a tenant: %v", api.Requests)
	}
}

// With a ready access token the organisation is created, but the token was
// issued before it existed: the deletion says so, and goes through once the
// provider signs in.
func TestAccTenantWithAnAccessTokenFromBefore(t *testing.T) {
	api := newTenantAccAPI(t)
	t.Setenv("RSO_SERVICE_ACCOUNT_NAME", "")
	t.Setenv("RSO_SERVICE_ACCOUNT_SECRET", "")
	t.Setenv("RSO_ACCESS_TOKEN", "test-token")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             noOrganisationsLeft(api),
		Steps: []resource.TestStep{
			{
				Config: tenantConfig,
				Check:  resource.TestCheckResourceAttr("rso_tenant.acme", "status", "READY"),
			},
			{
				Config:      tenantConfig,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)The access token cannot act in the organisation.*service\s+account`),
			},
			{
				PreConfig: func() {
					t.Setenv("RSO_ACCESS_TOKEN", "")
					t.Setenv("RSO_SERVICE_ACCOUNT_NAME", "ci")
					t.Setenv("RSO_SERVICE_ACCOUNT_SECRET", "test-secret")
				},
				Config: tenantConfig,
			},
		},
	})
}

// ---- the provider alias, with the provider as its own process ---------------

// cli runs terraform or tofu with a build of the provider, the way a user
// does. The in-process provider of the other tests is one server for every
// configuration of the provider, which an alias with another tenant cannot
// be tested on.
type cli struct {
	t      *testing.T
	binary string
	dir    string
	env    []string
}

func newCLI(t *testing.T, api *fakerso.Server, config string, credentials ...string) *cli {
	t.Helper()
	binary := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if binary == "" {
		t.Skip("TF_ACC_TERRAFORM_PATH names the terraform or tofu to run")
	}
	plugins := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(plugins, "terraform-provider-rso"), "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the provider: %v\n%s", err, out)
	}
	namespace := os.Getenv("TF_ACC_PROVIDER_NAMESPACE")
	if namespace == "" {
		namespace = "theorigamicorporation"
	}
	rc := filepath.Join(plugins, "cli.tfrc")
	overrides := fmt.Sprintf(`provider_installation {
  dev_overrides {
    "registry.terraform.io/%[1]s/rso" = %[2]q
    "registry.opentofu.org/%[1]s/rso" = %[2]q
  }
  direct {}
}
`, namespace, plugins)
	if err := os.WriteFile(rc, []byte(overrides), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"TF_CLI_CONFIG_FILE=" + rc, "TF_IN_AUTOMATION=1", "TF_INPUT=0", "CHECKPOINT_DISABLE=1",
		"RSO_API_URL=" + api.URL, "RSO_TOKEN_URL=" + api.TokenURL(),
	}
	for _, name := range []string{"PATH", "HOME", "TMPDIR"} {
		env = append(env, name+"="+os.Getenv(name))
	}
	return &cli{t: t, binary: binary, dir: dir, env: append(env, credentials...)}
}

// run returns the output and the exit code of one command.
func (c *cli) run(args ...string) (string, int) {
	c.t.Helper()
	cmd := exec.Command(c.binary, append(args, "-no-color")...)
	cmd.Dir, cmd.Env = c.dir, c.env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return out.String(), exit.ExitCode()
	case err != nil:
		c.t.Fatalf("%s %v: %v", c.binary, args, err)
	}
	return out.String(), 0
}

func (c *cli) mustRun(args ...string) string {
	c.t.Helper()
	out, code := c.run(args...)
	if code != 0 {
		c.t.Fatalf("%s %v ended with %d:\n%s", filepath.Base(c.binary), args, code, out)
	}
	return out
}

var serviceAccount = []string{"RSO_SERVICE_ACCOUNT_NAME=ci", "RSO_SERVICE_ACCOUNT_SECRET=test-secret"}

// The example creates an organisation and, through a provider alias whose
// tenant is the organisation's id, a bucket inside it, in one apply from an
// empty state: the alias is configured with an unknown tenant while
// planning, and signs in for itself once the organisation exists.
func TestAccTenantProviderAlias(t *testing.T) {
	api := newTenantAccAPI(t)
	tf := newCLI(t, api, example(t, "tenant"), serviceAccount...)

	plan := tf.mustRun("plan")
	for _, want := range []string{"rso_tenant.acme will be created", "rso_bucket.assets will be created", "2 to add"} {
		if !strings.Contains(plan, want) {
			t.Fatalf("the first plan does not say %q:\n%s", want, plan)
		}
	}
	if len(api.TenantIDs()) != 0 {
		t.Fatal("planning created an organisation")
	}

	tf.mustRun("apply", "-auto-approve")
	ids := api.TenantIDs()
	if len(ids) != 1 {
		t.Fatalf("organisations after the apply: %v, want one", ids)
	}
	if inside := api.RequestsFor(ids[0]); !slices.Contains(inside, "createBucket") {
		t.Fatalf("the bucket was not created in the new organisation %s: requests there %v, all %v", ids[0], inside, api.Requests)
	}

	// With the organisation in the state the tenant is known when planning.
	if out, code := tf.run("plan", "-detailed-exitcode"); code != 0 {
		t.Fatalf("the plan after the apply is not empty (exit %d):\n%s", code, out)
	}

	tf.mustRun("destroy", "-auto-approve")
	if left := api.TenantIDs(); len(left) != 0 {
		t.Fatalf("organisations after the destroy: %v", left)
	}
	if inside := api.RequestsFor(ids[0]); !slices.Contains(inside, "deleteBucket") || !slices.Contains(inside, "deleteTenant") {
		t.Fatalf("requests in the organisation: %v, want the bucket and the organisation deleted", inside)
	}
}

// What cannot work: something that has to be read under the alias before
// the organisation exists. It fails while planning and says how to go on.
func TestAccTenantProviderAliasCannotReadBeforeTheTenantExists(t *testing.T) {
	api := newTenantAccAPI(t)
	config := example(t, "tenant") + `
data "rso_quota" "inside" {
  provider = rso.acme
}
`
	tf := newCLI(t, api, config, serviceAccount...)
	out, code := tf.run("plan")
	if code == 0 || !strings.Contains(out, "Tenant not known yet") || !strings.Contains(out, "-target=rso_tenant.<name>") {
		t.Fatalf("plan ended with %d, want the error about the tenant that is not known yet:\n%s", code, out)
	}
	// The way out the error names.
	tf.mustRun("apply", "-auto-approve", "-target=rso_tenant.acme")
	tf.mustRun("apply", "-auto-approve")
	tf.mustRun("destroy", "-auto-approve")
	if left := api.TenantIDs(); len(left) != 0 {
		t.Fatalf("organisations after the destroy: %v", left)
	}
}

// With a ready access token the organisation is created, with a warning,
// and what is inside it fails: the token was issued before it existed.
func TestAccTenantProviderAliasWithAnAccessTokenFromBefore(t *testing.T) {
	api := newTenantAccAPI(t)
	tf := newCLI(t, api, example(t, "tenant"), "RSO_ACCESS_TOKEN=test-token")
	out, code := tf.run("apply", "-auto-approve")
	if code == 0 {
		t.Fatalf("the apply went through with a token from before the organisation:\n%s", out)
	}
	for _, want := range []string{"The access token cannot act in the new organisation", "AUTHENTICATION_ERROR"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the apply does not say %q:\n%s", want, out)
		}
	}
	ids := api.TenantIDs()
	if len(ids) != 1 || slices.Contains(api.RequestsFor(ids[0]), "createBucket") {
		t.Fatalf("organisations %v, requests %v: want the organisation and no bucket", ids, api.Requests)
	}
	// A sign-in gets a token that lists the organisation.
	tf.env = append(tf.env[:len(tf.env)-1], serviceAccount...)
	tf.mustRun("apply", "-auto-approve")
	tf.mustRun("destroy", "-auto-approve")
	if left := api.TenantIDs(); len(left) != 0 {
		t.Fatalf("organisations after the destroy: %v", left)
	}
}

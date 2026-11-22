// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestAccSSHKey(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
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
func TestAccPersonalSSHKey(t *testing.T) {
	api := newAccAPI(t)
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
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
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

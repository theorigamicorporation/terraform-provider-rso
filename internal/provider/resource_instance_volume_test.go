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

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
)

func volumeConfig(vm string, size int, rest string) string {
	return anInstance("one") + anInstance("two") + fmt.Sprintf(`
resource "rso_instance_volume" "data" {
  vmid    = %s
  size_gb = %d
  %s
}
`, vm, size, rest)
}

// disksOf are the additional disks: instance/slot/size.
func disksOf(api *fakerso.Server) string {
	out := []string{}
	api.Change(func() {
		for _, d := range api.Disks {
			out = append(out, fmt.Sprintf("%d/%s/%d", d.VMID, d.Device, d.SizeGiB))
		}
	})
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestAccInstanceVolumeExample(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: withoutOutputs(example(t, "instance-volume")), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("rso_instance_volume.data", "size_gb", "50"),
				resource.TestCheckResourceAttrSet("rso_instance_volume.data", "device"))},
			{ResourceName: "rso_instance_volume.data", ImportState: true, ImportStateVerify: true, ImportStateIdFunc: func(s *terraform.State) (string, error) {
				attributes := s.RootModule().Resources["rso_instance_volume.data"].Primary.Attributes
				return attributes["vmid"] + "/" + attributes["device"], nil
			}},
		},
	})
	if api != nil && len(api.Disks) != 0 {
		t.Fatalf("disk not destroyed: %s", disksOf(api))
	}
}

func TestAccInstanceVolumeLife(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_instance_volume.data"
	// The instances are made at the same time, so either may be 1001.
	var one, two string
	know := func(s *terraform.State) error {
		one = s.RootModule().Resources["rso_instance.one"].Primary.Attributes["vmid"]
		two = s.RootModule().Resources["rso_instance.two"].Primary.Attributes["vmid"]
		return nil
	}
	holds := func(want string) resource.TestCheckFunc {
		return func(_ *terraform.State) error {
			want := strings.NewReplacer("one", one, "two", two).Replace(want)
			if got := disksOf(api); got != want {
				return fmt.Errorf("the platform holds %q, want %q", got, want)
			}
			return nil
		}
	}
	update := planned(address, plancheck.ResourceActionUpdate)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: volumeConfig("rso_instance.one.vmid", 10, ""), Check: resource.ComposeTestCheckFunc(know, holds("one/scsi1/10"))},
			{Config: volumeConfig("rso_instance.one.vmid", 20, ""), ConfigPlanChecks: update, Check: holds("one/scsi1/20")},
			refusedPlan(volumeConfig("rso_instance.one.vmid", 10, ""), "cannot shrink"),
			refusedPlan(volumeConfig("rso_instance.one.vmid", 30, "attached = false"), "cannot grow"),
			refusedPlan(volumeConfig("rso_instance.two.vmid", 2049, ""), "1 to 2048"),
			refusedPlan(volumeConfig("rso_instance.two.vmid", 5, `timeout = "soon"`), "not a duration"),
			{Config: volumeConfig("rso_instance.one.vmid", 20, "attached = false"), ConfigPlanChecks: update, Check: resource.ComposeAggregateTestCheckFunc(
				holds("one/unused0/20"), resource.TestCheckResourceAttr(address, "device", "unused0"))},
			{Config: volumeConfig("rso_instance.one.vmid", 30, ""), ConfigPlanChecks: update, Check: holds("one/scsi1/30")},
			{Config: volumeConfig("rso_instance.two.vmid", 30, ""), ConfigPlanChecks: update, Check: resource.ComposeAggregateTestCheckFunc(
				holds("two/scsi1/30"), resource.TestCheckResourceAttrPair(address, "vmid", "rso_instance.two", "vmid"))},
			{
				// Detached elsewhere: attached again.
				PreConfig: func() { api.Change(func() { api.Disks[0].Device = "unused0" }) },
				Config:    volumeConfig("rso_instance.two.vmid", 30, ""), ConfigPlanChecks: update, Check: holds("two/scsi1/30"),
			},
			{
				// The other instance runs elsewhere: the disk is put back.
				PreConfig: func() {
					api.Change(func() {
						for id := range api.VMs {
							api.OtherHost[id] = fmt.Sprint(id) == one
						}
					})
				},
				Config: volumeConfig("rso_instance.one.vmid", 30, ""), ExpectError: regexp.MustCompile(`same\s+host`),
			},
			{Config: volumeConfig("rso_instance.two.vmid", 30, ""), ConfigPlanChecks: planned(address, plancheck.ResourceActionNoop), Check: holds("two/scsi1/30")},
			{
				// The task fails: its reason is told, long before the timeout.
				PreConfig: func() { api.Change(func() { api.DiskTaskError = "no space left" }) },
				Config:    volumeConfig("rso_instance.two.vmid", 40, ""), ExpectError: regexp.MustCompile(`no\s+space\s+left`),
			},
			{
				PreConfig: func() { api.Change(func() { api.DiskTaskError = ""; api.Disks = nil }) },
				Config:    volumeConfig("rso_instance.two.vmid", 5, "keep_on_destroy = true"), ConfigPlanChecks: planned(address, plancheck.ResourceActionCreate), Check: holds("two/scsi1/5"),
			},
			{Config: anInstance("one") + anInstance("two"), Check: holds("two/unused0/5")},
		},
	})
}

// Several disks at once: each resource gets its own.
func TestAccInstanceVolumesTogether(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: anInstance("one") + `
resource "rso_instance_volume" "data" {
  count   = 5
  vmid    = rso_instance.one.vmid
  size_gb = 10
}
`,
			Check: func(s *terraform.State) error {
				ids := map[string]bool{}
				for i := range 5 {
					ids[s.RootModule().Resources[fmt.Sprintf("rso_instance_volume.data.%d", i)].Primary.ID] = true
				}
				if len(ids) != 5 || len(api.Disks) != 5 {
					return fmt.Errorf("%d ids for %s", len(ids), disksOf(api))
				}
				return nil
			},
		}},
	})
	if len(api.Disks) != 0 {
		t.Fatalf("left behind: %s", disksOf(api))
	}
}

func TestAccInstanceVolumeRefusesTheRootDisk(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: volumeConfig("rso_instance.one.vmid", 10, "")},
			{ResourceName: "rso_instance_volume.data", ImportState: true, ImportStateId: "1001/scsi0", ExpectError: regexp.MustCompile("boots from")},
			{ResourceName: "rso_instance_volume.data", ImportState: true, ImportStateId: "1001", ExpectError: regexp.MustCompile("Invalid import id")},
		},
	})
}

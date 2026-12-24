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
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
)

func firewallConfig(arguments string, comments ...string) string {
	rules := ""
	for _, comment := range comments {
		rules += fmt.Sprintf(`{ direction = "IN", action = "ACCEPT", comment = %q },`, comment)
	}
	return anInstance("web") + fmt.Sprintf(`
resource "rso_instance_firewall" "web" {
  vmid = rso_instance.web.vmid
  %s
  rules = [%s]
}
`, arguments, rules)
}

// comments are the rules of the first instance, told by their comment; one
// that is off is in brackets.
func comments(api *fakerso.Server) string {
	out := []string{}
	api.Change(func() {
		if f := api.Firewalls[1001]; f != nil {
			for _, rule := range f.Rules {
				text := fmt.Sprint(rule["comment"])
				if rule["enabled"] == false {
					text = "(" + text + ")"
				}
				out = append(out, text)
			}
		}
	})
	return strings.Join(out, " ")
}

func TestAccInstanceFirewallRules(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const address = "rso_instance_firewall.web"
	holds := func(want string) resource.TestCheckFunc {
		return func(_ *terraform.State) error {
			if got := comments(api); got != want {
				return fmt.Errorf("the platform holds %q, want %q", got, want)
			}
			return nil
		}
	}
	update := planned(address, plancheck.ResourceActionUpdate)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: firewallConfig("", "a", "b", "c"), Check: holds("a b c")},
			{Config: firewallConfig("", "c", "a", "b"), ConfigPlanChecks: update, Check: holds("c a b")},
			{Config: firewallConfig("", "c", "new", "b", "last"), ConfigPlanChecks: update, Check: holds("c new b last")},
			{
				// Somebody else changes the list in the meantime.
				PreConfig: func() { api.Change(func() { api.FirewallConflicts = 2 }) },
				Config:    firewallConfig("", "b"), Check: holds("b"),
			},
			{
				// A rule added elsewhere is drift; one of an administrator is not.
				PreConfig: func() {
					api.Change(func() {
						f := api.Firewalls[1001]
						f.Rules = append([]map[string]any{fakerso.Rule(map[string]any{"editable": false, "comment": "admin"})}, f.Rules...)
						f.Rules = append(f.Rules, fakerso.Rule(map[string]any{"comment": "elsewhere"}))
					})
				},
				Config: firewallConfig("", "b", "a"), ConfigPlanChecks: update, Check: holds("admin b a"),
			},
			{Config: firewallConfig("enabled = false\n policy_in = \"REJECT\""), Check: resource.ComposeAggregateTestCheckFunc(holds("admin"),
				resource.TestCheckResourceAttr(address, "enabled", "false"), resource.TestCheckResourceAttr(address, "policy_in", "REJECT"))},
			{Config: firewallConfig("", "x", "y"), Check: holds("x y admin")},
			{
				// The firewall goes, the instance stays.
				Config: anInstance("web"),
				Check: func(_ *terraform.State) error {
					f := api.Firewalls[1001]
					if f.Enabled || f.PolicyIn != "DROP" || f.PolicyOut != "ACCEPT" || comments(api) != "admin" {
						return fmt.Errorf("left behind: %+v", f)
					}
					return nil
				},
			},
		},
	})
}

func TestAccInstanceFirewallTakesNothingOver(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: anInstance("web")},
			{
				PreConfig: func() {
					api.Change(func() {
						f := fakerso.NewFirewall()
						f.Rules = append(f.Rules, fakerso.Rule(map[string]any{"comment": "mine"}))
						api.Firewalls[1001] = f
					})
				},
				Config: firewallConfig("", "other"), ExpectError: regexp.MustCompile("firewall rules already"),
			},
			// The same rules are taken as they are.
			{Config: firewallConfig("", "mine"), Check: resource.TestCheckResourceAttr("rso_instance_firewall.web", "rules.#", "1")},
			// Without the instance there is no firewall either.
			{PreConfig: func() { api.Change(func() { clear(api.VMs) }) }, RefreshState: true, ExpectNonEmptyPlan: true},
		},
	})
}

func TestAccInstanceFirewallValidation(t *testing.T) {
	newAccAPI(t)
	rule := func(arguments string) string {
		return `resource "rso_instance_firewall" "web" {
  vmid  = 1001
  rules = [` + arguments + `]
}`
	}
	in := func(arguments string) string {
		return rule(`{ direction = "IN", action = "ACCEPT", ` + arguments + ` }`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			refusedPlan(rule(`{ direction = "in", action = "ACCEPT" }`), "is not one of IN"),
			refusedPlan(rule(`{ direction = "IN", action = "ALLOW" }`), "is not one of ACCEPT"),
			refusedPlan(in(`protocol = "GRE"`), "is not one of TCP"),
			refusedPlan(in(`source = "192.0.2.1/24"`), "host bits"),
			refusedPlan(in(`source = "192.0.2.1", destination = "2001:db8::1"`), "both be"),
			refusedPlan(in(`protocol = "ICMPV6", source = "192.0.2.1"`), "ICMPV6 is for IPv6"),
			refusedPlan(in(`protocol = "ICMP", destination = "2001:db8::1"`), "ICMP is for IPv4"),
			refusedPlan(in(`destination_ports = "22"`), "ports need"),
			refusedPlan(in(`protocol = "TCP", destination_ports = "80, 443"`), "not a port"),
			refusedPlan(in(`comment = ""`), "a comment is"),
			refusedPlan(rule(`{ direction = "IN", action = "DROP" }, { direction = "IN", action = "DROP", enabled = false }`), "written twice"),
			refusedPlan(`resource "rso_instance_firewall" "web" {
  vmid      = 1001
  policy_in = "drop"
}`, "is not one of ACCEPT"),
		},
	})
}

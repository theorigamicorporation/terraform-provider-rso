// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// What the platform takes in a firewall rule.
const (
	firewallMostAddresses   = 20
	firewallMostPortNumbers = 15 // a range counts twice
	firewallLongestComment  = 200
)

var firewallPort = regexp.MustCompile(`^(\d{1,5})(?::(\d{1,5}))?$`)

// checkAddresses says what is wrong with a comma-separated list of addresses
// and networks, and whether they are IPv4.
func checkAddresses(list string) (ipv4 bool, err error) {
	entries := strings.Split(list, ",")
	if len(entries) > firewallMostAddresses {
		return false, fmt.Errorf("at most %d addresses", firewallMostAddresses)
	}
	for i, entry := range entries {
		var address netip.Addr
		if strings.Contains(entry, "/") {
			network, err := netip.ParsePrefix(entry)
			if err != nil {
				return false, fmt.Errorf("%q is not an address or a network", entry)
			}
			if network.Masked() != network {
				return false, fmt.Errorf("%q is not a network: its host bits are set, write %s", entry, network.Masked())
			}
			address = network.Addr()
		} else if address, err = netip.ParseAddr(entry); err != nil || address.Zone() != "" {
			return false, fmt.Errorf("%q is not an address or a network", entry)
		}
		if i > 0 && address.Is4() != ipv4 {
			return false, errors.New("IPv4 and IPv6 cannot be mixed in one rule")
		}
		ipv4 = address.Is4()
	}
	return ipv4, nil
}

// checkPorts says what is wrong with a comma-separated list of ports and
// from:to ranges.
func checkPorts(list string) error {
	numbers := 0
	for _, entry := range strings.Split(list, ",") {
		match := firewallPort.FindStringSubmatch(entry)
		if match == nil {
			return fmt.Errorf("%q is not a port or a from:to range", entry)
		}
		numbers++
		from, _ := strconv.Atoi(match[1])
		to := from
		if match[2] != "" {
			to, _ = strconv.Atoi(match[2])
			numbers++
		}
		if from < 1 || to > 65535 || to < from {
			return fmt.Errorf("%q is not a port or a range within 1-65535, from the lower to the higher", entry)
		}
	}
	if numbers > firewallMostPortNumbers {
		return fmt.Errorf("at most %d ports, where a range counts as two", firewallMostPortNumbers)
	}
	return nil
}

func checkComment(comment string) error {
	if comment == "" || strings.TrimSpace(comment) != comment || strings.ContainsFunc(comment, unicode.IsControl) ||
		len(utf16.Encode([]rune(comment))) > firewallLongestComment {
		return fmt.Errorf("a comment is 1 to %d characters on one line, without a space at either end", firewallLongestComment)
	}
	return nil
}

func sameText(a, b *string) bool {
	text := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	return text(a) == text(b)
}

// sameRule says whether two rules are the same, comment included.
func sameRule(a, b platform.FirewallRule) bool { return a.Enabled == b.Enabled && sameButEnabled(a, b) }

func sameButEnabled(a, b platform.FirewallRule) bool {
	return a.Direction == b.Direction && a.Action == b.Action && sameText(a.Protocol, b.Protocol) &&
		sameText(a.Source, b.Source) && sameText(a.Dest, b.Dest) &&
		sameText(a.DestPorts, b.DestPorts) && sameText(a.SourcePorts, b.SourcePorts) && sameText(a.Comment, b.Comment)
}

func hasRule(rules []platform.FirewallRule, rule platform.FirewallRule) bool {
	for _, r := range rules {
		if sameRule(r, rule) {
			return true
		}
	}
	return false
}

// firewallStep is one change on the way from the rules an instance has to
// the ones it should have.
type firewallStep struct {
	kind firewallStepKind
	// pos is the rule to change; to is where a moved or inserted one goes.
	pos, to int
	rule    platform.FirewallRule
}

type firewallStepKind int

const (
	firewallDone firewallStepKind = iota
	firewallUpdate
	firewallInsert
	firewallMove
	firewallDelete
)

// editableRules are the rules the tenant may change, top to bottom. The
// others were set by an administrator and stay where they are.
func editableRules(held []platform.HeldFirewallRule) []platform.HeldFirewallRule {
	var out []platform.HeldFirewallRule
	for _, rule := range held {
		if rule.Editable {
			out = append(out, rule)
		}
	}
	return out
}

// nextFirewallStep compares the list with the wanted rules from the top and
// says what to do about the first difference. A rule that is wanted further
// down is never overwritten or taken out on the way, so traffic it lets
// through or stops is not left without it. Doing the step and asking again
// ends with the wanted list; wanted holds no two rules that differ in
// nothing but Enabled.
func nextFirewallStep(held []platform.HeldFirewallRule, wanted []platform.FirewallRule) firewallStep {
	list := editableRules(held)
	for i, rule := range wanted {
		if i >= len(list) {
			to := 0
			if len(list) > 0 {
				to = list[len(list)-1].Position + 1
			}
			return firewallStep{kind: firewallInsert, to: to, rule: rule}
		}
		here := list[i]
		if sameRule(here.FirewallRule, rule) {
			continue
		}
		wantedLater := hasRule(wanted[i+1:], here.FirewallRule)
		for _, other := range list[i+1:] {
			if !sameRule(other.FirewallRule, rule) {
				continue
			}
			if !wantedLater && len(list) > len(wanted) {
				return firewallStep{kind: firewallDelete, pos: here.Position}
			}
			return firewallStep{kind: firewallMove, pos: other.Position, to: here.Position}
		}
		if wantedLater {
			return firewallStep{kind: firewallInsert, to: here.Position, rule: rule}
		}
		return firewallStep{kind: firewallUpdate, pos: here.Position, rule: rule}
	}
	if len(list) > len(wanted) {
		return firewallStep{kind: firewallDelete, pos: list[len(list)-1].Position}
	}
	return firewallStep{}
}

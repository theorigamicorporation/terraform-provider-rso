// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

func TestCheckCron(t *testing.T) {
	for expression, refused := range map[string]string{
		"30 2 * * *": "", "0 * * * *": "", "0 */6 * * 1-5": "", "15 3 1,15 * *": "", "0 0 * * 7": "", "5/60 1 * * *": "step", "5/50 1 * * *": "minutes",
		"  30  2 * * * ": "", "0 0 29 2 *": "", "0 0 31 2 1": "", // cron takes either of the two days
		"* * * * *": "minutes", "0,30 * * * *": "minutes", "0 0 31 2 *": "never", "0 24 * * *": "outside", "0 5-2 * * *": "outside",
		"0 0 * *": "five-field", "@daily": "five-field", "0 0 * JAN *": "not *", "*/0 1 * * *": "step", "0 0 * * 8": "outside",
		"59 0 * * *": "", "0,59 0 * * *": "minutes", "30 23 * * *": "", "0 0,23 * * *": "", "30 0,23 * * *": "", "0 0 0 * *": "outside",
	} {
		err := checkCron(expression, 60)
		// A step of 60 has two digits, which the platform takes too.
		if expression == "5/60 1 * * *" {
			refused = ""
		}
		if (err == nil) != (refused == "") || (err != nil && !strings.Contains(err.Error(), refused)) {
			t.Errorf("%q: %v, want %q", expression, err, refused)
		}
	}
}

func TestCheckAddresses(t *testing.T) {
	for list, ok := range map[string]bool{
		"192.0.2.1": true, "192.0.2.0/24,198.51.100.7": true, "2001:db8::/32": true, "2001:db8::1": true, "0.0.0.0/0": true,
		"192.0.2.1/24": false, "192.0.2.1, 192.0.2.2": false, "": false, "example.com": false, "192.0.2.1,2001:db8::1": false,
		"192.0.2.1-192.0.2.9": false, "fe80::1%eth0": false, strings.Repeat("192.0.2.1,", 20) + "192.0.2.1": false,
	} {
		if _, err := checkAddresses(list); (err == nil) != ok {
			t.Errorf("%q: %v", list, err)
		}
	}
}

func TestCheckPorts(t *testing.T) {
	for list, ok := range map[string]bool{
		"22": true, "80,443,8000:8100": true, "1:65535": true, "1,2,3,4,5,6,7,8,9,10,11,12,13,14,15": true,
		"0": false, "65536": false, "90:80": false, "80-90": false, "80, 443": false, "http": false, "": false, "1,2,3,4,5,6,7,8,9,10,11,12,13,14:15,16": false,
	} {
		if err := checkPorts(list); (err == nil) != ok {
			t.Errorf("%q: %v", list, err)
		}
	}
}

func TestUpgradeProblem(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{{"1.32.9", "1.33.0", true}, {"1.33.4", "1.33.5", true}, {"1.33.4", "1.33.4", true}, {"1.33.4", "1.33.3", false}, {"1.33.0", "1.32.9", false}, {"1.32.9", "1.34.1", false}} {
		if problem := upgradeProblem(c.from, c.to); (problem == "") != c.ok {
			t.Errorf("%s to %s: %q", c.from, c.to, problem)
		}
	}
}

// answered is an answer of the API with a code.
func answered(code, message string) error {
	return &platform.Error{Errors: []platform.GraphQLError{{Message: message, Extensions: map[string]any{"code": code}}}}
}

// Only the code says that something is gone: a proxy that answers "not
// found", or a message with these words, must not empty the state.
func TestIsGoneGoesByTheCode(t *testing.T) {
	for _, c := range []struct {
		code, message string
		gone          bool
	}{{platform.CodeNotFound, "whatever", true}, {"INTERNAL_SERVER_ERROR", "volume not found", false}, {"UPSTREAM_ERROR", "404 page does not exist", false}} {
		err := fmt.Errorf("read: %w", answered(c.code, c.message))
		if isGone(err) != c.gone {
			t.Errorf("%s %q: gone %v", c.code, c.message, !c.gone)
		}
	}
	if isGone(errors.New("not found")) || isGone(nil) {
		t.Error("an error without a code, or none, is no answer")
	}
}

func TestWaitUntil(t *testing.T) {
	unavailable := answered("UPSTREAM_ERROR", "no answer")
	look := func(answers ...error) (func(context.Context) (bool, error), *int) {
		n := 0
		return func(context.Context) (bool, error) {
			if n++; n <= len(answers) {
				return false, answers[n-1]
			}
			return true, nil
		}, &n
	}
	ctx := context.Background()
	f, _ := look(unavailable, unavailable, nil, unavailable, unavailable, unavailable, unavailable)
	if err := waitUntil(ctx, time.Millisecond, f); err != nil {
		t.Errorf("a few failed looks ended the wait: %v", err)
	}
	f, n := look(unavailable, unavailable, unavailable, unavailable, unavailable, unavailable)
	if err := waitUntil(ctx, time.Millisecond, f); err == nil || *n != maxFailedLooks {
		t.Errorf("%v after %d looks", err, *n)
	}
	f, n = look(answered(platform.CodeNotFound, ""), nil)
	if err := waitUntil(ctx, time.Millisecond, f); !isGone(err) || *n != 1 {
		t.Errorf("%v after %d looks", err, *n)
	}
	f, n = look(stop("it failed"), nil)
	if err := waitUntil(ctx, time.Millisecond, f); err == nil || err.Error() != "it failed" || *n != 1 {
		t.Errorf("%v after %d looks", err, *n)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	err := waitUntil(short, time.Millisecond, func(context.Context) (bool, error) { return false, nil })
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Errorf("%v", err)
	}
}

// firewallList is a rule list that behaves like the platform's.
type firewallList []platform.HeldFirewallRule

func (l firewallList) numbered() firewallList {
	for i := range l {
		l[i].Position = i
	}
	return l
}

func (l firewallList) take(step firewallStep, live bool) firewallList {
	l = slices.Clone(l)
	move := func(from, to int) {
		rule := l[from]
		l = slices.Insert(slices.Delete(l, from, from+1), to, rule)
	}
	switch step.kind {
	case firewallUpdate:
		l[step.pos].FirewallRule = step.rule
	case firewallDelete:
		l = slices.Delete(l, step.pos, step.pos+1)
	case firewallMove:
		move(step.pos, step.to)
	case firewallInsert:
		rule := step.rule
		rule.Enabled = rule.Enabled && !live
		l = slices.Insert(l, 0, platform.HeldFirewallRule{FirewallRule: rule, Editable: true})
		move(0, step.to)
	}
	return l.numbered()
}

// From any list to any other: the steps end, with exactly the wanted rules in
// their order; the rules of an administrator stay; and no rule that is held
// and wanted is ever missing on the way.
func TestFirewallStepsReachTheWantedRules(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	rule := func(n int, enabled bool) platform.FirewallRule {
		comment := fmt.Sprint(n)
		return platform.FirewallRule{Direction: "IN", Action: "ACCEPT", Comment: &comment, Enabled: enabled}
	}
	for round := range 20000 {
		live := round%2 == 0
		var held firewallList
		administrators := 0
		for range random.IntN(7) {
			h := platform.HeldFirewallRule{FirewallRule: rule(random.IntN(6), random.IntN(4) > 0), Editable: random.IntN(5) > 0}
			if !h.Editable {
				administrators++
				h.FirewallRule = platform.FirewallRule{Enabled: true}
			}
			held = append(held, h)
		}
		held = held.numbered()
		var wanted []platform.FirewallRule
		for _, n := range random.Perm(6)[:random.IntN(7)] {
			wanted = append(wanted, rule(n, random.IntN(4) > 0))
		}
		var stay []platform.FirewallRule
		for _, w := range wanted {
			if slices.ContainsFunc(held, func(h platform.HeldFirewallRule) bool { return h.Editable && sameRule(h.FirewallRule, w) }) {
				stay = append(stay, w)
			}
		}
		start, steps := held, 0
		for {
			step := nextFirewallStep(held, wanted)
			if step.kind == firewallDone {
				break
			}
			held = held.take(step, live)
			if steps++; steps > 4*(len(start)+len(wanted)+1) {
				t.Fatalf("round %d does not end: from %+v to %+v", round, start, wanted)
			}
			for _, s := range stay {
				if !slices.ContainsFunc(held, func(h platform.HeldFirewallRule) bool { return sameRule(h.FirewallRule, s) }) {
					t.Fatalf("round %d: rule %s was gone after step %d", round, *s.Comment, steps)
				}
			}
		}
		got := editableRules(held)
		if len(got) != len(wanted) || len(held)-len(got) != administrators {
			t.Fatalf("round %d: %d rules, want %d; %d of an administrator, want %d", round, len(got), len(wanted), len(held)-len(got), administrators)
		}
		for i := range wanted {
			if !sameRule(got[i].FirewallRule, wanted[i]) {
				t.Fatalf("round %d: rule %d differs", round, i)
			}
		}
	}
}

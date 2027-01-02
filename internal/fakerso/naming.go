// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
)

// naming holds the domains of the tenant's own, the DNS zones it hosts and
// the hosts it published.
type naming struct {
	// Domains maps a registered domain to its state and challenge.
	Domains map[string]map[string]any
	// Zones maps the name of a zone of the tenant's own to the zone.
	Zones map[string]map[string]any
	// Exposures maps a published host to its state.
	Exposures map[string]map[string]any
	// HostDNS says which hosts of a domain of the tenant's own point at the
	// platform; HostRefused is why what is published from
	// now on cannot be put in place, which a host keeps until it is published
	// again.
	HostDNS     map[string]bool
	HostRefused string
	// DomainMisses is how many checks of a domain answer "not found yet"
	// before its TXT record is seen, the way a new record takes a while to
	// reach public resolvers.
	DomainMisses int
	// PendingReads is how many reads of a newly published host answer
	// PENDING before it is ACTIVE.
	PendingReads int
	// NamingOff answers like a platform where domains, zones of your own and
	// published hosts are switched off.
	NamingOff bool

	domainChecks map[string]int
	pendingLeft  map[string]int
	challenges   int
}

func newNaming() naming {
	return naming{
		Domains: map[string]map[string]any{}, Zones: map[string]map[string]any{}, Exposures: map[string]map[string]any{},
		HostDNS: map[string]bool{}, DomainMisses: 1, domainChecks: map[string]int{}, pendingLeft: map[string]int{},
	}
}

const (
	fakeTime = "2026-01-01T00:00:00Z"
	// fakeHostSuffix follows the tenant's id in the names the platform gives a tenant.
	fakeHostSuffix = ".apps.example.net"
	fakeEdge       = "edge.example.net"
)

var fakeNameservers = []string{"ns1.dns.example.net", "ns2.dns.example.net"}

func under(name, parent string) bool { return name == parent || strings.HasSuffix(name, "."+parent) }

func plainName(name string) bool {
	return name == strings.ToLower(name) && !strings.HasSuffix(name, ".") && strings.Count(name, ".") >= 1 && !strings.ContainsAny(name, " *_/")
}

// challenge is a new TXT value for a domain; a domain gets another one each
// time its proof is reset.
func (s *Server) challenge(domain string) string {
	s.challenges++
	sum := sha256.Sum256(fmt.Appendf(nil, "%s/%d", domain, s.challenges))
	return "rso-verify-" + hex.EncodeToString(sum[:])[:24]
}

// ownDomain is the verified domain a host is at or below, or "".
func (s *Server) ownDomain(host string) string {
	for name, domain := range s.Domains {
		if domain["status"] == "VERIFIED" && under(host, name) {
			return name
		}
	}
	return ""
}

// ownZone is the zone of the tenant's own a name is in, or nil.
func (s *Server) ownZone(name string) map[string]any {
	for zoneName, zone := range s.Zones {
		if under(name, zoneName) {
			return zone
		}
	}
	return nil
}

func (s *Server) exposureJSON(e map[string]any, tenant string) map[string]any {
	host := strOf(e, "host")
	out := map[string]any{
		"host": host, "namespace": tenant, "status": e["status"], "tls": e["tls"], "target": e["target"],
		"targetOutOfRange": false, "proxied": nil, "replacedRecords": []any{}, "managedByPlatform": false,
		"basicAuthUser": e["basicAuthUser"], "createdAt": fakeTime, "createdBy": "test", "updatedAt": fakeTime,
		"domain": nil, "domainVerified": nil, "dnsManaged": true, "dnsTarget": []string{}, "waitingForDns": false, "pendingReason": nil,
	}
	if reason := strOf(e, "refused"); reason != "" {
		out["status"], out["pendingReason"] = "PENDING", reason
	}
	if domain := s.ownDomain(host); domain != "" {
		out["domain"], out["domainVerified"] = domain, true
		if zone := s.ownZone(host); zone == nil || zone["status"] != "ACTIVE" {
			out["dnsManaged"], out["dnsTarget"] = false, []string{fakeEdge}
			if !s.HostDNS[host] && e["tls"] != "NONE" {
				out["status"], out["waitingForDns"] = "PENDING", true
			}
		}
	}
	return out
}

// handleNaming answers the operations on domains, zones of the tenant's own
// and published hosts; false when the request is none of them.
func (s *Server) handleNaming(w http.ResponseWriter, has func(string) bool, v, input map[string]any, tenant string) bool {
	off := func(what string) bool {
		if s.NamingOff {
			gqlError(w, "NOT_CONFIGURED", what+" not enabled on this platform yet")
		}
		return s.NamingOff
	}
	switch {
	// ---- domains
	case has("domainsAvailable"):
		data(w, map[string]any{"domainsAvailable": !s.NamingOff})
	case has("registerDomain"):
		name := strOf(v, "domain")
		switch {
		case off("Custom domains are"):
		case !plainName(name):
			gqlError(w, "BAD_USER_INPUT", "Give a plain domain name in lower case, such as shop.example.com")
		case under(name, fakeZone) || strings.HasSuffix(name, fakeHostSuffix):
			gqlError(w, "BAD_USER_INPUT", "This domain belongs to the platform")
		default:
			if _, ok := s.Domains[name]; !ok {
				s.Domains[name] = map[string]any{
					"domain": name, "status": "PENDING", "challengeName": "_rso-challenge." + name, "challengeValue": s.challenge(name),
					"verifiedAt": nil, "lastCheckedAt": nil, "createdAt": fakeTime,
				}
			}
			data(w, map[string]any{"registerDomain": s.Domains[name]})
		}
	case has("verifyDomain"):
		name := strOf(v, "domain")
		domain, ok := s.Domains[name]
		switch {
		case off("Custom domains are"):
		case !ok:
			gqlError(w, "NOT_FOUND", "Domain "+name+" is not registered")
		default:
			s.domainChecks[name]++
			domain["lastCheckedAt"] = fakeTime
			if s.domainChecks[name] <= s.DomainMisses {
				gqlError(w, "VERIFICATION_FAILED", "The TXT record "+strOf(domain, "challengeName")+" with the expected value was not found in public DNS yet")
				return true
			}
			domain["status"], domain["verifiedAt"] = "VERIFIED", fakeTime
			data(w, map[string]any{"verifyDomain": domain})
		}
	case has("removeDomain"):
		name := strOf(v, "domain")
		_, ok := s.Domains[name]
		switch {
		case off("Custom domains are"):
		case !ok:
			gqlError(w, "NOT_FOUND", "Domain "+name+" is not registered")
		default:
			for host := range s.Exposures {
				if under(host, name) {
					gqlError(w, "CONFLICT", "1 published host still use this domain; withdraw them first")
					return true
				}
			}
			delete(s.Domains, name)
			delete(s.domainChecks, name)
			data(w, map[string]any{"removeDomain": true})
		}
	case has("domains"):
		out := []map[string]any{}
		if !s.NamingOff {
			for _, name := range sortedKeys(s.Domains) {
				out = append(out, s.Domains[name])
			}
		}
		data(w, map[string]any{"domains": out})

	// ---- zones of the tenant's own
	case has("createDnsZone"):
		name := strOf(v, "domain")
		domain, registered := s.Domains[name]
		switch {
		case off("Delegating a DNS zone is"):
		case !registered || domain["status"] != "VERIFIED":
			gqlError(w, "BAD_USER_INPUT", "Prove the domain first: register it and publish its TXT record")
		default:
			if _, ok := s.Zones[name]; !ok {
				s.Zones[name] = map[string]any{"name": name, "status": "PENDING", "nameservers": fakeNameservers, "delegated": true, "createdAt": fakeTime}
			}
			data(w, map[string]any{"createDnsZone": s.Zones[name]})
		}
	case has("deleteDnsZone"):
		name := strOf(v, "name")
		_, ok := s.Zones[name]
		switch {
		case off("Delegating a DNS zone is"):
		case !ok:
			gqlError(w, "NOT_FOUND", "DNS zone "+name+" not found")
		case strOf(v, "confirm") != name:
			gqlError(w, "BAD_USER_INPUT", "Repeat the zone's name to confirm: deleting it removes it from DNS")
		default:
			records, hosts := 0, 0
			for _, rec := range s.DNSRecords {
				if rec["zone"] == name {
					records++
				}
			}
			for host := range s.Exposures {
				if under(host, name) {
					hosts++
				}
			}
			if records+hosts > 0 {
				gqlError(w, "CONFLICT", fmt.Sprintf("The zone still has %d record(s) and %d published host(s); remove them first", records, hosts))
				return true
			}
			delete(s.Zones, name)
			// With the zone goes the proof of the domain.
			if domain, ok := s.Domains[name]; ok {
				domain["status"], domain["verifiedAt"], domain["challengeValue"] = "PENDING", nil, s.challenge(name)
				delete(s.domainChecks, name)
			}
			data(w, map[string]any{"deleteDnsZone": true})
		}
	case has("dnsZone"):
		name := strOf(v, "name")
		switch zone, ok := s.Zones[name]; {
		case ok:
			data(w, map[string]any{"dnsZone": zone})
		case name == fakeZone:
			data(w, map[string]any{"dnsZone": offeredZone()})
		default:
			gqlError(w, "NOT_FOUND", "DNS zone "+name+" not found")
		}

	// ---- published hosts ("unexposeHost" first: the other name is part of it)
	case has("unexposeHost"):
		host := strOf(v, "host")
		_, ok := s.Exposures[host]
		switch {
		case off("Publishing hostnames is"):
		case !ok:
			gqlError(w, "NOT_FOUND", "Host "+host+" is not published")
		default:
			delete(s.Exposures, host)
			delete(s.pendingLeft, host)
			data(w, map[string]any{"unexposeHost": true})
		}
	case has("exposeHost"):
		host := strOf(input, "host")
		target, _ := input["target"].(map[string]any)
		known, exists := s.Exposures[host]
		had, _ := known["target"].(map[string]any) // the target the host has, if any
		skip, says := target["insecureSkipVerify"].(bool)
		toApp, refused := strOf(target, "app"), ""
		if toApp != "" {
			if len(target) != 1 {
				refused = "Give an app, or an address with its port and scheme"
			} else if in, there := s.Apps[toApp]; !there || in["visibility"] == "PRIVATE" {
				refused = "There is no public app " + toApp
			}
			target, skip, says = map[string]any{"address": toApp + "." + tenant + ".example.test", "port": 443, "scheme": "HTTPS"}, false, true
		}
		switch {
		case refused != "":
			fieldError(w, "target.app", refused)
		case off("Publishing hostnames is"):
		case !plainName(host):
			gqlError(w, "BAD_USER_INPUT", "Give a plain domain name in lower case, such as shop.example.com")
		case s.ownDomain(host) == "" && !strings.HasSuffix(host, "."+tenant+fakeHostSuffix):
			gqlError(w, "BAD_USER_INPUT", "Publish a name under your platform domain or under a verified domain of your own")
		case target["scheme"] != "HTTP" && target["scheme"] != "HTTPS":
			gqlError(w, "BAD_USER_INPUT", "The scheme must be HTTP or HTTPS")
		case target["scheme"] == "HTTPS" && !says && had["scheme"] != "HTTPS":
			gqlError(w, "BAD_USER_INPUT", "Say whether the HTTPS target's certificate is verified: insecureSkipVerify")
		default:
			if !exists {
				known = map[string]any{"host": host, "status": "ACTIVE", "basicAuthUser": nil}
				if s.PendingReads > 0 {
					known["status"], s.pendingLeft[host] = "PENDING", s.PendingReads
				}
				s.Exposures[host] = known
			}
			if target["scheme"] == "HTTPS" && !says {
				skip, _ = had["insecureSkipVerify"].(bool)
			}
			known["target"] = map[string]any{
				"address": target["address"], "port": target["port"], "scheme": target["scheme"],
				"insecureSkipVerify": target["scheme"] == "HTTPS" && skip, "app": nil,
			}
			if toApp != "" {
				known["target"].(map[string]any)["app"] = toApp //nolint:forcetypeassert // made above
			}
			known["tls"], known["refused"] = "AUTO", s.HostRefused
			if tls := strOf(input, "tls"); tls != "" {
				known["tls"] = tls
			}
			// A sign-in that is left out is kept; null removes it.
			if auth, given := input["basicAuth"]; given {
				known["basicAuthUser"] = nil
				if login, ok := auth.(map[string]any); ok {
					if len(strOf(login, "password")) < 8 {
						gqlError(w, "BAD_USER_INPUT", "The password is 8 to 256 characters")
						return true
					}
					known["basicAuthUser"] = login["username"]
				}
			}
			data(w, map[string]any{"exposeHost": s.exposureJSON(known, tenant)})
		}
	case has("exposure"):
		host := strOf(v, "host")
		known, ok := s.Exposures[host]
		switch {
		case off("Publishing hostnames is"):
		case !ok:
			gqlError(w, "NOT_FOUND", "Host "+host+" is not published")
		default:
			if s.pendingLeft[host] > 0 {
				s.pendingLeft[host]--
			} else {
				known["status"] = "ACTIVE"
			}
			data(w, map[string]any{"exposure": s.exposureJSON(known, tenant)})
		}
	default:
		return false
	}
	return true
}

// offeredZone is the zone the fake API offers to every tenant.
func offeredZone() map[string]any {
	return map[string]any{"name": fakeZone, "status": "ACTIVE", "nameservers": []string{}, "delegated": false, "createdAt": nil}
}

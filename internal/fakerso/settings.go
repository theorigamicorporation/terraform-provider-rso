// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// settings holds how buckets behave and who may use them, connection poolers,
// notification channels and the apps of the marketplace.
type settings struct {
	// BucketSettings are the settings of each bucket, as the platform has them.
	BucketSettings map[string]map[string]any
	// KeyScopes are the buckets of the access keys that are limited.
	KeyScopes map[string][]any
	// BucketAccess maps "app/name" and the like to what it may use; one without
	// access is not in it.
	BucketAccess map[string][]any
	// RefuseBucketAccess makes setting the buckets fail.
	RefuseBucketAccess bool
	// Poolers maps "cluster/type" to the pooler.
	Poolers map[string]map[string]any
	// AlertChannels hold the create input too, by id.
	AlertChannels map[string]map[string]any
	// Marketplace are the installed apps, by id. MarketplaceFails is the reason
	// an installation fails with.
	Marketplace      map[string]map[string]any
	MarketplaceFails string
}

func newSettings() settings {
	return settings{
		BucketSettings: map[string]map[string]any{}, KeyScopes: map[string][]any{}, BucketAccess: map[string][]any{},
		Poolers: map[string]map[string]any{}, AlertChannels: map[string]map[string]any{}, Marketplace: map[string]map[string]any{},
	}
}

func newBucketSettings(name string, lock any) map[string]any {
	versioning := "OFF"
	if lock != nil {
		versioning = "ENABLED"
	}
	return map[string]any{
		"name": name, "versioning": versioning, "publicRead": false, "publicUrl": nil, "lifecycleAvailable": true,
		"lifecycleRules": []any{}, "corsRules": []any{}, "objectLock": lock,
	}
}

// handleBucketSettings answers the operations on the settings of a bucket.
func (s *Server) handleBucketSettings(w http.ResponseWriter, has func(string) bool, v map[string]any) bool {
	switch {
	case has("bucketSettings"), has("setBucketVersioning"), has("setBucketPublicRead"), has("setBucketLifecycleRules"), has("setBucketCorsRules"), has("setBucketDefaultRetention"):
	default:
		return false
	}
	op, name := s.Requests[len(s.Requests)-1], strOf(v, "name")
	held := s.BucketSettings[name]
	if held == nil {
		gqlError(w, "NOT_FOUND", "Bucket not found")
		return true
	}
	switch op {
	case "setBucketVersioning":
		if v["enabled"] != true && held["objectLock"] != nil {
			gqlError(w, "CONFLICT", "A bucket with object lock keeps its versions")
			return true
		}
		held["versioning"] = "ENABLED"
		if v["enabled"] != true {
			held["versioning"] = "SUSPENDED"
		}
	case "setBucketPublicRead":
		held["publicRead"], held["publicUrl"] = v["public"], nil
		if v["public"] == true {
			held["publicUrl"] = "https://s3.example.test/tmock0001-" + name + "/"
		}
	case "setBucketLifecycleRules":
		held["lifecycleRules"] = v["rules"]
	case "setBucketCorsRules":
		// The platform names every list of a rule, also an empty one.
		rules, _ := v["rules"].([]any)
		for _, rule := range rules {
			r, _ := rule.(map[string]any)
			r["allowedHeaders"], r["exposedHeaders"] = orElse(r, "allowedHeaders", []any{}), orElse(r, "exposedHeaders", []any{})
		}
		held["corsRules"] = rules
	case "setBucketDefaultRetention":
		if held["objectLock"] == nil {
			gqlError(w, "CONFLICT", "The bucket was created without object lock")
			return true
		}
		held["objectLock"] = map[string]any{"defaultRetentionDays": v["days"]}
	}
	data(w, map[string]any{"settings": held})
	return true
}

// grants are the buckets a call names, and whether it names any. It answers
// the call itself, and reports false, when one is not there.
func (s *Server) grants(w http.ResponseWriter, v map[string]any) (list []any, named, ok bool) {
	list, named = v["buckets"].([]any)
	for _, entry := range list {
		e, _ := entry.(map[string]any)
		if !s.Buckets[strOf(e, "name")] {
			fieldError(w, "buckets", "There is no bucket "+strOf(e, "name"))
			return nil, named, false
		}
	}
	return list, named, true
}

// forgetBucket takes a deleted bucket out of every list.
func (s *Server) forgetBucket(name string) {
	delete(s.BucketSettings, name)
	for _, lists := range []map[string][]any{s.KeyScopes, s.BucketAccess} {
		for key, list := range lists {
			lists[key] = slices.DeleteFunc(list, func(entry any) bool {
				e, _ := entry.(map[string]any)
				return e["name"] == name
			})
		}
	}
}

// handleBucketAccess answers the operations on the access of apps, workers and
// scheduled jobs to buckets.
func (s *Server) handleBucketAccess(w http.ResponseWriter, has func(string) bool, v map[string]any) bool {
	name := strOf(v, "name")
	for kind, there := range map[string]bool{"App": s.Apps[name] != nil, "Worker": s.Workers[name] != nil, "ScheduledJob": s.Jobs[name] != nil} {
		lower := strings.ToLower(kind[:1]) + kind[1:]
		read, enable, set, disable := has(lower+"Identity"), has("enable"+kind+"Identity"), has("set"+kind+"IdentityBuckets"), has("disable"+kind+"Identity")
		if !read && !enable && !set && !disable {
			continue
		}
		key := lower + "/" + name
		held, on := s.BucketAccess[key]
		switch {
		case !there:
			gqlError(w, "NOT_FOUND", "There is no "+lower+" "+name)
			return true
		case enable && !on:
			held, on = []any{}, true
			s.BucketAccess[key] = held
		case set && (!on || s.RefuseBucketAccess):
			gqlError(w, "CONFLICT", "The buckets cannot be set now")
			return true
		case set:
			grants, _, ok := s.grants(w, v)
			if !ok {
				return true
			}
			held = grants
			s.BucketAccess[key] = held
		case disable:
			delete(s.BucketAccess, key)
			held, on = []any{}, false
		}
		data(w, map[string]any{"access": map[string]any{"enabled": on, "buckets": held, "lastUsedAt": nil}})
		return true
	}
	return false
}

// postgresMajor is the version a cluster runs.
func postgresMajor(input map[string]any) any {
	spec, _ := input["spec"].(map[string]any)
	return orElse(spec, "majorVersion", 18.0)
}

// handlePoolers answers the operations on connection poolers.
func (s *Server) handlePoolers(w http.ResponseWriter, has func(string) bool, v, input map[string]any, tenant string) bool {
	switch {
	case has("postgresPooling"):
		cluster := strOf(v, "cluster")
		if s.Postgres[cluster] == nil {
			gqlError(w, "NOT_FOUND", "Cluster not found")
			return true
		}
		poolers := []map[string]any{}
		for _, key := range sortedKeys(s.Poolers) {
			if strings.HasPrefix(key, cluster+"/") {
				poolers = append(poolers, s.Poolers[key])
			}
		}
		data(w, map[string]any{"postgresPooling": map[string]any{"available": true, "poolers": poolers, "instanceVcpu": 0.1, "instanceRamGb": 0.125}})
	case has("setPostgresPooler"):
		cluster, kind := strOf(input, "clusterName"), fmt.Sprint(orElse(input, "type", "RW"))
		if s.Postgres[cluster] == nil {
			gqlError(w, "NOT_FOUND", "Cluster not found")
			return true
		}
		held := s.Poolers[cluster+"/"+kind]
		if held == nil {
			held = map[string]any{
				"type": kind, "host": cluster + "-pooler-" + strings.ToLower(kind) + "." + tenant + ".svc.cluster.local", "port": 5432,
				"poolMode": "SESSION", "poolSize": 20.0, "instances": 1.0, "maxClientConnections": 1000, "status": "pending",
			}
			s.Poolers[cluster+"/"+kind] = held
		}
		for _, field := range []string{"poolMode", "poolSize", "instances"} {
			held[field] = orElse(input, field, held[field])
		}
		data(w, map[string]any{"setPostgresPooler": held})
	case has("removePostgresPooler"):
		delete(s.Poolers, strOf(v, "cluster")+"/"+fmt.Sprint(orElse(v, "type", "RW")))
		data(w, map[string]any{"removePostgresPooler": true})
	default:
		return false
	}
	return true
}

// channelOut is a channel as the platform shows it: without what may let its
// holder in.
func channelOut(c map[string]any) map[string]any {
	out := maps.Clone(c)
	secret, url := strOf(c, "secret"), strOf(c, "url")
	delete(out, "secret")
	delete(out, "url")
	out["hasSecret"], out["recipients"], out["destination"] = secret != "", orElse(c, "recipients", []any{}), nil
	if scheme, rest, ok := strings.Cut(url, "://"); ok {
		host, _, _ := strings.Cut(rest, "/")
		out["destination"] = scheme + "://" + host
	}
	return out
}

// handleAlertChannels answers the operations on notification channels.
func (s *Server) handleAlertChannels(w http.ResponseWriter, has func(string) bool, v, input map[string]any) bool {
	id := strOf(v, "id")
	switch {
	case has("createMetricAlertChannel"):
		id = s.nextID()
		channel := maps.Clone(input)
		channel["id"] = id
		s.AlertChannels[id] = channel
		data(w, map[string]any{"createMetricAlertChannel": channelOut(channel)})
	case has("metricAlertChannel"), has("updateMetricAlertChannel"), has("deleteMetricAlertChannel"):
		op, channel := s.Requests[len(s.Requests)-1], s.AlertChannels[id]
		if channel == nil {
			gqlError(w, "NOT_FOUND", "No such channel")
			return true
		}
		if op == "deleteMetricAlertChannel" {
			delete(s.AlertChannels, id)
			for _, rule := range s.AlertRules {
				ids, _ := rule["channelIds"].([]any)
				rule["channelIds"] = slices.DeleteFunc(ids, func(one any) bool { return one == id })
			}
			data(w, map[string]any{op: true})
			return true
		}
		maps.Copy(channel, input)
		data(w, map[string]any{op: channelOut(channel)})
	default:
		return false
	}
	return true
}

// handleMarketplace answers the operations on apps of the marketplace.
func (s *Server) handleMarketplace(w http.ResponseWriter, has func(string) bool, v, input map[string]any) bool {
	id := strOf(v, "id")
	held := s.Marketplace[id]
	switch {
	case has("installMarketplaceApp"):
		id = "mi-" + s.nextID()
		slug := orElse(input, "slug", id)
		held = map[string]any{
			"id": id, "app": input["app"], "plan": input["plan"], "adminEmail": input["adminEmail"], "slug": slug, "state": "PROVISIONING", "health": "UNKNOWN",
			"version": "1.0.0", "url": fmt.Sprintf("https://%v.apps.example.test", slug), "customDomains": []any{}, "createdAt": "2026-01-01T00:00:00Z",
		}
		s.Marketplace[id] = held
	case has("marketplaceInstance"):
		// It is up the second time it is looked at.
		switch {
		case held == nil:
		case s.MarketplaceFails != "" && held["state"] == "PROVISIONING":
			held["state"], held["statusMessage"] = "FAILED", s.MarketplaceFails
		case held["state"] == "PROVISIONING" && held["looked"] == true:
			held["state"] = "ACTIVE"
		}
		if held != nil {
			held["looked"] = true
		}
	case has("changeMarketplaceInstancePlan"):
		held["plan"] = v["plan"]
	case has("attachMarketplaceInstanceDomain"):
		hosts, _ := held["customDomains"].([]any)
		held["customDomains"] = append(hosts, v["host"])
	case has("detachMarketplaceInstanceDomain"):
		hosts, _ := held["customDomains"].([]any)
		held["customDomains"] = slices.DeleteFunc(hosts, func(host any) bool { return host == v["host"] })
	case has("terminateMarketplaceInstance"):
		held["state"] = "TERMINATED"
	default:
		return false
	}
	if held == nil {
		data(w, map[string]any{"instance": nil})
		return true
	}
	data(w, map[string]any{"instance": held})
	return true
}

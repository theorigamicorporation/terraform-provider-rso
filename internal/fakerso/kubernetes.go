// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso

import (
	"net/http"
	"regexp"
	"slices"
)

// kubernetes holds the managed clusters.
type kubernetes struct {
	Clusters map[string]*Cluster
	// ClusterFailure makes the clusters created from now on fail with it.
	ClusterFailure string
	// NoAutoscaler answers like a platform that runs none.
	NoAutoscaler bool
}

// Cluster is a managed Kubernetes cluster. Every change leaves it busy for a
// few looks.
type Cluster struct {
	Name, Version, Target, Status, Reason string
	ControlPlane                          map[string]any
	Pools                                 []map[string]any
	busy                                  int
}

// clusterBusy is how many times a changing cluster is read before it is done.
const clusterBusy = 2

func newKubernetes() kubernetes { return kubernetes{Clusters: map[string]*Cluster{}} }

var clusterVersions = []string{"1.34.1", "1.33.5", "1.33.4", "1.32.9"}

var clusterNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,18}[a-z0-9]$`)

func (c *Cluster) pool(name string) map[string]any {
	for _, pool := range c.Pools {
		if pool["name"] == name {
			return pool
		}
	}
	return nil
}

func (c *Cluster) out() map[string]any {
	out := map[string]any{
		"id": c.Name, "name": c.Name, "status": c.Status, "statusReason": nil, "version": c.Version, "targetVersion": nil,
		"endpoint": "https://192.0.2.10:6443", "createdAt": "2026-01-01T00:00:00Z", "controlPlane": c.ControlPlane, "pools": c.Pools,
		"kubeconfigAvailable": c.Status == "READY",
	}
	if c.Reason != "" {
		out["statusReason"] = c.Reason
	}
	if c.Target != "" {
		out["targetVersion"] = c.Target
	}
	if c.Status == "PROVISIONING" {
		out["endpoint"] = nil
	}
	return out
}

// look moves a busy cluster on. It reports false for one that is gone.
func (s *Server) look(c *Cluster) bool {
	if c.busy > 0 {
		c.busy--
		return true
	}
	switch {
	case c.Status == "DELETING":
		delete(s.Clusters, c.Name)
		return false
	case c.Reason != "":
		c.Status = "FAILED"
	default:
		if c.Target != "" {
			c.Version, c.Target = c.Target, ""
		}
		c.Status = "READY"
	}
	return true
}

// workers is how many nodes the pools may come to.
func (c *Cluster) workers() int64 {
	n := int64(0)
	for _, pool := range c.Pools {
		if bounds, ok := pool["autoscaling"].(map[string]any); ok {
			n += number(bounds["maxReplicas"])
		} else {
			n += number(pool["replicas"])
		}
	}
	return n
}

// handleKubernetes answers the operations on managed clusters.
func (s *Server) handleKubernetes(w http.ResponseWriter, has func(string) bool, v, input map[string]any) bool {
	switch {
	case has("tenantClusterOptions"):
		data(w, map[string]any{"tenantClusterOptions": map[string]any{"available": true, "versions": clusterVersions,
			"defaultVersion": clusterVersions[0], "autoscalerAvailable": !s.NoAutoscaler}})
		return true
	case has("createTenantCluster"):
		name, version := strOf(input, "name"), strOf(input, "version")
		if !clusterNamePattern.MatchString(name) {
			fieldError(w, "name", "The name must be 3 to 20 characters")
			return true
		}
		if s.Clusters[name] != nil {
			gqlError(w, "CONFLICT", "A cluster of this name exists")
			return true
		}
		if version == "" {
			version = clusterVersions[0]
		}
		cp := map[string]any{"name": "control-plane", "replicas": 1.0, "vcpu": 2.0, "ramGb": 4.0, "diskGb": 30.0}
		if given, ok := input["controlPlane"].(map[string]any); ok {
			for key, value := range given {
				cp[key] = value
			}
		}
		c := &Cluster{Name: name, Version: version, Status: "PROVISIONING", Reason: s.ClusterFailure, ControlPlane: cp, busy: clusterBusy}
		pools, _ := input["pools"].([]any)
		for _, entry := range pools {
			pool, _ := entry.(map[string]any)
			c.Pools = append(c.Pools, pool)
		}
		s.Clusters[name] = c
		data(w, map[string]any{"createTenantCluster": c.out()})
		return true
	case has("tenantCluster"), has("deleteTenantCluster"), has("tenantClusterKubeconfig"), has("scaleTenantClusterPool"),
		has("setTenantClusterPoolAutoscaling"), has("addTenantClusterPool"), has("removeTenantClusterPool"), has("upgradeTenantCluster"):
	default:
		return false
	}
	op, name := s.Requests[len(s.Requests)-1], strOf(v, "cluster")
	if name == "" {
		name = strOf(v, "name")
	}
	c := s.Clusters[name]
	if c == nil || (op == "tenantCluster" && !s.look(c)) {
		gqlError(w, "NOT_FOUND", `No cluster named "`+name+`"`)
		return true
	}
	pool := c.pool(strOf(v, "pool"))
	switch op {
	case "tenantCluster":
		data(w, map[string]any{op: c.out()})
		return true
	case "tenantClusterKubeconfig":
		if c.Status != "READY" {
			gqlError(w, "CONFLICT", "The cluster's API is not up yet; try again shortly")
			return true
		}
		data(w, map[string]any{op: "apiVersion: v1\nkind: Config\ncurrent-context: " + name + "\n# " + strOf(v, "kind") + "\n"})
		return true
	case "deleteTenantCluster":
		c.Status, c.busy = "DELETING", clusterBusy
		data(w, map[string]any{op: true})
		return true
	case "upgradeTenantCluster":
		if c.Status != "READY" {
			gqlError(w, "CONFLICT", "A cluster can be upgraded once it is ready")
			return true
		}
		c.Target, c.Status, c.busy = strOf(v, "version"), "UPGRADING", clusterBusy
		data(w, map[string]any{op: c.out()})
		return true
	case "addTenantClusterPool":
		added, _ := v["pool"].(map[string]any)
		if added == nil {
			added = input
		}
		if len(c.Pools) == 4 || c.pool(strOf(added, "name")) != nil {
			fieldError(w, "pools", "A cluster has at most 4 pools of different names")
			return true
		}
		c.Pools = append(c.Pools, added)
	default:
		if pool == nil {
			gqlError(w, "NOT_FOUND", `No pool named "`+strOf(v, "pool")+`"`)
			return true
		}
	}
	switch op {
	case "scaleTenantClusterPool":
		if pool["autoscaling"] != nil {
			gqlError(w, "CONFLICT", "The pool is autoscaled")
			return true
		}
		pool["replicas"] = v["replicas"]
	case "setTenantClusterPoolAutoscaling":
		pool["autoscaling"] = v["autoscaling"]
		if bounds, ok := v["autoscaling"].(map[string]any); ok {
			replicas, _ := pool["replicas"].(float64)
			low, _ := bounds["minReplicas"].(float64)
			high, _ := bounds["maxReplicas"].(float64)
			pool["replicas"] = min(max(replicas, low), high)
		}
	case "removeTenantClusterPool":
		c.Pools = slices.DeleteFunc(c.Pools, func(p map[string]any) bool { return p["name"] == pool["name"] })
	}
	if c.workers() > 20 {
		fieldError(w, "pools", "A cluster has at most 20 worker nodes")
		return true
	}
	c.Status, c.busy = "SCALING", clusterBusy
	data(w, map[string]any{op: c.out()})
	return true
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

// Package fakerso is an in-memory stand-in for the RSO gateway, enough for the
// provider's acceptance tests and for trying the examples without an account.
package fakerso

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
)

// apiErrorMessage is the message the platform sends with its errors, spelling
// included.
const apiErrorMessage = "API Error occured" //nolint:misspell // copied from the platform

type Server struct {
	*httptest.Server
	mu sync.Mutex

	Registries map[string]bool
	Apps       map[string]map[string]any
	Postgres   map[string]map[string]any
	VMs        map[int64]map[string]any
	Accounts   map[string]string
	Buckets    map[string]bool
	BucketKeys map[string]string
	Tasks      map[string]int64
	// ExternalServices and IngressRoutes hold the create input, by name.
	ExternalServices map[string]map[string]any
	IngressRoutes    map[string]map[string]any
	// Secrets maps name to its keys; Databases maps name to the create input.
	Secrets   map[string][]string
	Databases map[string]map[string]any
	nextVMID  int64
	// SSHKeys maps id to the stored key.
	SSHKeys   map[string]map[string]any
	nextKeyID int
	// Requests records operation names for assertions.
	Requests []string
	messaging
}

func newServer() *Server {
	s := &Server{
		Registries: map[string]bool{}, Apps: map[string]map[string]any{}, Postgres: map[string]map[string]any{},
		VMs: map[int64]map[string]any{}, Accounts: map[string]string{}, Buckets: map[string]bool{}, BucketKeys: map[string]string{}, Tasks: map[string]int64{}, nextVMID: 1000,
		ExternalServices: map[string]map[string]any{}, IngressRoutes: map[string]map[string]any{},
		Secrets: map[string][]string{},
		SSHKeys: map[string]map[string]any{}, Databases: map[string]map[string]any{},
	}
	s.messaging = newMessaging()
	return s
}

// New starts a fake API on a free local port; close it when done.
func New() *Server {
	s := newServer()
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

// NewOn starts a fake API on the given address, for trying the examples by hand.
func NewOn(addr string) (*Server, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := newServer()
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(s.handle))
	s.Listener = listener
	s.Start()
	return s, nil
}

func gqlError(w http.ResponseWriter, code, msg string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"errors": []map[string]any{{"message": msg, "extensions": map[string]any{"code": code}}}, "data": nil,
	})
}

func data(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": v}) }

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" || r.Header.Get("X-Tenant") == "" {
		gqlError(w, "AUTHENTICATION_ERROR", apiErrorMessage)
		return
	}
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := req.Variables
	input, _ := v["input"].(map[string]any)
	str := func(m map[string]any, k string) string { x, _ := m[k].(string); return x }
	has := func(op string) bool {
		if strings.Contains(req.Query, op+"(") || strings.Contains(req.Query, "{ "+op+" ") {
			s.Requests = append(s.Requests, op)
			return true
		}
		return false
	}
	tenant := r.Header.Get("X-Tenant")

	if has("regionClusterId") {
		data(w, map[string]any{"regionClusterId": "cluster-1"})
		return
	}
	if s.handleMessaging(w, has, v, input) {
		return
	}
	switch {
	// ---- registries
	case has("createDockerRegistry"):
		name := str(input, "name")
		s.Registries[name] = true
		data(w, map[string]any{"createDockerRegistry": registry(name)})
	case has("deleteDockerRegistry"):
		delete(s.Registries, str(v, "name"))
		data(w, map[string]any{"deleteDockerRegistry": true})
	case has("dockerRegistry"):
		if s.Registries[str(v, "name")] {
			data(w, map[string]any{"dockerRegistry": registry(str(v, "name"))})
		} else {
			data(w, map[string]any{"dockerRegistry": nil})
		}

	// ---- apps
	case has("createKnativeService"), has("updateKnativeService"):
		name := str(input, "name")
		s.Apps[name] = input
		key := "createKnativeService"
		if strings.Contains(req.Query, "updateKnativeService") {
			key = "updateKnativeService"
		}
		data(w, map[string]any{key: app(name, tenant, input)})
	case has("deleteKnativeService"):
		delete(s.Apps, str(v, "n"))
		data(w, map[string]any{"deleteKnativeService": true})
	case has("knativeServiceByCluster"):
		if in, ok := s.Apps[str(v, "n")]; ok {
			data(w, map[string]any{"knativeServiceByCluster": app(str(v, "n"), tenant, in)})
		} else {
			gqlError(w, "NOT_FOUND", "Knative service not found")
		}

	// ---- external services, ingress routes (the edge API answers 404 as code "404")
	case has("createExternalService"):
		name := str(input, "name")
		if _, ok := s.ExternalServices[name]; ok {
			gqlError(w, "409", apiErrorMessage)
			return
		}
		s.ExternalServices[name] = input
		data(w, map[string]any{"createExternalService": input})
	case has("deleteExternalService"):
		delete(s.ExternalServices, str(v, "id"))
		data(w, map[string]any{"deleteExternalService": true})
	case has("externalService"):
		if in, ok := s.ExternalServices[str(v, "id")]; ok {
			data(w, map[string]any{"externalService": in})
		} else {
			gqlError(w, "404", apiErrorMessage)
		}
	case has("createIngressRoute"):
		name := str(input, "name")
		routes, _ := input["routes"].([]any)
		for _, rt := range routes {
			services, _ := rt.(map[string]any)["services"].([]any)
			for _, svc := range services {
				id, _ := svc.(map[string]any)["externalServiceId"].(string)
				if _, ok := s.ExternalServices[id]; !ok {
					gqlError(w, "404", apiErrorMessage)
					return
				}
			}
		}
		s.IngressRoutes[name] = input
		data(w, map[string]any{"createIngressRoute": map[string]any{"name": name}})
	case has("deleteIngressRoute"):
		delete(s.IngressRoutes, str(v, "id"))
		data(w, map[string]any{"deleteIngressRoute": true})
	case has("ingressRoute"):
		if in, ok := s.IngressRoutes[str(v, "id")]; ok {
			data(w, map[string]any{"ingressRoute": in})
		} else {
			gqlError(w, "404", apiErrorMessage)
		}

	// ---- secrets
	case has("createSecret"), has("updateSecret"):
		name := str(input, "name")
		_, exists := s.Secrets[name]
		update := strings.Contains(req.Query, "updateSecret")
		if !update && exists {
			gqlError(w, "INTERNAL_SERVER_ERROR", `secrets "`+name+`" already exists`)
			return
		}
		if update && !exists {
			gqlError(w, "NOT_FOUND", `Secret "`+name+`" not found`)
			return
		}
		keys := []string{}
		items, _ := input["data"].([]any)
		for _, it := range items {
			k, _ := it.(map[string]any)["key"].(string)
			keys = append(keys, k)
		}
		s.Secrets[name] = keys
		key := "createSecret"
		if update {
			key = "updateSecret"
		}
		data(w, map[string]any{key: map[string]any{"name": name, "type": "Opaque"}})
	case has("deleteSecret"):
		name := str(v, "name")
		if _, ok := s.Secrets[name]; !ok {
			gqlError(w, "NOT_FOUND", `Secret "`+name+`" not found`)
			return
		}
		delete(s.Secrets, name)
		data(w, map[string]any{"deleteSecret": true})
	case has("secrets"):
		out := []map[string]any{}
		for name := range s.Secrets {
			out = append(out, map[string]any{"name": name, "type": "Opaque"})
		}
		data(w, map[string]any{"secrets": out})

	// ---- postgres databases
	case has("createPostgresDatabase"):
		if _, ok := s.Postgres[str(input, "clusterName")]; !ok {
			gqlError(w, "NOT_FOUND", "cluster not found")
			return
		}
		s.Databases[str(input, "name")] = input
		data(w, map[string]any{"createPostgresDatabase": input})
	case has("updatePostgresDatabase"):
		db, ok := s.Databases[str(input, "name")]
		if !ok || str(db, "clusterName") != str(input, "clusterName") {
			gqlError(w, "NOT_FOUND", "Database not found")
			return
		}
		for _, k := range []string{"owner", "databaseReclaimPolicy"} {
			if val := str(input, k); val != "" {
				db[k] = val
			}
		}
		data(w, map[string]any{"updatePostgresDatabase": db})
	case has("deletePostgresDatabase"):
		db, ok := s.Databases[str(v, "n")]
		if !ok || str(db, "clusterName") != str(v, "cn") {
			gqlError(w, "NOT_FOUND", "Database not found")
			return
		}
		delete(s.Databases, str(v, "n"))
		data(w, map[string]any{"deletePostgresDatabase": true})
	case has("postgresDatabasesByCluster"):
		items := []map[string]any{}
		for _, db := range s.Databases {
			if str(db, "clusterName") == str(v, "cn") {
				items = append(items, db)
			}
		}
		data(w, map[string]any{"postgresDatabasesByCluster": map[string]any{"items": items}})

	// ---- postgres
	case has("createPostgresCluster"), has("updatePostgresCluster"):
		name := str(input, "name")
		s.Postgres[name] = input
		key := "createPostgresCluster"
		if strings.Contains(req.Query, "updatePostgresCluster") {
			key = "updatePostgresCluster"
		}
		data(w, map[string]any{key: pg(name, tenant, input)})
	case has("deletePostgresCluster"):
		delete(s.Postgres, str(v, "n"))
		data(w, map[string]any{"deletePostgresCluster": true})
	case has("postgresClusterByCluster"):
		if in, ok := s.Postgres[str(v, "n")]; ok {
			data(w, map[string]any{"postgresClusterByCluster": pg(str(v, "n"), tenant, in)})
		} else {
			gqlError(w, "NOT_FOUND", "cluster not found")
		}

	// ---- SSH keys
	case has("addSshKey"), has("addPersonalSshKey"):
		addOp, addScope := "addSshKey", "TENANT"
		if strings.Contains(req.Query, "addPersonalSshKey") {
			addOp, addScope = "addPersonalSshKey", "PERSONAL"
		}
		line := strings.Fields(str(input, "publicKey"))
		if strings.Contains(str(input, "publicKey"), "PRIVATE KEY") || len(line) < 2 {
			gqlError(w, "VALIDATION_ERROR", "Invalid SSH key")
			return
		}
		blob, err := base64.StdEncoding.DecodeString(line[1])
		if err != nil {
			gqlError(w, "VALIDATION_ERROR", "Invalid SSH key")
			return
		}
		sum := sha256.Sum256(blob)
		fingerprint := "SHA256:" + strings.TrimRight(base64.StdEncoding.EncodeToString(sum[:]), "=")
		for _, k := range s.SSHKeys {
			if k["fingerprint"] == fingerprint {
				gqlError(w, "VALIDATION_ERROR", "SSH key already exists")
				return
			}
		}
		s.nextKeyID++
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", s.nextKeyID)
		s.SSHKeys[id] = map[string]any{
			"id": id, "name": str(input, "name"), "scope": addScope, "keyType": line[0],
			"fingerprint": fingerprint, "publicKey": line[0] + " " + line[1], "usable": true,
		}
		data(w, map[string]any{addOp: s.SSHKeys[id]})
	case has("renameSshKey"), has("renamePersonalSshKey"):
		k, ok := s.SSHKeys[str(v, "id")]
		if !ok {
			gqlError(w, "NOT_FOUND", "SSH key not found")
			return
		}
		// The shared operations do not reach a personal key, nor the other way round.
		renameOp := "renameSshKey"
		if strings.Contains(req.Query, "renamePersonalSshKey") {
			renameOp = "renamePersonalSshKey"
		}
		if (k["scope"] == "PERSONAL") != (renameOp == "renamePersonalSshKey") {
			gqlError(w, "NOT_FOUND", "SSH key not found")
			return
		}
		k["name"] = str(v, "name")
		data(w, map[string]any{renameOp: k})
	case has("deleteSshKey"), has("deletePersonalSshKey"):
		deleteOp := "deleteSshKey"
		if strings.Contains(req.Query, "deletePersonalSshKey") {
			deleteOp = "deletePersonalSshKey"
		}
		if k, ok := s.SSHKeys[str(v, "id")]; ok && (k["scope"] == "PERSONAL") != (deleteOp == "deletePersonalSshKey") {
			gqlError(w, "NOT_FOUND", "SSH key not found")
			return
		}
		delete(s.SSHKeys, str(v, "id"))
		data(w, map[string]any{deleteOp: true})
	case has("sshKeys"):
		items := []map[string]any{}
		for _, k := range s.SSHKeys {
			items = append(items, k)
		}
		data(w, map[string]any{"sshKeys": items})
	case has("sshKey"):
		if k, ok := s.SSHKeys[str(v, "id")]; ok {
			data(w, map[string]any{"sshKey": k})
		} else {
			data(w, map[string]any{"sshKey": nil})
		}

	// ---- instances
	case has("createQemuFromTemplate"):
		if cpus, _ := input["cpus"].(float64); cpus > 64 {
			gqlError(w, "QUOTA_EXCEEDED", "Quota exceeded for vcpu: using 0, requested 128 more, limit 16")
			return
		}
		ids, _ := input["sshKeyIds"].([]any)
		for _, id := range ids {
			if _, ok := s.SSHKeys[fmt.Sprint(id)]; !ok {
				gqlError(w, "VALIDATION_ERROR", "Unknown SSH key")
				return
			}
		}
		s.nextVMID++
		id := s.nextVMID
		s.VMs[id] = map[string]any{"name": input["name"], "cores": input["cpus"], "memory": input["memory"], "status": "running", "sshKeyIds": ids}
		task := fmt.Sprintf("task-%d", id)
		s.Tasks[task] = id
		data(w, map[string]any{"createQemuFromTemplate": task})
	case has("taskProgress"):
		id := s.Tasks[str(v, "id")]
		data(w, map[string]any{"taskProgress": map[string]any{
			"taskId": str(v, "id"), "status": "COMPLETED", "progress": 100,
			"result": fmt.Sprintf(`{"vmid":%d}`, id),
		}})
	case has("resizeQemuDisk"):
		data(w, map[string]any{"resizeQemuDisk": true})
	case has("resizeQemu"):
		id, _ := input["vmid"].(float64)
		if vm, ok := s.VMs[int64(id)]; ok {
			vm["cores"], vm["memory"] = input["cpus"], input["memory"]
		}
		data(w, map[string]any{"resizeQemu": true})
	case has("stopQemu"):
		id, _ := v["id"].(float64)
		if vm, ok := s.VMs[int64(id)]; ok {
			vm["status"] = "stopped"
		}
		data(w, map[string]any{"stopQemu": true})
	case has("deleteQemu"):
		id, _ := v["id"].(float64)
		delete(s.VMs, int64(id))
		data(w, map[string]any{"deleteQemu": true})
	case has("allQemuTemplates"):
		data(w, map[string]any{"allQemuTemplates": map[string]any{"items": []map[string]any{
			{"id": "ubuntu-26.04", "name": "ubuntu-26.04", "description": "Ubuntu 26.04"},
		}}})
	case has("allQemus"):
		items := []map[string]any{}
		for id, vm := range s.VMs {
			items = append(items, vmOut(id, vm))
		}
		data(w, map[string]any{"allQemus": map[string]any{"items": items}})
	case has("qemu"):
		id, _ := strconv.ParseInt(str(v, "id"), 10, 64)
		if vm, ok := s.VMs[id]; ok {
			data(w, map[string]any{"qemu": vmOut(id, vm)})
		} else {
			gqlError(w, "NOT_FOUND", "VM not found")
		}

	// ---- service accounts
	case has("createServiceAccount"):
		id := fmt.Sprintf("sa-%d", len(s.Accounts)+1)
		s.Accounts[id] = str(input, "name")
		data(w, map[string]any{"createServiceAccount": map[string]any{
			"token": "tok-" + id, "serviceAccount": map[string]any{"id": id, "name": str(input, "name"), "status": "ACTIVE"},
		}})
	case has("deleteServiceAccount"):
		delete(s.Accounts, str(v, "id"))
		data(w, map[string]any{"deleteServiceAccount": true})
	case has("serviceAccounts"):
		out := []map[string]any{}
		for id, name := range s.Accounts {
			out = append(out, map[string]any{"id": id, "name": name, "status": "ACTIVE"})
		}
		data(w, map[string]any{"serviceAccounts": out})

	// ---- object storage
	case has("createBucket"):
		name := str(v, "name")
		if s.Buckets[name] {
			gqlError(w, "ALREADY_EXISTS", "CreateBucket: already exists")
			return
		}
		s.Buckets[name] = true
		data(w, map[string]any{"createBucket": bucket(name)})
	case has("deleteBucket"):
		delete(s.Buckets, str(v, "name"))
		data(w, map[string]any{"deleteBucket": true})
	case has("buckets"):
		out := []map[string]any{}
		for name := range s.Buckets {
			out = append(out, bucket(name))
		}
		data(w, map[string]any{"buckets": out})
	case has("createObjectStorageKey"):
		name := str(v, "name")
		s.BucketKeys[name] = "AKIAMOCK" + strings.ToUpper(name)
		data(w, map[string]any{"createObjectStorageKey": map[string]any{
			"name": name, "accessKeyId": s.BucketKeys[name], "secretAccessKey": "mock-secret-" + name,
		}})
	case has("deleteObjectStorageKey"):
		delete(s.BucketKeys, str(v, "name"))
		data(w, map[string]any{"deleteObjectStorageKey": true})
	case has("objectStorageKeys"):
		out := []map[string]any{}
		for name, id := range s.BucketKeys {
			out = append(out, map[string]any{"name": name, "accessKeyId": id})
		}
		data(w, map[string]any{"objectStorageKeys": out})

	// ---- quota, cost
	case has("quota"):
		data(w, map[string]any{"quota": []map[string]any{
			{"resource": "vcpu", "used": 4, "limit": 16}, {"resource": "ramGb", "used": 8, "limit": 64},
			{"resource": "diskGb", "used": 100, "limit": 1000}, {"resource": "vms", "used": 1, "limit": 10},
			{"resource": "ksvcs", "used": 2, "limit": 20}, {"resource": "pgClusters", "used": 0, "limit": 2},
		}})
	case has("costEstimate"):
		data(w, map[string]any{"costEstimate": map[string]any{"currency": "EUR", "hourlyTotal": 0.0154, "monthlyTotal": 11.242}})
	default:
		gqlError(w, "GRAPHQL_VALIDATION_FAILED", "mock: unsupported operation: "+req.Query)
	}
}

func bucket(name string) map[string]any {
	return map[string]any{"name": name, "bucket": "tmock0001-" + name, "endpoint": "https://s3.example.test", "region": "bg-central-1"}
}

func registry(name string) map[string]any {
	return map[string]any{"name": name, "domain": name + ".reg.example.test", "status": "READY"}
}

func app(name, tenant string, input map[string]any) map[string]any {
	image := ""
	if t, ok := input["template"].(map[string]any); ok {
		if sp, ok := t["spec"].(map[string]any); ok {
			if cs, ok := sp["containers"].([]any); ok && len(cs) > 0 {
				image, _ = cs[0].(map[string]any)["image"].(string)
			}
		}
	}
	return map[string]any{
		"name": name, "namespace": tenant,
		"status":   map[string]any{"url": "https://" + name + "." + tenant + ".example.test", "latestReadyRevisionName": name + "-00001"},
		"template": map[string]any{"spec": map[string]any{"containers": []map[string]any{{"image": image}}}},
	}
}

func pg(name, tenant string, input map[string]any) map[string]any {
	spec, _ := input["spec"].(map[string]any)
	storage, _ := spec["storage"].(map[string]any)
	return map[string]any{
		"name": name, "namespace": tenant,
		"spec":   map[string]any{"instances": spec["instances"], "storage": map[string]any{"size": storage["size"]}},
		"status": map[string]any{"phase": "Cluster in healthy state", "url": nil},
	}
}

func vmOut(id int64, vm map[string]any) map[string]any {
	mem := ""
	if m, ok := vm["memory"].(float64); ok {
		mem = strconv.FormatInt(int64(m), 10)
	}
	return map[string]any{
		"vmid": id, "name": vm["name"], "status": vm["status"], "node": "pve1", "cpus": vm["cores"],
		"config": map[string]any{"cores": vm["cores"], "memory": mem},
	}
}

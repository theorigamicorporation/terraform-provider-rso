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
	"slices"
	"strconv"
	"strings"
	"sync"
)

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
	// DNSRecords maps id to the record; Middlewares and Volumes hold the
	// create input, by name.
	DNSRecords  map[string]map[string]any
	Middlewares map[string]map[string]any
	Volumes     map[string]map[string]any
	nextRecord  int
	// Requests records operation names for assertions.
	Requests []string
	// requestTenants is the tenant each of Requests was asked for.
	requestTenants []string
	messaging
	naming
	tenants
	ai
	instanceExtras
	kubernetes
	workloads
	settings
}

func newServer() *Server {
	s := &Server{
		Registries: map[string]bool{}, Apps: map[string]map[string]any{}, Postgres: map[string]map[string]any{},
		VMs: map[int64]map[string]any{}, Accounts: map[string]string{}, Buckets: map[string]bool{}, BucketKeys: map[string]string{}, Tasks: map[string]int64{}, nextVMID: 1000,
		ExternalServices: map[string]map[string]any{}, IngressRoutes: map[string]map[string]any{},
		Secrets: map[string][]string{},
		SSHKeys: map[string]map[string]any{}, Databases: map[string]map[string]any{},
		DNSRecords: map[string]map[string]any{}, Middlewares: map[string]map[string]any{}, Volumes: map[string]map[string]any{},
	}
	s.messaging = newMessaging()
	s.naming = newNaming()
	s.tenants = newTenants()
	s.ai = newAI()
	s.instanceExtras = newInstanceExtras()
	s.kubernetes = newKubernetes()
	s.workloads = newWorkloads()
	s.settings = newSettings()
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

// apiErrorMessage is the message the platform sends with every refused call.
const apiErrorMessage = "API Error occured" //nolint:misspell // the platform's own spelling

// number reads a JSON number as an id; anything else is id 0, which no object has.
func number(v any) int64 {
	f, _ := v.(float64)
	return int64(f)
}

func gqlError(w http.ResponseWriter, code, msg string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"errors": []map[string]any{{"message": msg, "extensions": map[string]any{"code": code}}}, "data": nil,
	})
}

// passingConflict refuses with a conflict that ends by itself: the same
// request can be sent again.
func passingConflict(w http.ResponseWriter, msg string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"errors": []map[string]any{{"message": msg, "extensions": map[string]any{"code": "CONFLICT", "retryable": true}}}, "data": nil,
	})
}

// fieldError answers the way the platform refuses an input: a general
// message, and the reason with the field it is about.
func fieldError(w http.ResponseWriter, field, msg string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"errors": []map[string]any{{"message": apiErrorMessage, "extensions": map[string]any{
			"code": "VALIDATION_ERROR", "fields": []map[string]any{{"field": field, "code": "INVALID", "message": msg, "details": map[string]any{}}},
		}}}, "data": nil,
	})
}

func data(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": v}) }

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == tokenPath {
		s.issueToken(w, r)
		return
	}
	token, tenant := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), r.Header.Get("X-Tenant")
	if token == "" {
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
			s.requestTenants = append(s.requestTenants, tenant)
			return true
		}
		return false
	}

	// Organisations are made and asked about without a tenant.
	if s.handleTenants(w, has, v, input, token, tenant) {
		return
	}
	if tenant == "" {
		gqlError(w, "AUTHENTICATION_ERROR", apiErrorMessage)
		return
	}
	// A token acts in the organisations that existed when it was issued.
	if _, made := s.Organisations[tenant]; made && !s.selectable(token, tenant) {
		gqlError(w, "AUTHENTICATION_ERROR", apiErrorMessage)
		return
	}

	if has("regionClusterId") {
		data(w, map[string]any{"regionClusterId": "cluster-1"})
		return
	}
	if s.handleMessaging(w, has, v, input) {
		return
	}
	if s.handleNaming(w, has, v, input, tenant) {
		return
	}
	if s.handleAI(w, has, v, input) || s.handleDisks(w, has, input) || s.handleFirewall(w, has, v, input) ||
		s.handleBackupsAndAlerts(w, has, v, input) || s.handleKubernetes(w, has, v, input) ||
		s.handleWorkers(w, has, v, input) || s.handleCaches(w, has, v, input, tenant) ||
		s.handleBucketSettings(w, has, v) || s.handleBucketAccess(w, has, v) || s.handlePoolers(w, has, v, input, tenant) ||
		s.handleAlertChannels(w, has, v, input) || s.handleMarketplace(w, has, v, input) {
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
	case has("createApp"), has("updateApp"):
		name := str(input, "name")
		key := "createApp"
		if strings.Contains(req.Query, "updateApp") {
			key = "updateApp"
			keepUnsaid(s.Apps[name], input)
		}
		s.Apps[name] = input
		data(w, map[string]any{key: app(name, tenant, input)})
	case has("deleteApp"):
		delete(s.Apps, str(v, "name"))
		data(w, map[string]any{"deleteApp": true})
	case has("app"):
		if in, ok := s.Apps[str(v, "name")]; ok {
			data(w, map[string]any{"app": app(str(v, "name"), tenant, in)})
		} else {
			gqlError(w, "NOT_FOUND", "App not found")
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
		data(w, map[string]any{"createIngressRoute": input})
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
		db, ok := s.Databases[str(v, "name")]
		if !ok || str(db, "clusterName") != str(v, "cluster") {
			gqlError(w, "NOT_FOUND", "Database not found")
			return
		}
		delete(s.Databases, str(v, "name"))
		data(w, map[string]any{"deletePostgresDatabase": true})
	case has("postgresDatabasesByCluster"):
		items := []map[string]any{}
		for _, db := range s.Databases {
			if str(db, "clusterName") == str(v, "cluster") {
				items = append(items, db)
			}
		}
		data(w, map[string]any{"postgresDatabasesByCluster": map[string]any{"items": items}})

	// ---- postgres
	case has("createPostgresCluster"), has("updatePostgresCluster"):
		name := str(input, "name")
		if before, ok := s.Postgres[name]; ok {
			spec, _ := input["spec"].(map[string]any)
			if asked, running := spec["majorVersion"], postgresMajor(before); asked != nil && asked != running {
				fieldError(w, "spec.majorVersion", "The major version of a cluster cannot be changed")
				return
			}
			spec["majorVersion"] = postgresMajor(before)
		}
		s.Postgres[name] = input
		key := "createPostgresCluster"
		if strings.Contains(req.Query, "updatePostgresCluster") {
			key = "updatePostgresCluster"
		}
		data(w, map[string]any{key: pg(name, tenant, input)})
	case has("deletePostgresCluster"):
		delete(s.Postgres, str(v, "name"))
		delete(s.Poolers, str(v, "name")+"/RW")
		delete(s.Poolers, str(v, "name")+"/RO")
		data(w, map[string]any{"deletePostgresCluster": true})
	case has("postgresClusterByCluster"):
		if in, ok := s.Postgres[str(v, "name")]; ok {
			data(w, map[string]any{"postgresClusterByCluster": pg(str(v, "name"), tenant, in)})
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
	case has("createInstance"):
		if cpus, _ := input["cpus"].(float64); cpus > 64 {
			gqlError(w, "QUOTA_EXCEEDED", "Quota exceeded for vcpu: using 0, requested 128 more, limit 16")
			return
		}
		if (input["templateVmId"] == nil) == (input["imageVmid"] == nil) {
			gqlError(w, "VALIDATION_ERROR", "Give a template or an image")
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
		if s.LoseInstances {
			data(w, map[string]any{"createInstance": "task-lost"})
			return
		}
		s.VMs[id] = map[string]any{"name": input["name"], "cores": input["cpus"], "memory": input["memory"], "status": "running", "sshKeyIds": ids, "image": input["imageVmid"]}
		task := fmt.Sprintf("task-%d", id)
		s.Tasks[task] = id
		data(w, map[string]any{"createInstance": task})
	case has("taskProgress"):
		id := s.Tasks[str(v, "id")]
		if s.ForgetTasks {
			data(w, map[string]any{"taskProgress": nil})
			return
		}
		data(w, map[string]any{"taskProgress": map[string]any{
			"taskId": str(v, "id"), "status": "COMPLETED", "progress": 100,
			"result": fmt.Sprintf(`{"vmid":%d}`, id),
		}})
	case has("resizeInstance"):
		id := number(input["vmid"])
		if vm, ok := s.VMs[id]; ok {
			vm["cores"], vm["memory"] = input["cpus"], input["memory"]
		}
		data(w, map[string]any{"resizeInstance": true})
	case has("stopInstance"):
		if vm, ok := s.VMs[number(v["id"])]; ok {
			vm["status"] = "stopped"
		}
		data(w, map[string]any{"stopInstance": true})
	case has("deleteInstance"):
		delete(s.VMs, number(v["id"]))
		data(w, map[string]any{"deleteInstance": true})
	case has("instanceTemplates"):
		data(w, map[string]any{"instanceTemplates": map[string]any{"items": []map[string]any{
			{"id": "ubuntu-26.04", "name": "ubuntu-26.04", "description": "Ubuntu 26.04"},
		}}})
	case has("instances"):
		items := []map[string]any{}
		for id, vm := range s.VMs {
			items = append(items, vmOut(id, vm))
		}
		data(w, map[string]any{"instances": map[string]any{"items": items}})
	case has("instance"):
		id, _ := strconv.ParseInt(str(v, "id"), 10, 64)
		if vm, ok := s.VMs[id]; ok {
			data(w, map[string]any{"instance": vmOut(id, vm)})
		} else {
			gqlError(w, "NOT_FOUND", "Instance not found")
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
		s.BucketSettings[name] = newBucketSettings(name, v["lock"])
		data(w, map[string]any{"createBucket": bucket(name)})
	case has("deleteBucket"):
		delete(s.Buckets, str(v, "name"))
		s.forgetBucket(str(v, "name"))
		data(w, map[string]any{"deleteBucket": true})
	case has("buckets"):
		out := []map[string]any{}
		for name := range s.Buckets {
			out = append(out, bucket(name))
		}
		data(w, map[string]any{"buckets": out})
	case has("createObjectStorageKey"):
		name := str(v, "name")
		grants, limited, ok := s.grants(w, v)
		if !ok {
			return
		}
		if limited {
			s.KeyScopes[name] = grants
		}
		s.BucketKeys[name] = "AKIAMOCK" + strings.ToUpper(name)
		data(w, map[string]any{"createObjectStorageKey": map[string]any{
			"name": name, "accessKeyId": s.BucketKeys[name], "secretAccessKey": "mock-secret-" + name, "scope": s.KeyScopes[name],
		}})
	case has("deleteObjectStorageKey"):
		delete(s.BucketKeys, str(v, "name"))
		delete(s.KeyScopes, str(v, "name"))
		data(w, map[string]any{"deleteObjectStorageKey": true})
	case has("objectStorageKeys"):
		out := []map[string]any{}
		for name, id := range s.BucketKeys {
			out = append(out, map[string]any{"name": name, "accessKeyId": id, "scope": s.KeyScopes[name]})
		}
		data(w, map[string]any{"objectStorageKeys": out})

	// ---- DNS
	case has("dnsAvailable"):
		data(w, map[string]any{"dnsAvailable": true})
	case has("dnsZones"):
		zones := []map[string]any{offeredZone()}
		for _, name := range sortedKeys(s.Zones) {
			zones = append(zones, s.Zones[name])
		}
		data(w, map[string]any{"dnsZones": zones})
	case has("createDnsRecord"):
		zone, name := str(input, "zone"), strings.ToLower(str(input, "name"))
		own, owned := s.Zones[zone]
		if zone != fakeZone && !owned {
			gqlError(w, "NOT_FOUND", "Zone not found")
			return
		}
		if owned && own["status"] == "LOST" {
			gqlError(w, "CONFLICT", "The zone is no longer delegated to the platform")
			return
		}
		// A zone of the tenant's own is all its: the zone itself, wildcards,
		// names with an underscore and MX records. An offered zone is shared.
		if !under(name, zone) || (!owned && (name == zone || strings.ContainsAny(name, "*_") || slices.Contains([]any{"MX", "SRV", "CAA"}, input["type"]))) {
			gqlError(w, "BAD_USER_INPUT", "The name must be inside the zone")
			return
		}
		// A time to live is for a zone of the tenant's own, 60 to 86400 seconds.
		if ttl, set := input["ttl"].(float64); set {
			if !owned {
				fieldError(w, "ttl", "The time to live can only be set in a zone of your own")
				return
			}
			if ttl != float64(int(ttl)) || ttl < 60 || ttl > 86400 {
				fieldError(w, "ttl", "The time to live is a whole number of seconds from 60 to 86400")
				return
			}
		}
		for _, rec := range s.DNSRecords {
			if rec["name"] == name && rec["type"] == input["type"] {
				gqlError(w, "CONFLICT", "The name is taken")
				return
			}
		}
		s.nextRecord++
		id := fmt.Sprintf("00000000-0000-4000-9000-%012d", s.nextRecord)
		s.DNSRecords[id] = map[string]any{
			"id": id, "zone": zone, "name": name, "type": input["type"], "content": input["content"], "ttl": input["ttl"],
			"createdAt": "2026-01-01T00:00:00Z", "createdBy": "test", "updatedAt": "2026-01-01T00:00:00Z",
		}
		data(w, map[string]any{"createDnsRecord": s.DNSRecords[id]})
	case has("updateDnsRecord"):
		rec, ok := s.DNSRecords[str(v, "id")]
		if !ok {
			gqlError(w, "NOT_FOUND", "Record not found")
			return
		}
		rec["content"] = input["content"]
		data(w, map[string]any{"updateDnsRecord": rec})
	case has("deleteDnsRecord"):
		if _, ok := s.DNSRecords[str(v, "id")]; !ok {
			gqlError(w, "NOT_FOUND", "Record not found")
			return
		}
		delete(s.DNSRecords, str(v, "id"))
		data(w, map[string]any{"deleteDnsRecord": true})
	case has("dnsRecords"):
		items := []map[string]any{}
		for _, rec := range s.DNSRecords {
			if zone := str(v, "zone"); zone == "" || rec["zone"] == zone {
				items = append(items, rec)
			}
		}
		data(w, map[string]any{"dnsRecords": items})
	case has("dnsRecord"):
		if rec, ok := s.DNSRecords[str(v, "id")]; ok {
			data(w, map[string]any{"dnsRecord": rec})
		} else {
			gqlError(w, "NOT_FOUND", "Record not found")
		}

	// ---- middlewares (the password of basicAuth is never returned)
	case has("createMiddleware"):
		name := str(input, "name")
		if _, ok := s.Middlewares[name]; ok {
			gqlError(w, "409", apiErrorMessage)
			return
		}
		stored := map[string]any{}
		for k, val := range input {
			if k != "basicAuth" {
				stored[k] = val
			}
		}
		s.Middlewares[name] = stored
		data(w, map[string]any{"createMiddleware": stored})
	case has("deleteMiddleware"):
		delete(s.Middlewares, str(v, "id"))
		data(w, map[string]any{"deleteMiddleware": true})
	case has("middleware"):
		if in, ok := s.Middlewares[str(v, "id")]; ok {
			data(w, map[string]any{"middleware": in})
		} else {
			gqlError(w, "404", apiErrorMessage)
		}

	// ---- volumes
	case has("createVolume"):
		name := str(input, "name")
		if _, ok := s.Volumes[name]; ok {
			gqlError(w, "CONFLICT", "The volume exists")
			return
		}
		s.Volumes[name] = map[string]any{"id": name, "name": name, "sizeGb": input["sizeGb"], "status": "Bound", "usedBy": []string{}, "deletable": true}
		data(w, map[string]any{"createVolume": s.Volumes[name]})
	case has("deleteVolume"):
		delete(s.Volumes, str(v, "name"))
		data(w, map[string]any{"deleteVolume": true})
	case has("volumes"):
		items := s.diskItems()
		for _, volume := range s.Volumes {
			items = append(items, volume)
		}
		data(w, map[string]any{"volumes": map[string]any{"items": items}})

	// ---- quota, cost
	case has("quota"):
		data(w, map[string]any{"quota": []map[string]any{
			{"name": "vcpu", "used": 4, "limit": 16, "defaultLimit": 16, "automaticUpTo": 32}, {"name": "ramGb", "used": 8, "limit": 64, "defaultLimit": 64, "automaticUpTo": 128},
			{"name": "diskGb", "used": 100, "limit": 1000, "defaultLimit": 1000, "automaticUpTo": 2000}, {"name": "vms", "used": 1, "limit": 10, "defaultLimit": 10, "automaticUpTo": nil},
			{"name": "apps", "used": 2, "limit": 20, "defaultLimit": 20, "automaticUpTo": 40}, {"name": "pgClusters", "used": 0, "limit": 2, "defaultLimit": 2, "automaticUpTo": 4},
		}})
	case has("costEstimate"):
		data(w, map[string]any{"costEstimate": map[string]any{"currency": "EUR", "hourlyTotal": 0.0154, "monthlyTotal": 11.242}})
	default:
		gqlError(w, "GRAPHQL_VALIDATION_FAILED", "mock: unsupported operation: "+req.Query)
	}
}

// fakeZone is the one DNS zone the fake API offers.
const fakeZone = "example.com"

func bucket(name string) map[string]any {
	return map[string]any{"name": name, "bucket": "tmock0001-" + name, "endpoint": "https://s3.example.test", "region": "bg-central-1"}
}

func registry(name string) map[string]any {
	return map[string]any{"name": name, "domain": name + ".reg.example.test", "status": "READY"}
}

// AppSpec is what an app runs, as it was sent.
func AppSpec(input map[string]any) map[string]any {
	template, _ := input["template"].(map[string]any)
	spec, _ := template["spec"].(map[string]any)
	return spec
}

// AppContainer is the container of an app as it was sent; empty when there is none.
func AppContainer(input map[string]any) map[string]any {
	if containers, _ := AppSpec(input)["containers"].([]any); len(containers) > 0 {
		container, _ := containers[0].(map[string]any)
		return container
	}
	return map[string]any{}
}

// keepUnsaid does what the gateway does with a list an update does not name:
// the app keeps what it has. An empty list removes it.
func keepUnsaid(before, input map[string]any) {
	if container := AppContainer(input); container["env"] == nil {
		container["env"] = AppContainer(before)["env"]
	}
	container, had := AppContainer(input), AppContainer(before)
	for _, field := range []string{"command", "args", "readinessProbe", "livenessProbe"} {
		if container[field] == nil {
			container[field] = had[field]
		}
		if probe, ok := container[field].(map[string]any); ok && probe["type"] == "NONE" {
			container[field] = nil
		}
	}
	if input["visibility"] == nil {
		input["visibility"] = before["visibility"]
	}
	if spec := AppSpec(input); spec != nil && spec["imagePullSecrets"] == nil {
		spec["imagePullSecrets"] = AppSpec(before)["imagePullSecrets"]
	}
}

func app(name, tenant string, input map[string]any) map[string]any {
	container := AppContainer(input)
	status := map[string]any{"url": "https://" + name + "." + tenant + ".example.test", "internalUrl": nil, "latestReadyRevisionName": name + "-00001"}
	if input["visibility"] == "PRIVATE" {
		status["url"], status["internalUrl"] = "", "http://"+name+"."+tenant+".svc.cluster.local"
	}
	return map[string]any{
		"name": name, "namespace": tenant, "status": status, "visibility": orElse(input, "visibility", "PUBLIC"),
		"template": map[string]any{"spec": map[string]any{"containers": []map[string]any{{
			"image": strOf(container, "image"), "env": container["env"], "command": container["command"], "args": container["args"],
			"readinessProbe": container["readinessProbe"], "livenessProbe": container["livenessProbe"],
		}}}},
	}
}

func pg(name, tenant string, input map[string]any) map[string]any {
	spec, _ := input["spec"].(map[string]any)
	storage, _ := spec["storage"].(map[string]any)
	var replicas any
	if instances, _ := spec["instances"].(float64); instances > 1 {
		replicas = name + "-ro." + tenant + ".svc.cluster.local"
	}
	major := postgresMajor(input)
	return map[string]any{
		"name": name, "namespace": tenant,
		"spec":      map[string]any{"instances": spec["instances"], "storage": map[string]any{"size": storage["size"]}, "majorVersion": major},
		"status":    map[string]any{"phase": "Cluster in healthy state", "url": nil, "version": fmt.Sprintf("%v.1", major)},
		"endpoints": map[string]any{"host": name + "-rw." + tenant + ".svc.cluster.local", "readOnlyHost": replicas, "port": 5432},
	}
}

func vmOut(id int64, vm map[string]any) map[string]any {
	mem := ""
	if m, ok := vm["memory"].(float64); ok {
		mem = strconv.FormatInt(int64(m), 10)
	}
	return map[string]any{
		"vmid": id, "name": vm["name"], "status": vm["status"], "cpus": vm["cores"],
		"config": map[string]any{"cores": vm["cores"], "memory": mem},
	}
}

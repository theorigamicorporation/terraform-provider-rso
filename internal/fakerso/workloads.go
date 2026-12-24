// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso

import (
	"net/http"
	"regexp"
	"slices"
)

// workloads holds the always-on workers and the caches.
type workloads struct {
	// Workers and Caches hold what the platform reports, by name.
	Workers map[string]map[string]any
	Caches  map[string]map[string]any
	// OwnPullSecrets are pull secrets the platform keeps itself: it takes
	// them out of a definition that names them.
	OwnPullSecrets map[string]bool
	// WorkloadsOff answers like a platform that has both switched off.
	WorkloadsOff bool
	// CacheStatus is what a cache is after it started; READY when empty.
	CacheStatus string
	// CacheLeftovers is how many creates are refused after a cache was
	// deleted, because what belonged to it is still being removed.
	CacheLeftovers int
	leftovers      int
	// starting is how many more looks a cache takes to start or to go.
	starting map[string]int
}

func newWorkloads() workloads {
	return workloads{Workers: map[string]map[string]any{}, Caches: map[string]map[string]any{}, OwnPullSecrets: map[string]bool{}, starting: map[string]int{}}
}

// cacheBusy is how many times a changing cache is read before it is done.
const cacheBusy = 2

var (
	workloadName   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}[a-z0-9]$`)
	cacheVersions  = map[int64]string{9: "9.1.5", 8: "8.1.13"}
	cacheSizes     = []int64{128, 256, 512, 1024, 2048, 4096, 8192}
	cacheMostDisk  = int64(100)
	notYet         = " are not available on this platform yet"
	cacheEvictions = []string{"ALLKEYS_LRU", "ALLKEYS_LFU", "ALLKEYS_RANDOM", "VOLATILE_LRU", "VOLATILE_LFU", "VOLATILE_RANDOM", "VOLATILE_TTL", "NOEVICTION"}
)

func cacheLeastDisk(memory int64) int64 { return (memory*3*1024*1024 + 999_999_999) / 1_000_000_000 }

func cacheUsable(memory int64, persistent bool) int64 {
	if persistent {
		return memory * 30 / 100
	}
	return memory * 45 / 100
}

func cacheVCPU(memory int64) float64 {
	switch {
	case memory < 1024:
		return 0.25
	case memory < 4096:
		return 0.5
	}
	return 1
}

// orElse is a value of an input, or the platform's default.
func orElse(input map[string]any, key string, standard any) any {
	if v, ok := input[key]; ok && v != nil {
		return v
	}
	return standard
}

// worker is the definition an input makes, with nothing kept of an earlier
// one.
func (s *Server) worker(input map[string]any) map[string]any {
	env := []any{}
	given, _ := input["env"].([]any)
	for _, entry := range given {
		e, _ := entry.(map[string]any)
		variable := map[string]any{"name": e["name"], "value": nil, "secretName": orNil(e, "secretName"), "secretKey": orNil(e, "secretKey")}
		if variable["secretName"] == nil {
			variable["value"] = orElse(e, "value", "")
		}
		env = append(env, variable)
	}
	pull := []any{}
	names, _ := input["imagePullSecrets"].([]any)
	for _, name := range names {
		if text, _ := name.(string); !s.OwnPullSecrets[text] {
			pull = append(pull, name)
		}
	}
	var check any
	if c, ok := input["healthCheck"].(map[string]any); ok {
		check = map[string]any{"command": c["command"], "intervalSeconds": orElse(c, "intervalSeconds", 30.0), "timeoutSeconds": orElse(c, "timeoutSeconds", 5.0),
			"failureThreshold": orElse(c, "failureThreshold", 3.0), "startDelaySeconds": orElse(c, "startDelaySeconds", 10.0)}
	}
	paused, status := orElse(input, "paused", false), "RUNNING"
	if paused == true {
		status = "PAUSED"
	}
	return map[string]any{
		"name": input["name"], "image": input["image"], "command": orElse(input, "command", []any{}), "args": orElse(input, "args", []any{}),
		"env": env, "imagePullSecrets": pull, "cpu": input["cpu"], "memoryMb": input["memoryMb"], "replicas": orElse(input, "replicas", 1.0),
		"healthCheck": check, "paused": paused, "status": status, "problems": []any{}, "readyReplicas": 1, "restarts": 0, "deleting": false,
		"createdAt": "2026-01-01T00:00:00Z", "restartedAt": nil,
	}
}

// handleWorkers answers the operations on workers.
func (s *Server) handleWorkers(w http.ResponseWriter, has func(string) bool, v, input map[string]any) bool {
	switch {
	case has("workerOptions"):
		data(w, map[string]any{"workerOptions": map[string]any{"available": !s.WorkloadsOff, "minCpu": 0.1, "maxCpu": 4, "minMemoryMb": 64, "maxMemoryMb": 8192, "maxReplicas": 10}})
		return true
	case has("createWorker"), has("updateWorker"), has("setWorkerPaused"), has("deleteWorker"), has("worker"):
	default:
		return false
	}
	op, name := s.Requests[len(s.Requests)-1], strOf(v, "name")+strOf(input, "name")
	if s.WorkloadsOff {
		gqlError(w, "NOT_CONFIGURED", "Workers"+notYet)
		return true
	}
	held := s.Workers[name]
	switch {
	case op != "createWorker" && held == nil:
		gqlError(w, "NOT_FOUND", `Worker "`+name+`" not found`)
	case op == "createWorker" && held != nil:
		gqlError(w, "CONFLICT", `A worker named "`+name+`" already exists`)
	case op == "createWorker" && !workloadName.MatchString(name):
		fieldError(w, "name", "Lowercase letters, digits and hyphens only")
	case op == "deleteWorker":
		delete(s.Workers, name)
		data(w, map[string]any{op: true})
	default:
		switch op {
		case "createWorker":
			s.Workers[name] = s.worker(input)
		case "updateWorker":
			next := s.worker(input)
			if input["paused"] == nil {
				next["paused"], next["status"] = held["paused"], held["status"]
			}
			s.Workers[name] = next
		case "setWorkerPaused":
			held["paused"], held["status"] = v["paused"], "RUNNING"
			if v["paused"] == true {
				held["status"] = "PAUSED"
			}
		}
		data(w, map[string]any{op: s.Workers[name]})
	}
	return true
}

// lookCache moves a busy cache on. It reports false for one that is gone.
func (s *Server) lookCache(name string) bool {
	cache := s.Caches[name]
	if s.starting[name] > 0 {
		s.starting[name]--
		return true
	}
	if cache["status"] == "DELETING" {
		delete(s.Caches, name)
		delete(s.Secrets, name+"-valkey")
		s.leftovers = s.CacheLeftovers
		return false
	}
	cache["status"], cache["statusMessage"] = "READY", "The cache is ready"
	if s.CacheStatus != "" {
		cache["status"], cache["statusMessage"] = s.CacheStatus, "No machine of the region has room for the cache now"
	}
	return true
}

// size gives a cache its memory and what comes with it, and restarts it.
func (s *Server) size(cache map[string]any, memory int64) {
	persistent, _ := cache["persistent"].(bool)
	cache["memoryMb"], cache["usableMemoryMb"], cache["vcpu"] = memory, cacheUsable(memory, persistent), cacheVCPU(memory)
	cache["status"], cache["statusMessage"] = "STARTING", "The cache is starting"
	name, _ := cache["name"].(string)
	s.starting[name] = cacheBusy
}

func (s *Server) createCache(w http.ResponseWriter, name, tenant string, input map[string]any) {
	memory, persistent := number(input["memoryMb"]), input["persistent"] == true
	major := number(orElse(input, "majorVersion", 9.0))
	disk, least := number(input["diskGb"]), cacheLeastDisk(memory)
	switch {
	case s.leftovers > 0:
		s.leftovers--
		passingConflict(w, `An earlier cache named "`+name+`" is still being removed; try again in a minute, or choose another name`)
		return
	case s.Caches[name] != nil:
		gqlError(w, "CONFLICT", `A cache named "`+name+`" already exists`)
		return
	case s.Secrets[name+"-valkey"] != nil:
		gqlError(w, "CONFLICT", `The organisation already has a secret or a service named "`+name+`-valkey"; choose another name for the cache`)
		return
	case !workloadName.MatchString(name):
		fieldError(w, "name", "Lowercase letters, digits and hyphens only")
		return
	case cacheVersions[major] == "":
		fieldError(w, "majorVersion", "That version is not offered")
		return
	case !slices.Contains(cacheSizes, memory):
		fieldError(w, "memoryMb", "Choose one of these memory sizes")
		return
	case input["diskGb"] != nil && (!persistent || disk < least || disk > cacheMostDisk):
		fieldError(w, "diskGb", "The disk does not fit")
		return
	}
	cache := map[string]any{
		"name": name, "majorVersion": major, "version": cacheVersions[major], "evictionPolicy": orElse(input, "evictionPolicy", "ALLKEYS_LRU"),
		"persistent": persistent, "diskGb": nil, "host": name + "-valkey." + tenant + ".svc.cluster.local", "port": 6379, "username": "default",
		"secretName": name + "-valkey", "urlKey": "url", "passwordKey": "password", "createdAt": "2026-01-01T00:00:00Z",
	}
	if persistent {
		cache["diskGb"] = max(disk, least)
	}
	s.size(cache, memory)
	s.Caches[name], s.Secrets[name+"-valkey"] = cache, []string{"host", "port", "username", "password", "url"}
	data(w, map[string]any{"createCache": cache})
}

// handleCaches answers the operations on caches.
func (s *Server) handleCaches(w http.ResponseWriter, has func(string) bool, v, input map[string]any, tenant string) bool {
	switch {
	case has("cacheOptions"):
		sizes, versions := []map[string]any{}, []map[string]any{}
		for _, m := range cacheSizes {
			if s.WorkloadsOff {
				break
			}
			sizes = append(sizes, map[string]any{"memoryMb": m, "vcpu": cacheVCPU(m), "usableMemoryMb": cacheUsable(m, false),
				"usableMemoryMbPersistent": cacheUsable(m, true), "minDiskGb": cacheLeastDisk(m)})
		}
		if !s.WorkloadsOff {
			versions = append(versions, map[string]any{"majorVersion": 9, "version": "9.1.5", "isDefault": true}, map[string]any{"majorVersion": 8, "version": "8.1.13", "isDefault": false})
		}
		data(w, map[string]any{"cacheOptions": map[string]any{"available": !s.WorkloadsOff, "sizes": sizes, "evictionPolicies": cacheEvictions,
			"versions":              versions,
			"defaultEvictionPolicy": "ALLKEYS_LRU", "maxDiskGb": cacheMostDisk}})
		return true
	case has("createCache"), has("updateCache"), has("deleteCache"), has("cache"):
	default:
		return false
	}
	op, name := s.Requests[len(s.Requests)-1], strOf(v, "name")+strOf(input, "name")
	if s.WorkloadsOff {
		gqlError(w, "NOT_CONFIGURED", "Caches"+notYet)
		return true
	}
	if op == "createCache" {
		s.createCache(w, name, tenant, input)
		return true
	}
	held := s.Caches[name]
	if held == nil || (op == "cache" && !s.lookCache(name)) {
		gqlError(w, "NOT_FOUND", `Cache "`+name+`" not found`)
		return true
	}
	switch op {
	case "deleteCache":
		held["status"], held["statusMessage"] = "DELETING", "The cache is being deleted"
		s.starting[name] = cacheBusy
		data(w, map[string]any{op: true})
		return true
	case "updateCache":
		now, _ := held["memoryMb"].(int64)
		memory := now
		if input["memoryMb"] != nil {
			memory = number(input["memoryMb"])
		}
		disk, _ := held["diskGb"].(int64)
		if held["persistent"] == true && (memory < now || disk < cacheLeastDisk(memory)) {
			fieldError(w, "memoryMb", "A cache with persistence cannot have this much memory")
			return true
		}
		held["evictionPolicy"] = orElse(input, "evictionPolicy", held["evictionPolicy"])
		s.size(held, memory)
	}
	data(w, map[string]any{op: held})
	return true
}

// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// ai holds the inference API keys. The models are fixed: one the platform
// provides and one the tenant added.
type ai struct {
	// AIKeys maps id to the key; a revoked key is dropped, as the platform
	// no longer lists it.
	AIKeys    map[string]map[string]any
	nextAIKey int
	// AIModelLimits maps a model with its tag to its tokens a month.
	AIModelLimits map[string]any
}

func newAI() ai { return ai{AIKeys: map[string]map[string]any{}, AIModelLimits: map[string]any{}} }

var (
	aiKeyName  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	aiKeyModel = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*(:[a-zA-Z0-9._-]+)?$`)
)

// aiModels is what the fake API can run inference on.
var aiModels = []map[string]any{
	{
		"name": "example-large", "size": 0, "status": "READY", "loaded": true, "managed": true,
		"description": "A large general model, provided by the platform", "modifiedAt": nil, "details": nil,
		"capabilities": []string{"completion", "tools"},
	},
	{
		"name": "qwen3:8b", "size": 5225388164, "status": "READY", "loaded": false, "managed": false,
		"description": nil, "modifiedAt": "2026-01-01T00:00:00.000Z",
		"details":      map[string]any{"family": "qwen3", "parameterSize": "8.2B", "quantizationLevel": "Q4_K_M", "format": "gguf"},
		"capabilities": []string{"completion"},
	},
}

// RevokeAIAPIKey revokes a key behind the provider's back, as someone does
// in the console. It reports whether the key existed.
func (s *Server) RevokeAIAPIKey(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.AIKeys[id]
	delete(s.AIKeys, id)
	return ok
}

// AIAPIKeyNames returns the names of the keys that are not revoked, sorted.
func (s *Server) AIAPIKeyNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := map[string]bool{}
	for _, key := range s.AIKeys {
		names[strOf(key, "name")] = true
	}
	return sortedKeys(names)
}

// duplicateError answers the way the platform refuses a name that is taken.
func duplicateError(w http.ResponseWriter, field, msg string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"errors": []map[string]any{{"message": apiErrorMessage, "extensions": map[string]any{
			"code": "VALIDATION_ERROR", "fields": []map[string]any{{"field": field, "code": "DUPLICATE_ENTRY", "message": msg, "details": map[string]any{}}},
		}}}, "data": nil,
	})
}

// handleAI answers the operations of this file; false means the request is
// for something else.
func (s *Server) handleAI(w http.ResponseWriter, has func(string) bool, v, input map[string]any) bool {
	switch {
	case has("createAiApiKey"):
		name := strOf(input, "name")
		if !aiKeyName.MatchString(name) {
			fieldError(w, "name", "Lowercase letters, digits and dashes, at most 63 characters")
			return true
		}
		models := []string{}
		listed, _ := input["models"].([]any)
		for _, entry := range listed {
			model, _ := entry.(string)
			model = strings.TrimSpace(model)
			if !aiKeyModel.MatchString(model) || len(model) > 128 || len(listed) > 50 {
				fieldError(w, "models", "Models must be model names like qwen3 or qwen3:8b, at most 50")
				return true
			}
			models = append(models, model)
		}
		var expires any
		if text := strOf(input, "expiresAt"); text != "" {
			at, err := time.Parse(time.RFC3339, text)
			if err != nil || !at.After(time.Now()) {
				fieldError(w, "expiresAt", "The expiry must be in the future")
				return true
			}
			expires = at.UTC().Format("2006-01-02T15:04:05.000Z")
		}
		for _, key := range s.AIKeys {
			if key["name"] == name {
				duplicateError(w, "name", "An API key with this name already exists")
				return true
			}
		}
		s.nextAIKey++
		id := fmt.Sprintf("key%09d", s.nextAIKey)
		s.AIKeys[id] = map[string]any{
			"id": id, "name": name, "preview": "rso_ai_" + id, "models": models, "createdBy": "test",
			"createdAt": "2026-01-01T00:00:00.000Z", "expiresAt": expires, "lastUsedAt": nil,
			"monthlyTokenLimit": input["monthlyTokenLimit"], "tokensThisMonth": 0,
		}
		data(w, map[string]any{"createAiApiKey": map[string]any{"apiKey": s.AIKeys[id], "secret": "rso_ai_" + id + "_secret-of-" + name}})
	case has("setAiApiKeyTokenLimit"):
		key, ok := s.AIKeys[strOf(v, "id")]
		if !ok {
			gqlError(w, "NOT_FOUND", "API key not found")
			return true
		}
		if limit, set := v["limit"].(float64); set && limit < 1 {
			fieldError(w, "monthlyTokenLimit", "A limit is a whole number of at least 1")
			return true
		}
		key["monthlyTokenLimit"] = v["limit"]
		data(w, map[string]any{"setAiApiKeyTokenLimit": key})
	case has("setAiModelTokenLimit"):
		model := strOf(v, "model")
		if !strings.Contains(model, ":") {
			model += ":latest"
		}
		s.AIModelLimits[model] = v["limit"]
		if v["limit"] == nil {
			delete(s.AIModelLimits, model)
		}
		data(w, map[string]any{"setAiModelTokenLimit": s.modelLimits()})
	case has("aiModelTokenLimits"):
		data(w, map[string]any{"aiModelTokenLimits": s.modelLimits()})
	case has("revokeAiApiKey"):
		id := strOf(v, "id")
		if _, ok := s.AIKeys[id]; !ok {
			gqlError(w, "NOT_FOUND", "API key not found")
			return true
		}
		delete(s.AIKeys, id)
		data(w, map[string]any{"revokeAiApiKey": true})
	case has("aiApiKeys"):
		keys := []map[string]any{}
		for _, id := range sortedKeys(s.AIKeys) {
			keys = append(keys, s.AIKeys[id])
		}
		data(w, map[string]any{"aiApiKeys": keys})
	case has("aiModels"):
		data(w, map[string]any{"aiModels": map[string]any{"items": aiModels, "total": len(aiModels)}})
	case has("aiModel"):
		for _, model := range aiModels {
			if model["name"] == strOf(v, "name") {
				data(w, map[string]any{"aiModel": model})
				return true
			}
		}
		data(w, map[string]any{"aiModel": nil})
	default:
		return false
	}
	return true
}

func (s *Server) modelLimits() []map[string]any {
	rows := []map[string]any{}
	for _, model := range sortedKeys(s.AIModelLimits) {
		rows = append(rows, map[string]any{"model": model, "limit": s.AIModelLimits[model], "used": 0})
	}
	return rows
}

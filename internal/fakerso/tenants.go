// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"
)

// TenantBlocker is one kind of thing an organisation still holds, which
// stops its deletion.
type TenantBlocker struct {
	Kind string
	// Count is how many there are; nil when they could not be counted.
	Count *int
	Names []string
}

func (b TenantBlocker) message() string {
	what := strings.ToLower(strings.ReplaceAll(b.Kind, "_", " "))
	if b.Count == nil {
		return what + " could not be checked"
	}
	return fmt.Sprintf("%d %s: %s", *b.Count, what, strings.Join(b.Names, ", "))
}

func (b TenantBlocker) json() map[string]any {
	names := b.Names
	if names == nil {
		names = []string{}
	}
	var count any
	if b.Count != nil {
		count = *b.Count
	}
	return map[string]any{"kind": b.Kind, "count": count, "names": names, "message": b.message()}
}

// Organisation is a tenant made through createTenant.
type Organisation struct {
	ID, Name, Region string
	// SetupPolls is how many more times tenantStatus answers SETTING_UP
	// before the organisation is ready.
	SetupPolls int
	// SetupFailure, when not empty, is why the setup failed: the state is
	// FAILED and stays so.
	SetupFailure string
	// Blockers is what the organisation still holds. The fake keeps its
	// objects in one tenant, so a test says what is in the way.
	Blockers []TenantBlocker
	// DeleteFailures is how many more deletions stop half way.
	DeleteFailures int
}

// tenants holds the organisations made through the API and the access tokens
// the token endpoint handed out.
type tenants struct {
	// Organisations maps an organisation's id to it.
	Organisations map[string]*Organisation
	// TenantSetupPolls is how many times a new organisation answers
	// SETTING_UP before READY.
	TenantSetupPolls int
	// TenantSetupFailure makes the setup of new organisations fail with this
	// message.
	TenantSetupFailure string
	// TenantDeletionOff switches deleting organisations off, as it is on a
	// platform that has not enabled it.
	TenantDeletionOff bool
	nextOrganisation  int
	// issued maps an access token of the token endpoint to the organisations
	// that existed when it was issued: the ones it can act in.
	issued    map[string]map[string]bool
	nextToken int
}

func newTenants() tenants {
	return tenants{Organisations: map[string]*Organisation{}, TenantSetupPolls: 1, issued: map[string]map[string]bool{}}
}

// fakeRegions are the regions an organisation can be created in; the first
// is the default.
var fakeRegions = []string{"BG_CENTRAL_1", "EU_WEST_1"}

// TokenURL is the address of the fake sign-in: a service account of any name
// and secret gets an access token there. Unlike a token the fake has not
// issued, such a token can act in the organisations that existed when it was
// issued, as on the platform.
func (s *Server) TokenURL() string { return s.URL + tokenPath }

const tokenPath = "/token"

// issueToken answers a sign-in with a new access token.
func (s *Server) issueToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.PostForm.Get("username") == "" || r.PostForm.Get("password") == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant", "error_description": "a service account name and secret are required"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextToken++
	token := fmt.Sprintf("fake-token-%d", s.nextToken)
	listed := map[string]bool{}
	for id := range s.Organisations {
		listed[id] = true
	}
	s.issued[token] = listed
	s.Requests = append(s.Requests, "token")
	s.requestTenants = append(s.requestTenants, "")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": token, "expires_in": 3600})
}

// selectable reports whether a token can act in an organisation: it was
// issued by the token endpoint after the organisation was created.
func (s *Server) selectable(token, id string) bool { return s.issued[token][id] }

// BlockTenantDeletion says what an organisation still holds; without
// blockers it holds nothing.
func (s *Server) BlockTenantDeletion(id string, blockers ...TenantBlocker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if org, ok := s.Organisations[id]; ok {
		org.Blockers = blockers
	}
}

// FailTenantDeletion makes the next deletions of an organisation stop half
// way, the given number of times.
func (s *Server) FailTenantDeletion(id string, times int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if org, ok := s.Organisations[id]; ok {
		org.DeleteFailures = times
	}
}

// SetTenantDeletionOff switches deleting organisations off or on.
func (s *Server) SetTenantDeletionOff(off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.TenantDeletionOff = off
}

// TenantIDs returns the ids of the organisations that exist, sorted.
func (s *Server) TenantIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sortedKeys(s.Organisations)
}

// RequestsFor returns the operations that were asked for a tenant (the
// X-Tenant header), in order.
func (s *Server) RequestsFor(tenant string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for i, operation := range s.Requests {
		if i < len(s.requestTenants) && s.requestTenants[i] == tenant {
			out = append(out, operation)
		}
	}
	return out
}

func (o *Organisation) status(selectable bool) map[string]any {
	state, message := "READY", any(nil)
	part := map[string]any{"part": "NETWORK", "state": "READY", "detail": nil, "error": nil}
	switch {
	case o.SetupFailure != "":
		state, message = "FAILED", o.SetupFailure
		part["state"], part["error"] = "FAILED", o.SetupFailure
	case o.SetupPolls > 0:
		state, message = "SETTING_UP", "The private network is being made"
		part["state"] = "PENDING"
	}
	return map[string]any{
		"id": o.ID, "name": o.Name, "region": o.Region, "state": state, "ready": state == "READY",
		"message": message, "selectable": selectable, "parts": []map[string]any{part},
	}
}

// handleTenants answers the operations on organisations. They work without a
// tenant in the request, except the deletion, which is asked for the
// organisation itself.
func (s *Server) handleTenants(w http.ResponseWriter, has func(string) bool, v, input map[string]any, token, tenant string) bool {
	switch {
	case has("createTenant"):
		name, region := strOf(input, "name"), strOf(input, "region")
		if n := utf8.RuneCountInString(name); n < 3 || n > 50 {
			fieldError(w, "name", "The name is 3 to 50 characters long")
			return true
		}
		if region == "" {
			region = fakeRegions[0]
		}
		if region != fakeRegions[0] && region != fakeRegions[1] {
			fieldError(w, "region", "Unknown region")
			return true
		}
		s.nextOrganisation++
		id := fmt.Sprintf("00000000-0000-4000-a000-%012d", s.nextOrganisation)
		s.Organisations[id] = &Organisation{ID: id, Name: name, Region: region, SetupPolls: s.TenantSetupPolls, SetupFailure: s.TenantSetupFailure}
		data(w, map[string]any{"createTenant": map[string]any{"id": id, "name": name, "region": region, "myRoles": []string{"ADMIN"}}})
	case has("tenantStatus"):
		org, ok := s.Organisations[strOf(v, "id")]
		if !ok {
			gqlError(w, "NOT_FOUND", "No such organisation")
			return true
		}
		data(w, map[string]any{"tenantStatus": org.status(s.selectable(token, org.ID))})
		if org.SetupPolls > 0 {
			org.SetupPolls--
		}
	case has("tenantDeletionBlockers"):
		org, ok := s.organisationOf(w, token, tenant)
		if !ok {
			return true
		}
		blockers := []map[string]any{}
		for _, blocker := range org.Blockers {
			blockers = append(blockers, blocker.json())
		}
		data(w, map[string]any{"tenantDeletionBlockers": blockers})
	case has("deleteTenant"):
		org, ok := s.organisationOf(w, token, tenant)
		switch {
		case !ok:
		case org.ID != strOf(v, "id"):
			gqlError(w, "AUTHORIZATION_ERROR", "Send the id of the organisation to delete as X-Tenant")
		case s.TenantDeletionOff:
			gqlError(w, "NOT_CONFIGURED", "Deleting an organisation is switched off on this platform")
		case strOf(v, "confirm") != org.Name:
			gqlError(w, "BAD_USER_INPUT", "To delete an organisation, repeat its name in confirm")
		case len(org.Blockers) > 0:
			blockers, messages := []map[string]any{}, []string{}
			for _, blocker := range org.Blockers {
				blockers = append(blockers, blocker.json())
				messages = append(messages, blocker.message())
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errors": []map[string]any{{
					"message": "The organisation cannot be deleted while it still holds resources, or while that cannot be checked: " +
						strings.Join(messages, "; ") + ". Nothing was removed",
					"extensions": map[string]any{"code": "CONFLICT", "blockers": blockers},
				}}, "data": nil,
			})
		case org.DeleteFailures > 0:
			org.DeleteFailures--
			gqlError(w, "TENANT_DELETE_INCOMPLETE", "The deletion stopped at the private network: try again. Nothing is lost by calling the deletion again: it carries on from here")
		default:
			delete(s.Organisations, org.ID)
			data(w, map[string]any{"deleteTenant": true})
		}
	default:
		return false
	}
	return true
}

// organisationOf is the organisation a request is asked for, when its token
// can act there; it answers the request itself otherwise.
func (s *Server) organisationOf(w http.ResponseWriter, token, tenant string) (*Organisation, bool) {
	org, ok := s.Organisations[tenant]
	if !ok || !s.selectable(token, tenant) {
		gqlError(w, "AUTHENTICATION_ERROR", apiErrorMessage)
		return nil, false
	}
	return org, true
}

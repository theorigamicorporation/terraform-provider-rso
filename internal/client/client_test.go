package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDoExchangesServiceAccountAndSendsTenant(t *testing.T) {
	var tokenCalls int
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls++
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("username") != "sa" || r.Form.Get("password") != "secret" {
			t.Errorf("unexpected token form: %v", r.Form)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
	}))
	defer token.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("X-Tenant") != "acme" {
			t.Errorf("unexpected headers: %v", r.Header)
		}
		_, _ = w.Write([]byte(`{"data":{"ready":true}}`))
	}))
	defer api.Close()

	c := New(Config{Endpoint: api.URL, TokenURL: token.URL, ClientID: "cid", Tenant: "acme", ServiceAccountName: "sa", ServiceAccountSecret: "secret"})
	var out struct{ Ready bool }
	for i := 0; i < 2; i++ {
		if err := c.Do(context.Background(), `query { ready }`, nil, &out); err != nil {
			t.Fatal(err)
		}
	}
	if !out.Ready {
		t.Fatal("data not decoded")
	}
	if tokenCalls != 1 {
		t.Fatalf("token requested %d times, want 1 (cached)", tokenCalls)
	}
}

func TestDoReturnsGraphQLErrorsWithCode(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[{"message":"Quota exceeded for vcpu","extensions":{"code":"QUOTA_EXCEEDED"}}],"data":null}`))
	}))
	defer api.Close()
	c := New(Config{Endpoint: api.URL, Tenant: "acme", AccessToken: "tok"})
	err := c.Do(context.Background(), `mutation { x }`, nil, nil)
	ge, ok := err.(*Error)
	if !ok || ge.Code() != "QUOTA_EXCEEDED" {
		t.Fatalf("got %v", err)
	}
	if IsNotFound(err) {
		t.Fatal("quota error must not look like not-found")
	}
}

func TestWaitForTaskPollsUntilCompletedAndFailsOnFailed(t *testing.T) {
	calls := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		status := "RUNNING"
		if calls >= 3 {
			status = "COMPLETED"
		}
		_, _ = w.Write([]byte(`{"data":{"taskProgress":{"taskId":"t1","status":"` + status + `","progress":50,"result":"{\"vmid\":123}"}}}`))
	}))
	defer api.Close()
	c := New(Config{Endpoint: api.URL, Tenant: "acme", AccessToken: "tok"})
	p, err := c.WaitForTask(context.Background(), "t1", time.Millisecond)
	if err != nil || p.Status != "COMPLETED" || calls != 3 {
		t.Fatalf("p=%v err=%v calls=%d", p, err, calls)
	}

	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"taskProgress":{"taskId":"t2","status":"FAILED","progress":0,"error":"clone failed"}}}`))
	}))
	defer failed.Close()
	c2 := New(Config{Endpoint: failed.URL, Tenant: "acme", AccessToken: "tok"})
	if _, err := c2.WaitForTask(context.Background(), "t2", time.Millisecond); err == nil || err.Error() != "task failed: clone failed" {
		t.Fatalf("got %v", err)
	}
}

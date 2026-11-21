package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A stand-in for the platform: counts token requests and answers them.
func platform(t *testing.T, expires time.Time) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer my-access-token" {
			t.Errorf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		var request struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(body, &request)
		switch {
		case strings.Contains(request.Query, "tenantClusterToken"):
			calls++
			if request.Variables["name"] != "prod" {
				t.Errorf("cluster = %v", request.Variables["name"])
			}
			credential, _ := json.Marshal(map[string]any{
				"apiVersion": "client.authentication.k8s.io/v1",
				"kind":       "ExecCredential",
				"status":     map[string]any{"token": "cluster-token", "expirationTimestamp": expires.UTC().Format(time.RFC3339)},
			})
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"tenantClusterToken": map[string]any{"execCredential": string(credential)},
			}})
		case strings.Contains(request.Query, "tenantClusterKubeconfig"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"tenantClusterKubeconfig": "apiVersion: v1\nkind: Config\n",
			}})
		default:
			t.Errorf("unexpected query: %s", request.Query)
		}
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func environment(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestTokenPrintsAnExecCredentialAndReusesItWhileItIsGood(t *testing.T) {
	server, calls := platform(t, time.Now().Add(15*time.Minute))
	cache := t.TempDir()
	env := environment(map[string]string{"RSO_ACCESS_TOKEN": "my-access-token", "RSO_CACHE_DIR": cache})
	args := []string{"kubernetes", "token", "--cluster=prod", "--tenant=tenant-a", "--api=" + server.URL}

	var out bytes.Buffer
	if err := run(context.Background(), args, &out, env); err != nil {
		t.Fatal(err)
	}
	var credential execCredential
	if err := json.Unmarshal(out.Bytes(), &credential); err != nil || credential.Status.Token != "cluster-token" {
		t.Fatalf("output is not the credential: %s", out.String())
	}

	out.Reset()
	if err := run(context.Background(), args, &out, env); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Errorf("asked the platform %d times; the second run should have used the cache", *calls)
	}
	files, _ := filepath.Glob(filepath.Join(cache, "*.json"))
	if len(files) != 1 {
		t.Fatalf("cache files = %v", files)
	}
	if info, _ := os.Stat(files[0]); info.Mode().Perm() != 0o600 {
		t.Errorf("cache file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestTokenAsksAgainWhenTheCachedOneIsAboutToExpire(t *testing.T) {
	server, calls := platform(t, time.Now().Add(30*time.Second))
	env := environment(map[string]string{"RSO_ACCESS_TOKEN": "my-access-token", "RSO_CACHE_DIR": t.TempDir()})
	args := []string{"kubernetes", "token", "--cluster=prod", "--tenant=tenant-a", "--api=" + server.URL}
	for i := 0; i < 2; i++ {
		if err := run(context.Background(), args, io.Discard, env); err != nil {
			t.Fatal(err)
		}
	}
	if *calls != 2 {
		t.Errorf("asked the platform %d times, want 2", *calls)
	}
}

func TestKubeconfigAndUsage(t *testing.T) {
	server, _ := platform(t, time.Now().Add(time.Hour))
	env := environment(map[string]string{"RSO_ACCESS_TOKEN": "my-access-token", "RSO_NO_CACHE": "1"})
	var out bytes.Buffer
	err := run(context.Background(), []string{"kubernetes", "kubeconfig", "--cluster=prod", "--tenant=tenant-a", "--api=" + server.URL}, &out, env)
	if err != nil || !strings.HasPrefix(out.String(), "apiVersion: v1") {
		t.Fatalf("kubeconfig: %v %q", err, out.String())
	}
	if err := run(context.Background(), []string{"kubernetes", "token"}, io.Discard, env); err == nil {
		t.Error("a missing --cluster should be an error")
	}
	if err := run(context.Background(), nil, io.Discard, env); err != nil {
		t.Errorf("no arguments prints usage: %v", err)
	}
}

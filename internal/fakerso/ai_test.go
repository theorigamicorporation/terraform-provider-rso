// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theorigamicorporation/rsodev-go/platform"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
)

// A key is created once per name, listed until it is revoked, and its name
// is free again afterwards.
func TestAIAPIKeyLifecycle(t *testing.T) {
	api := fakerso.New()
	defer api.Close()
	ctx := context.Background()
	client := signedIn(t, api, platform.WithTenant("acme"))

	created, err := client.CreateAIAPIKey(ctx, platform.AIAPIKeyInput{
		Name: "ci", Models: []string{"qwen3"}, ExpiresAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if key := created.APIKey; key.ID == "" || !strings.HasPrefix(created.Secret, key.Preview) || key.ExpiresAt == nil || !slices.Equal(key.Models, []string{"qwen3"}) {
		t.Fatalf("created %+v", created)
	}
	if _, err := client.CreateAIAPIKey(ctx, platform.AIAPIKeyInput{Name: "ci"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("a name in use: %v", err)
	}
	for field, input := range map[string]platform.AIAPIKeyInput{
		"name":      {Name: "Not A Name"},
		"models":    {Name: "other", Models: []string{"not a model"}},
		"expiresAt": {Name: "other", ExpiresAt: time.Now().Add(-time.Hour)},
	} {
		if _, err := client.CreateAIAPIKey(ctx, input); err == nil || !strings.Contains(err.Error(), field+":") {
			t.Errorf("an invalid %s: %v", field, err)
		}
	}
	found, err := client.FindAIAPIKey(ctx, created.APIKey.ID)
	if err != nil || found == nil || found.Name != "ci" {
		t.Fatalf("find: %+v, %v", found, err)
	}

	if err := client.RevokeAIAPIKey(ctx, created.APIKey.ID); err != nil {
		t.Fatal(err)
	}
	if gone, err := client.FindAIAPIKey(ctx, created.APIKey.ID); err != nil || gone != nil {
		t.Fatalf("a revoked key: %+v, %v", gone, err)
	}
	if err := client.RevokeAIAPIKey(ctx, created.APIKey.ID); !platform.IsNotFound(err) {
		t.Fatalf("revoking twice: %v", err)
	}
	again, err := client.CreateAIAPIKey(ctx, platform.AIAPIKeyInput{Name: "ci"})
	if err != nil || again.APIKey.ID == created.APIKey.ID || again.APIKey.ExpiresAt != nil || len(again.APIKey.Models) != 0 {
		t.Fatalf("the name of a revoked key: %+v, %v", again, err)
	}
	if names := api.AIAPIKeyNames(); !slices.Equal(names, []string{"ci"}) {
		t.Fatalf("keys %v", names)
	}
	if !api.RevokeAIAPIKey(again.APIKey.ID) || api.RevokeAIAPIKey(again.APIKey.ID) || len(api.AIAPIKeyNames()) != 0 {
		t.Fatal("revoking behind the client's back")
	}
}

// The models say which ones the platform provides.
func TestAIModels(t *testing.T) {
	api := fakerso.New()
	defer api.Close()
	ctx := context.Background()
	client := signedIn(t, api, platform.WithTenant("acme"))

	models, err := client.ListAIModels(ctx)
	if err != nil || len(models) != 2 {
		t.Fatalf("models %+v, %v", models, err)
	}
	if m := models[0]; !m.Managed || m.Description == "" || m.Details != nil {
		t.Errorf("the platform's model: %+v", m)
	}
	one, err := client.GetAIModel(ctx, models[1].Name)
	if err != nil || one.Managed || one.Details == nil || one.Details.ParameterSize == "" {
		t.Fatalf("the tenant's model: %+v, %v", one, err)
	}
	if _, err := client.GetAIModel(ctx, "missing"); !platform.IsNotFound(err) {
		t.Fatalf("a model that does not exist: %v", err)
	}
}

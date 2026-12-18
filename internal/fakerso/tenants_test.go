// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package fakerso_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/theorigamicorporation/rsodev-go/platform"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
)

func signedIn(t *testing.T, api *fakerso.Server, opts ...platform.Option) *platform.Client {
	t.Helper()
	client, err := platform.New(append([]platform.Option{
		platform.WithEndpoint(api.URL), platform.WithTokenURL(api.TokenURL()), platform.WithClientID("test"),
		platform.WithServiceAccount("ci", "secret"),
	}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

var quick = platform.WaitOptions{Interval: time.Millisecond, Timeout: 5 * time.Second}

// An organisation is made and waited for without a tenant, and deleted only
// when it holds nothing, deleting is switched on and its name is repeated.
func TestOrganisationLifecycle(t *testing.T) {
	api := fakerso.New()
	defer api.Close()
	api.TenantSetupPolls = 2
	ctx := context.Background()
	client := signedIn(t, api)

	created, err := client.CreateTenant(ctx, "Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Region != platform.RegionBGCentral1 {
		t.Fatalf("created %+v, want an id and the default region", created)
	}
	first, err := client.TenantStatus(ctx, created.ID)
	if err != nil || first.State != platform.TenantSettingUp || first.Ready {
		t.Fatalf("first status %+v, %v, want SETTING_UP", first, err)
	}
	status, err := client.WaitForTenant(ctx, created.ID, quick)
	if err != nil || status.State != platform.TenantReady || !status.Selectable {
		t.Fatalf("waited: %+v, %v, want READY and selectable", status, err)
	}

	two := 2
	api.BlockTenantDeletion(created.ID,
		fakerso.TenantBlocker{Kind: "INSTANCES", Count: &two, Names: []string{"web", "db"}},
		fakerso.TenantBlocker{Kind: "BUCKETS"})
	err = client.DeleteTenant(ctx, created.ID, "Acme")
	blockers := platform.TenantBlockers(err)
	if !platform.IsConflict(err) || len(blockers) != 2 || blockers[0].Kind != "INSTANCES" || *blockers[0].Count != 2 ||
		len(blockers[0].Names) != 2 || blockers[1].Count != nil {
		t.Fatalf("refusal %v with blockers %+v, want a conflict naming both", err, blockers)
	}
	listed, err := client.TenantDeletionBlockers(ctx, created.ID)
	if err != nil || len(listed) != 2 {
		t.Fatalf("blockers %+v, %v", listed, err)
	}
	api.BlockTenantDeletion(created.ID)

	api.SetTenantDeletionOff(true)
	if err := client.DeleteTenant(ctx, created.ID, "Acme"); !platform.HasCode(err, platform.CodeNotConfigured) {
		t.Fatalf("switched off: %v, want NOT_CONFIGURED", err)
	}
	api.SetTenantDeletionOff(false)

	if err := client.DeleteTenant(ctx, created.ID, "acme"); err == nil {
		t.Fatal("a deletion that does not repeat the name went through")
	}
	api.FailTenantDeletion(created.ID, 1)
	if err := client.DeleteTenant(ctx, created.ID, "Acme"); !platform.HasCode(err, "TENANT_DELETE_INCOMPLETE") {
		t.Fatalf("half way: %v, want TENANT_DELETE_INCOMPLETE", err)
	}
	if err := client.DeleteTenant(ctx, created.ID, "Acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.TenantStatus(ctx, created.ID); !platform.IsNotFound(err) {
		t.Fatalf("after the deletion: %v, want not found", err)
	}
	if ids := api.TenantIDs(); len(ids) != 0 {
		t.Fatalf("left over: %v", ids)
	}
}

func TestOrganisationSetupFailure(t *testing.T) {
	api := fakerso.New()
	defer api.Close()
	api.TenantSetupFailure = "the private network could not be made"
	ctx := context.Background()
	client := signedIn(t, api)
	created, err := client.CreateTenant(ctx, "Acme", platform.RegionEUWest1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.WaitForTenant(ctx, created.ID, quick)
	var notReady *platform.TenantNotReadyError
	if !errors.As(err, &notReady) || notReady.Status.State != platform.TenantFailed || notReady.Status.Message != api.TenantSetupFailure {
		t.Fatalf("waited: %v, want the failure and its message", err)
	}
}

func TestOrganisationInputIsChecked(t *testing.T) {
	api := fakerso.New()
	defer api.Close()
	client := signedIn(t, api)
	if _, err := client.CreateTenant(context.Background(), "ab", ""); platform.KindOf(err) != platform.KindInvalid {
		t.Fatalf("short name: %v", err)
	}
	if _, err := client.CreateTenant(context.Background(), "Acme", "MARS_1"); platform.KindOf(err) != platform.KindInvalid {
		t.Fatalf("unknown region: %v", err)
	}
	if _, err := client.TenantStatus(context.Background(), "00000000-0000-4000-a000-999999999999"); !platform.IsNotFound(err) {
		t.Fatalf("unknown organisation: %v, want not found", err)
	}
}

// A token acts in the organisations that existed when it was issued: one the
// fake did not issue, or issued earlier, is refused for a new organisation.
func TestTokenFromBeforeTheOrganisationCannotActInIt(t *testing.T) {
	api := fakerso.New()
	defer api.Close()
	ctx := context.Background()
	fixed, err := platform.New(platform.WithEndpoint(api.URL), platform.WithAccessToken("handed-over"))
	if err != nil {
		t.Fatal(err)
	}
	created, err := fixed.CreateTenant(ctx, "Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	status, err := fixed.WaitForTenant(ctx, created.ID, quick)
	if err != nil || status.Selectable {
		t.Fatalf("waited: %+v, %v, want ready and not selectable", status, err)
	}
	inside := fixed.ForTenant(created.ID)
	if _, err := inside.CreateRegistry(ctx, "images"); !platform.IsUnauthenticated(err) {
		t.Fatalf("a call in the organisation with the old token: %v, want an authentication error", err)
	}
	if err := fixed.DeleteTenant(ctx, created.ID, "Acme"); !platform.IsUnauthenticated(err) {
		t.Fatalf("the deletion with the old token: %v, want an authentication error", err)
	}

	// A sign-in after the organisation was made can do both.
	fresh := signedIn(t, api, platform.WithTenant(created.ID))
	if _, err := fresh.CreateRegistry(ctx, "images"); err != nil {
		t.Fatal(err)
	}
	if got := api.RequestsFor(created.ID); !slices.Contains(got, "createDockerRegistry") {
		t.Fatalf("requests for the organisation: %v, want the registry among them", got)
	}
	if err := fresh.DeleteTenant(ctx, created.ID, "Acme"); err != nil {
		t.Fatal(err)
	}

	// The tenant of the other tests is no organisation of the fake's and
	// takes any token, as before.
	old, err := platform.New(platform.WithEndpoint(api.URL), platform.WithAccessToken("handed-over"), platform.WithTenant("acme"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.CreateRegistry(ctx, "other"); err != nil {
		t.Fatal(err)
	}
	// Everything but the organisations still needs a tenant.
	if _, err := fixed.CreateRegistry(ctx, "none"); !platform.IsUnauthenticated(err) {
		t.Fatalf("a call without a tenant: %v, want an authentication error", err)
	}
}

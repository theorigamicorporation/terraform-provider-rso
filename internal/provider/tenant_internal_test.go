// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// configure runs the provider's Configure with the given tenant argument
// (nil: left out) and returns what it hands to the resources.
func configure(t *testing.T, tenant *tftypes.Value) (*providerData, diag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	p := New("test")()
	var schema provider.SchemaResponse
	p.Schema(ctx, provider.SchemaRequest{}, &schema)
	object, ok := schema.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("the provider schema is not an object")
	}
	values := map[string]tftypes.Value{}
	for name, kind := range object.AttributeTypes {
		values[name] = tftypes.NewValue(kind, nil)
	}
	if tenant != nil {
		values["tenant"] = *tenant
	}
	var resp provider.ConfigureResponse
	p.Configure(ctx, provider.ConfigureRequest{Config: tfsdk.Config{Schema: schema.Schema, Raw: tftypes.NewValue(object, values)}}, &resp)
	data, _ := resp.ResourceData.(*providerData)
	if data != nil && resp.DataSourceData != resp.ResourceData {
		t.Fatal("data sources and resources were handed different data")
	}
	return data, resp.Diagnostics
}

func signInFromEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("RSO_API_URL", "http://127.0.0.1:1/graphql")
	t.Setenv("RSO_ACCESS_TOKEN", "test-token")
	t.Setenv("RSO_SERVICE_ACCOUNT_NAME", "")
	t.Setenv("RSO_SERVICE_ACCOUNT_SECRET", "")
}

func TestProviderConfiguresWithoutATenant(t *testing.T) {
	signInFromEnvironment(t)
	t.Setenv("RSO_TENANT", "")
	data, diags := configure(t, nil)
	if diags.HasError() || data == nil {
		t.Fatalf("configure without a tenant: %v", diags)
	}

	// rso_tenant gets a client; everything else is told what is missing.
	var none diag.Diagnostics
	if client := accountClient(data, &none); client == nil || client.Tenant() != "" || none.HasError() {
		t.Fatalf("client for organisations: %v, %v", client, none)
	}
	var refused diag.Diagnostics
	if client := apiClient(data, &refused); client != nil {
		t.Fatal("a tenant-scoped client was handed out without a tenant")
	}
	if len(refused) != 1 || refused[0].Summary() != "Missing tenant" {
		t.Fatalf("diagnostics %v, want one: Missing tenant", refused)
	}
	for _, want := range []string{"needs a tenant", "tenant argument", "RSO_TENANT", "rso_tenant.<name>.id"} {
		if !strings.Contains(refused[0].Detail(), want) {
			t.Errorf("the diagnostic does not mention %q: %s", want, refused[0].Detail())
		}
	}
}

func TestProviderTenantFromArgumentAndEnvironment(t *testing.T) {
	signInFromEnvironment(t)
	t.Setenv("RSO_TENANT", "from-env")
	for name, tc := range map[string]struct {
		tenant *tftypes.Value
		want   string
	}{
		"environment": {nil, "from-env"},
		"argument":    {value("from-config"), "from-config"},
	} {
		data, diags := configure(t, tc.tenant)
		if diags.HasError() {
			t.Fatalf("%s: %v", name, diags)
		}
		var none diag.Diagnostics
		scoped, account := apiClient(data, &none), accountClient(data, &none)
		if none.HasError() || scoped == nil || scoped.Tenant() != tc.want || account != scoped {
			t.Fatalf("%s: tenant %v, diagnostics %v, want %q on one client", name, scoped, none, tc.want)
		}
	}
}

func value(text string) *tftypes.Value {
	v := tftypes.NewValue(tftypes.String, text)
	return &v
}

// A tenant that is known only after apply (the id of an rso_tenant that is
// still to be created) configures the provider. The environment does not
// stand in for it, and a call that needs the tenant is refused clearly.
func TestProviderAcceptsATenantThatIsNotKnownYet(t *testing.T) {
	signInFromEnvironment(t)
	t.Setenv("RSO_TENANT", "from-env")
	unknown := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	data, diags := configure(t, &unknown)
	if diags.HasError() || data == nil {
		t.Fatalf("configure with an unknown tenant: %v", diags)
	}
	var none diag.Diagnostics
	scoped, account := apiClient(data, &none), accountClient(data, &none)
	if none.HasError() || scoped == nil || account == nil {
		t.Fatalf("clients %v %v, diagnostics %v: planning must not fail", scoped, account, none)
	}
	if scoped.Tenant() != "" || account.Tenant() != "" {
		t.Fatalf("tenants %q and %q: RSO_TENANT must not stand in for a tenant that is not known yet", scoped.Tenant(), account.Tenant())
	}
	_, err := scoped.GetRegistry(context.Background(), "images")
	if !errors.Is(err, errTenantUnknown) {
		t.Fatalf("a call before the tenant is known: %v, want errTenantUnknown", err)
	}
	var reported diag.Diagnostics
	apiError(&reported, "read the registry", err)
	if len(reported) != 1 || reported[0].Summary() != "Tenant not known yet" || !strings.Contains(reported[0].Detail(), "-target=rso_tenant.<name>") {
		t.Fatalf("diagnostics %v, want: Tenant not known yet, with the way out", reported)
	}
}

// The sign-in of a service account is refused the same way while the tenant
// is not known: nothing is sent anywhere.
func TestNothingIsSentBeforeTheTenantIsKnown(t *testing.T) {
	data, err := newProviderData([]platform.Option{
		platform.WithEndpoint("http://127.0.0.1:1/graphql"), platform.WithTokenURL("http://127.0.0.1:1/token"),
		platform.WithClientID("test"), platform.WithServiceAccount("ci", "secret"),
	}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.scoped.GetRegistry(context.Background(), "images"); !errors.Is(err, errTenantUnknown) {
		t.Fatalf("%v, want errTenantUnknown", err)
	}
}

func TestTenantBlockerLine(t *testing.T) {
	two, twelve := 2, 12
	for _, tc := range []struct {
		blocker platform.TenantBlocker
		want    string
	}{
		{platform.TenantBlocker{Kind: "INSTANCES", Count: &two, Names: []string{"web", "db"}}, "INSTANCES (2): web, db"},
		{platform.TenantBlocker{Kind: "BUCKETS", Count: &twelve, Names: []string{"a", "b"}}, "BUCKETS (12): a, b, ..."},
		{platform.TenantBlocker{Kind: "VOLUMES", Message: "volumes could not be checked"}, "VOLUMES (could not be counted): volumes could not be checked"},
		{platform.TenantBlocker{Kind: "PROTECTED"}, "PROTECTED (could not be counted)"},
	} {
		if got := tenantBlockerLine(tc.blocker); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func refusal(code, message string, extensions map[string]any) error {
	all := map[string]any{"code": code}
	for k, v := range extensions {
		all[k] = v
	}
	return &platform.Error{StatusCode: http.StatusOK, Errors: []platform.GraphQLError{{Message: message, Extensions: all}}}
}

func TestTenantDeleteErrors(t *testing.T) {
	blockers := []any{
		map[string]any{"kind": "INSTANCES", "count": float64(2), "names": []any{"web", "db"}, "message": "2 instances: web, db"},
		map[string]any{"kind": "MEMBERS", "count": float64(1), "names": []any{"someone@example.com"}, "message": "1 other member"},
	}
	for name, tc := range map[string]struct {
		err     error
		summary string
		detail  []string
	}{
		"holds resources": {
			refusal(platform.CodeConflict, "The organisation cannot be deleted while it still holds resources", map[string]any{"blockers": blockers}),
			"Organisation still holds resources",
			[]string{"INSTANCES (2): web, db", "MEMBERS (1): someone@example.com", "never deletes", "nothing was removed", "does not manage"},
		},
		"conflict without a list": {
			refusal(platform.CodeConflict, "This organisation is already being deleted", nil),
			"Organisation still holds resources", []string{"already being deleted"},
		},
		"switched off": {
			refusal(platform.CodeNotConfigured, "Deleting an organisation is switched off on this platform", nil),
			"Deleting organisations is switched off on this platform", []string{"terraform state rm", "operator", "Nothing was changed"},
		},
		"half way": {
			refusal(codeTenantDeleteIncomplete, "The deletion stopped at the private network", nil),
			"Organisation only partly deleted", []string{"Run the destroy again", "private network"},
		},
		"old token": {
			refusal(platform.CodeAuthentication, "API Error", nil),
			"The access token cannot act in the organisation", []string{"service account", "issued"},
		},
		"anything else": {errors.New("boom"), "RSO API error", []string{"boom"}},
	} {
		var diags diag.Diagnostics
		tenantDeleteError(&diags, "Acme", "00000000-0000-4000-a000-000000000001", tc.err)
		if len(diags) != 1 || diags[0].Summary() != tc.summary {
			t.Errorf("%s: diagnostics %v, want %q", name, diags, tc.summary)
			continue
		}
		for _, want := range tc.detail {
			if !strings.Contains(diags[0].Detail(), want) {
				t.Errorf("%s: the diagnostic does not say %q: %s", name, want, diags[0].Detail())
			}
		}
	}
}

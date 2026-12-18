// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// providerData is what Configure hands to the resources and data sources.
type providerData struct {
	// account is the client for what belongs to no tenant: organisations.
	// It is scoped to the tenant when the provider has one.
	account *platform.Client
	// scoped is the client for everything that belongs to a tenant. It is
	// nil when the provider has no tenant, and a client that refuses every
	// call while the tenant is not known yet.
	scoped *platform.Client
}

// errTenantUnknown is what every call fails with while the provider's tenant
// is the id of an organisation that does not exist yet.
var errTenantUnknown = errors.New("the tenant of this provider configuration is not known yet")

// refuse is a transport that sends nothing.
type refuse struct{ err error }

func (r refuse) RoundTrip(*http.Request) (*http.Response, error) { return nil, r.err }

// newProviderData builds the clients of one provider configuration. A
// tenant that is unknown is one Terraform will only know during apply (the
// id of an rso_tenant it has still to create): planning a new resource needs
// no call, so the configuration is accepted, and a call that is made anyway
// fails with errTenantUnknown instead of reaching another tenant.
func newProviderData(opts []platform.Option, tenant string, tenantUnknown bool) (*providerData, error) {
	account, err := platform.New(append(opts[:len(opts):len(opts)], platform.WithTenant(tenant))...)
	if err != nil {
		return nil, err
	}
	data := &providerData{account: account}
	switch {
	case tenantUnknown:
		data.scoped, err = platform.New(append(opts[:len(opts):len(opts)],
			platform.WithHTTPClient(&http.Client{Transport: refuse{err: errTenantUnknown}}),
			platform.WithRetry(platform.RetryPolicy{Attempts: 1}))...)
		if err != nil {
			return nil, err
		}
	case tenant != "":
		data.scoped = account
	}
	return data, nil
}

func providerDataOf(data any, diags *diag.Diagnostics) *providerData {
	if data == nil {
		return nil // provider not configured yet (validation walk)
	}
	d, ok := data.(*providerData)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *providerData, got %T", data))
		return nil
	}
	return d
}

// missingTenant is the diagnostic of a resource or data source that belongs
// to a tenant, under a provider configuration that has none.
const missingTenant = "This resource or data source needs a tenant: set the provider's tenant argument or the RSO_TENANT environment variable, " +
	"or use a provider alias configured with rso_tenant.<name>.id. " +
	"Without a tenant the provider can only manage organisations (rso_tenant)."

// apiClient extracts the client handed over by Configure for something that
// belongs to a tenant. Every resource and data source except rso_tenant
// takes its client here, which is where a provider without a tenant is
// refused.
func apiClient(data any, diags *diag.Diagnostics) *platform.Client {
	d := providerDataOf(data, diags)
	if d == nil {
		return nil
	}
	if d.scoped == nil {
		diags.AddError("Missing tenant", missingTenant)
	}
	return d.scoped
}

// accountClient extracts the client for what belongs to no tenant. It works
// with and without a tenant in the provider.
func accountClient(data any, diags *diag.Diagnostics) *platform.Client {
	d := providerDataOf(data, diags)
	if d == nil {
		return nil
	}
	return d.account
}

// apiError reports a refused call. A feature that is switched off where the
// provider is pointed at gets a diagnostic of its own: nothing in the
// configuration can fix it.
func apiError(diags *diag.Diagnostics, action string, err error) {
	if errors.Is(err, errTenantUnknown) {
		diags.AddError("Tenant not known yet", fmt.Sprintf(
			"Could not %s: the tenant of this provider configuration is the id of an organisation that this run has still to create, "+
				"and this needs the tenant now. Nothing was changed.\n\n"+
				"A provider configured with rso_tenant.<name>.id can plan new resources before the organisation exists, but cannot read anything: "+
				"a data source, or a resource that is already in the state while the organisation is being replaced.\n\n"+
				"If the organisation is new, create it first (terraform apply -target=rso_tenant.<name>) and run again. "+
				"If it is being replaced (a new name or region), destroy what is inside it first: nothing moves to the new organisation, "+
				"and the old one is not deleted while it holds anything.",
			action))
		return
	}
	if platform.HasCode(err, platform.CodeNotConfigured) {
		diags.AddError("Feature not enabled on this platform", fmt.Sprintf(
			"Could not %s: %s\n\nThe platform this provider is configured for (endpoint and region) has this feature switched off, "+
				"so the resource cannot be managed there. Nothing was changed. Ask the platform's operator to enable it, or remove the resource from the configuration.",
			action, err))
		return
	}
	diags.AddError("RSO API error", fmt.Sprintf("Could not %s: %s", action, err))
}

// hostName is the form the platform keeps domain and host names in: lower
// case, without a trailing dot. A name written otherwise would read back
// differently from the configuration.
var hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// checkHostName adds an attribute error when a known value is not a host name
// in the platform's form.
func checkHostName(diags *diag.Diagnostics, attribute string, value types.String) {
	if value.IsNull() || value.IsUnknown() || hostName.MatchString(value.ValueString()) {
		return
	}
	diags.AddAttributeError(path.Root(attribute), "Invalid name",
		fmt.Sprintf("%q must be a full domain name in lower case without a trailing dot, such as shop.example.com.", value.ValueString()))
}

// sleep waits for d, or returns the context's error when it ends first.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// stringOrNull keeps an optional attribute null when the API has no value.
func stringOrNull(v string) types.String {
	if v == "" {
		return types.StringNull()
	}
	return types.StringValue(v)
}

// textPtr is an optional API value: nil when the attribute is unset.
func textPtr(v types.String) *string {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return nil
	}
	text := v.ValueString()
	return &text
}

// resourcesOf is the requests and limits of a workload, nil when none is set.
func resourcesOf(cpuRequest, memoryRequest, cpuLimit, memoryLimit types.String) *platform.Resources {
	list := func(cpu, memory types.String) *platform.ResourceList {
		c, m := textPtr(cpu), textPtr(memory)
		if c == nil && m == nil {
			return nil
		}
		return &platform.ResourceList{CPU: c, Memory: m}
	}
	requests, limits := list(cpuRequest, memoryRequest), list(cpuLimit, memoryLimit)
	if requests == nil && limits == nil {
		return nil
	}
	return &platform.Resources{Requests: requests, Limits: limits}
}

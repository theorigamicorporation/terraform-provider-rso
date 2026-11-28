// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// apiClient extracts the configured client handed over by Configure.
func apiClient(data any, diags *diag.Diagnostics) *platform.Client {
	if data == nil {
		return nil // provider not configured yet (validation walk)
	}
	c, ok := data.(*platform.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *platform.Client, got %T", data))
		return nil
	}
	return c
}

// apiError reports a refused call. A feature that is switched off where the
// provider is pointed at gets a diagnostic of its own: nothing in the
// configuration can fix it.
func apiError(diags *diag.Diagnostics, action string, err error) {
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

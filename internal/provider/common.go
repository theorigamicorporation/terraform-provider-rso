// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: MIT

package provider

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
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

func apiError(diags *diag.Diagnostics, action string, err error) {
	diags.AddError("RSO API error", fmt.Sprintf("Could not %s: %s", action, err))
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

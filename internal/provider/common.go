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

// optionalString sets key in m when the attribute has a value.
func optionalString(m map[string]any, key string, v types.String) {
	if !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" {
		m[key] = v.ValueString()
	}
}

// strPtr is the value for an optional API argument: nil when unset.
func strPtr(v types.String) any {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return nil
	}
	return v.ValueString()
}

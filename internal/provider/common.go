package provider

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/client"
)

// apiClient extracts the configured client handed over by Configure.
func apiClient(data any, diags *diag.Diagnostics) *client.Client {
	if data == nil {
		return nil // provider not configured yet (validation walk)
	}
	c, ok := data.(*client.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *client.Client, got %T", data))
		return nil
	}
	return c
}

func apiError(diags *diag.Diagnostics, action string, err error) {
	diags.AddError("RSO API error", fmt.Sprintf("Could not %s: %s", action, err))
}

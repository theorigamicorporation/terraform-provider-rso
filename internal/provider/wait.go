// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// isGone says whether the platform answered that the object does not exist.
// Only its code counts: an error whose text happens to say "not found" is an
// error, and must not drop anything from the state.
func isGone(err error) bool { return platform.HasCode(err, platform.CodeNotFound) }

// timeoutAttribute is how long a resource waits for the platform's
// background work.
func timeoutAttribute(standard, what string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true, Default: stringdefault.StaticString(standard),
		MarkdownDescription: fmt.Sprintf("How long %s may take, as a duration such as `90s`, `10m` or `1h`. Default `%s`.", what, standard),
	}
}

// checkTimeout refuses a timeout that is not a duration.
func checkTimeout(diags *diag.Diagnostics, value types.String) {
	if value.IsNull() || value.IsUnknown() {
		return
	}
	if d, err := time.ParseDuration(value.ValueString()); err != nil || d <= 0 {
		diags.AddAttributeError(path.Root("timeout"), "Invalid timeout",
			fmt.Sprintf("%q is not a duration. Write it like 90s, 10m or 1h.", value.ValueString()))
	}
}

// withTimeout limits ctx to a checked timeout; one that was imported and not
// read yet has the standard.
func withTimeout(ctx context.Context, value types.String, standard string) (context.Context, context.CancelFunc) {
	d, err := time.ParseDuration(value.ValueString())
	if err != nil || d <= 0 {
		d, _ = time.ParseDuration(standard)
	}
	return context.WithTimeout(ctx, d)
}

// finalError ends a wait: looking again cannot help.
type finalError struct{ err error }

func (e finalError) Error() string { return e.err.Error() }
func (e finalError) Unwrap() error { return e.err }

// stop ends a wait with a reason.
func stop(format string, args ...any) error { return finalError{fmt.Errorf(format, args...)} }

// maxFailedLooks is how many looks in a row may fail before a wait gives up.
// A wait can last long enough to see the API restart.
const maxFailedLooks = 5

// waitUntil looks every interval until the look says it is done, it fails for
// good or ctx ends.
func waitUntil(ctx context.Context, interval time.Duration, look func(context.Context) (bool, error)) error {
	failed := 0
	for {
		done, err := look(ctx)
		var final finalError
		switch {
		case ctx.Err() != nil:
			return waitEnded(ctx, err)
		case err == nil && done:
			return nil
		case err == nil:
			failed = 0
		case errors.As(err, &final):
			return final.err
		case !mayPass(err):
			return err
		default:
			if failed++; failed >= maxFailedLooks {
				return err
			}
		}
		if sleep(ctx, interval) != nil {
			return waitEnded(ctx, err)
		}
	}
}

// waitEnded is the error of a wait whose context ended.
func waitEnded(ctx context.Context, last error) error {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ctx.Err()
	}
	if last != nil && !errors.Is(last, context.DeadlineExceeded) {
		return fmt.Errorf("the timeout ended before it was done; the last look failed: %w", last)
	}
	return errors.New("the timeout ended before it was done")
}

// mayPass says whether a failed look is worth another: the platform did not
// answer, or had trouble of its own.
func mayPass(err error) bool {
	kind := platform.KindOf(err)
	return kind == platform.KindOther || kind == platform.KindUnavailable
}

// known says whether a value is set and known.
func known(value interface {
	IsNull() bool
	IsUnknown() bool
}) bool {
	return !value.IsNull() && !value.IsUnknown()
}

// checkRange refuses a known number outside min to max.
func checkRange(diags *diag.Diagnostics, at path.Path, value types.Int64, lowest, highest int64, what string) {
	if known(value) && (value.ValueInt64() < lowest || value.ValueInt64() > highest) {
		diags.AddAttributeError(at, "Value out of range", fmt.Sprintf("%s is %d to %d, not %d.", what, lowest, highest, value.ValueInt64()))
	}
}

// checkOneOf refuses a known text that is not one of the values.
func checkOneOf(diags *diag.Diagnostics, at path.Path, value types.String, values ...string) {
	if !known(value) {
		return
	}
	for _, v := range values {
		if v == value.ValueString() {
			return
		}
	}
	diags.AddAttributeError(at, "Unknown value", fmt.Sprintf("%q is not one of %s.", value.ValueString(), strings.Join(values, ", ")))
}

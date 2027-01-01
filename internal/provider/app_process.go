// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// What an app runs and how it is checked: command, arguments and probes. None
// of it is managed until the configuration names it, so that what was set in
// the console stays.

const appUnmanaged = "Left out, what was set in the console stays; taken out of the configuration again, it goes back to the image's own."

type appProbeModel struct {
	Type                types.String `tfsdk:"type"`
	Path                types.String `tfsdk:"path"`
	Port                types.Int64  `tfsdk:"port"`
	InitialDelaySeconds types.Int64  `tfsdk:"initial_delay_seconds"`
	TimeoutSeconds      types.Int64  `tfsdk:"timeout_seconds"`
	PeriodSeconds       types.Int64  `tfsdk:"period_seconds"`
	SuccessThreshold    types.Int64  `tfsdk:"success_threshold"`
	FailureThreshold    types.Int64  `tfsdk:"failure_threshold"`
}

var appProbeTypes = map[string]attr.Type{
	"type": types.StringType, "path": types.StringType, "port": types.Int64Type, "initial_delay_seconds": types.Int64Type, "timeout_seconds": types.Int64Type,
	"period_seconds": types.Int64Type, "success_threshold": types.Int64Type, "failure_threshold": types.Int64Type,
}

func probeAttribute(what string) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional: true,
		MarkdownDescription: what + " What is left out of the block has the platform's default. Without the block, a check that was set in the console stays; " +
			"taken out of the configuration again, the check is removed.",
		Attributes: map[string]schema.Attribute{
			"type":                  schema.StringAttribute{Required: true, MarkdownDescription: "`HTTP` asks for `path`, and an answer from 200 to 399 is healthy; `TCP` connects to the port."},
			"path":                  schema.StringAttribute{Optional: true, MarkdownDescription: "For `HTTP`: the path to ask for, starting with a slash. Default `/`."},
			"port":                  schema.Int64Attribute{Optional: true, MarkdownDescription: "Port to check. Default: the app's `port`."},
			"initial_delay_seconds": schema.Int64Attribute{Optional: true, MarkdownDescription: "How long after the start the first check is made."},
			"timeout_seconds":       schema.Int64Attribute{Optional: true, MarkdownDescription: "How long a check may take."},
			"period_seconds":        schema.Int64Attribute{Optional: true, MarkdownDescription: "How often it is made."},
			"success_threshold":     schema.Int64Attribute{Optional: true, MarkdownDescription: "How many in a row have to succeed after a failure. Always 1 for `liveness_probe`."},
			"failure_threshold":     schema.Int64Attribute{Optional: true, MarkdownDescription: "How many in a row have to fail."},
		},
	}
}

func checkProbe(ctx context.Context, diags *diag.Diagnostics, at path.Path, value types.Object) {
	if !known(value) {
		return
	}
	var probe appProbeModel
	diags.Append(value.As(ctx, &probe, basetypes.ObjectAsOptions{})...)
	checkOneOf(diags, at.AtName("type"), probe.Type, platform.ProbeHTTP, platform.ProbeTCP)
	if !known(probe.Path) {
		return
	}
	if probe.Type.ValueString() == platform.ProbeTCP {
		diags.AddAttributeError(at.AtName("path"), "No path for TCP", "Only an HTTP check has a path.")
	} else if !strings.HasPrefix(probe.Path.ValueString(), "/") {
		diags.AddAttributeError(at.AtName("path"), "Invalid path", "path starts with a slash.")
	}
}

// words is a list of the configuration for the platform: nil leaves what the
// app has, and an empty one goes back to the image's own.
func words(ctx context.Context, diags *diag.Diagnostics, now, before types.List) []string {
	if now.IsNull() && before.IsNull() {
		return nil
	}
	list := []string{}
	if known(now) {
		diags.Append(now.ElementsAs(ctx, &list, false)...)
	}
	return list
}

func probeInput(ctx context.Context, diags *diag.Diagnostics, now, before types.Object) *platform.Probe {
	if now.IsNull() {
		if before.IsNull() {
			return nil
		}
		return &platform.Probe{Type: platform.ProbeNone}
	}
	var m appProbeModel
	diags.Append(now.As(ctx, &m, basetypes.ObjectAsOptions{})...)
	return &platform.Probe{
		Type: m.Type.ValueString(), Path: textPtr(m.Path), Port: intPtr(m.Port), InitialDelaySeconds: intPtr(m.InitialDelaySeconds), TimeoutSeconds: intPtr(m.TimeoutSeconds),
		PeriodSeconds: intPtr(m.PeriodSeconds), SuccessThreshold: intPtr(m.SuccessThreshold), FailureThreshold: intPtr(m.FailureThreshold),
	}
}

// process puts command, arguments and probes into the container. before is the
// state of the app, nil for a new one.
func (m *appModel) process(ctx context.Context, diags *diag.Diagnostics, c *platform.AppContainer, before *appModel) {
	if before == nil {
		before = &appModel{
			Command: types.ListNull(types.StringType), Args: types.ListNull(types.StringType),
			ReadinessProbe: types.ObjectNull(appProbeTypes), LivenessProbe: types.ObjectNull(appProbeTypes),
		}
	}
	c.Command, c.Args = words(ctx, diags, m.Command, before.Command), words(ctx, diags, m.Args, before.Args)
	c.ReadinessProbe = probeInput(ctx, diags, m.ReadinessProbe, before.ReadinessProbe)
	c.LivenessProbe = probeInput(ctx, diags, m.LivenessProbe, before.LivenessProbe)
}

// readProcess takes over what the app runs and how it is checked, for what the
// configuration manages.
func (m *appModel) readProcess(ctx context.Context, a *platform.App, diags *diag.Diagnostics) {
	if len(a.Template.Spec.Containers) == 0 {
		return
	}
	c := a.Template.Spec.Containers[0]
	read := func(current types.List, got []string) types.List {
		if current.IsNull() {
			return current
		}
		list, d := types.ListValueFrom(ctx, types.StringType, append([]string{}, got...))
		diags.Append(d...)
		return list
	}
	m.Command, m.Args = read(m.Command, c.Command), read(m.Args, c.Args)
	m.ReadinessProbe = readProbe(ctx, diags, m.ReadinessProbe, c.ReadinessProbe)
	m.LivenessProbe = readProbe(ctx, diags, m.LivenessProbe, c.LivenessProbe)
}

// readProbe takes over a probe the configuration manages. What the
// configuration left to the platform stays unset.
func readProbe(ctx context.Context, diags *diag.Diagnostics, current types.Object, got *platform.Probe) types.Object {
	if current.IsNull() {
		return current
	}
	if got == nil {
		return types.ObjectNull(appProbeTypes)
	}
	var m appProbeModel
	diags.Append(current.As(ctx, &m, basetypes.ObjectAsOptions{})...)
	m.Type = types.StringValue(got.Type)
	if !m.Path.IsNull() {
		m.Path = types.StringPointerValue(got.Path)
	}
	for _, field := range []struct {
		value *types.Int64
		got   *int
	}{
		{&m.Port, got.Port}, {&m.InitialDelaySeconds, got.InitialDelaySeconds}, {&m.TimeoutSeconds, got.TimeoutSeconds},
		{&m.PeriodSeconds, got.PeriodSeconds}, {&m.SuccessThreshold, got.SuccessThreshold}, {&m.FailureThreshold, got.FailureThreshold},
	} {
		if !field.value.IsNull() {
			*field.value = intValue(field.got)
		}
	}
	object, d := types.ObjectValueFrom(ctx, appProbeTypes, m)
	diags.Append(d...)
	return object
}

func intValue(n *int) types.Int64 {
	if n == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*n))
}

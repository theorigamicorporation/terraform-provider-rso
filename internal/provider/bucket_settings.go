// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// The limits of the settings, in days and in seconds.
const (
	lifecycleDaysMost = 3650
	retentionDaysMost = 365
	corsAgeMost       = 86400
)

// bucketSettingsModel is how a bucket behaves. What is null is not managed.
type bucketSettingsModel struct {
	Versioning     types.Bool   `tfsdk:"versioning"`
	PublicRead     types.Bool   `tfsdk:"public_read"`
	PublicURL      types.String `tfsdk:"public_url"`
	LifecycleRules types.List   `tfsdk:"lifecycle_rules"`
	CORSRules      types.List   `tfsdk:"cors_rules"`
	ObjectLock     types.Object `tfsdk:"object_lock"`
}

type bucketLifecycleModel struct {
	Prefix                     types.String `tfsdk:"prefix"`
	ExpireAfterDays            types.Int64  `tfsdk:"expire_after_days"`
	ExpireOldVersionsAfterDays types.Int64  `tfsdk:"expire_old_versions_after_days"`
	AbortUploadsAfterDays      types.Int64  `tfsdk:"abort_uploads_after_days"`
}

type bucketCORSModel struct {
	AllowedOrigins types.List  `tfsdk:"allowed_origins"`
	AllowedMethods types.List  `tfsdk:"allowed_methods"`
	AllowedHeaders types.List  `tfsdk:"allowed_headers"`
	ExposedHeaders types.List  `tfsdk:"exposed_headers"`
	MaxAgeSeconds  types.Int64 `tfsdk:"max_age_seconds"`
}

type bucketObjectLockModel struct {
	DefaultRetentionDays types.Int64 `tfsdk:"default_retention_days"`
}

var (
	textList            = types.ListType{ElemType: types.StringType}
	bucketLifecycleType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"prefix": types.StringType, "expire_after_days": types.Int64Type, "expire_old_versions_after_days": types.Int64Type, "abort_uploads_after_days": types.Int64Type,
	}}
	bucketCORSType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"allowed_origins": textList, "allowed_methods": textList, "allowed_headers": textList, "exposed_headers": textList, "max_age_seconds": types.Int64Type,
	}}
	bucketObjectLockTypes = map[string]attr.Type{"default_retention_days": types.Int64Type}
)

func unmanagedBucketSettings() bucketSettingsModel {
	return bucketSettingsModel{
		Versioning: types.BoolNull(), PublicRead: types.BoolNull(), PublicURL: types.StringNull(),
		LifecycleRules: types.ListNull(bucketLifecycleType), CORSRules: types.ListNull(bucketCORSType), ObjectLock: types.ObjectNull(bucketObjectLockTypes),
	}
}

func bucketSettingsAttributes() map[string]schema.Attribute {
	texts := func(required bool, what string) schema.ListAttribute {
		return schema.ListAttribute{Required: required, Optional: !required, ElementType: types.StringType, MarkdownDescription: what}
	}
	days := func(what string) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, MarkdownDescription: what + " 1 to 3650."}
	}
	return map[string]schema.Attribute{
		"versioning": schema.BoolAttribute{Optional: true,
			MarkdownDescription: "Whether an overwrite or a delete keeps the version before it. Old versions are stored and billed like any object. " +
				"Switched off, no new versions are kept; those there are stay."},
		"public_read": schema.BoolAttribute{Optional: true,
			MarkdownDescription: "Whether **anyone on the internet** can download an object whose name they know, without a key, at `public_url`. " +
				"Nobody can list the bucket or write that way. Changing it needs the role Admin."},
		"public_url": schema.StringAttribute{Computed: true, MarkdownDescription: "What the name of an object follows in its public address; null unless `public_read` is `true` here."},
		"lifecycle_rules": schema.ListNestedAttribute{
			Optional: true,
			MarkdownDescription: "What happens by itself, about once a day, to the objects whose names start with a prefix. The list is the whole list. " +
				"Each rule needs at least one number of days. Refused where the platform does not carry rules out (`lifecycleAvailable` of the bucket's settings in the API).",
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"prefix":                         schema.StringAttribute{Optional: true, MarkdownDescription: "Start of the names the rule is for. Left out: the whole bucket."},
				"expire_after_days":              days("Delete objects this many days after they were written. With versioning an old version stays."),
				"expire_old_versions_after_days": days("Delete an old version for good this many days after it was replaced or deleted."),
				"abort_uploads_after_days":       days("Remove the parts of an unfinished upload this many days after it began."),
			}},
		},
		"cors_rules": schema.ListNestedAttribute{
			Optional: true,
			MarkdownDescription: "Which web pages may use the bucket from a browser. A rule grants no access by itself. Without a rule the endpoint answers pages of every origin; " +
				"with rules only those they name. The list is the whole list.",
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"allowed_origins": texts(true, "Origins as a browser sends them, such as `https://app.example.com`, with at most one `*` in each, or `*` for every origin."),
				"allowed_methods": texts(true, "Any of `GET`, `PUT`, `POST`, `DELETE` and `HEAD`."),
				"allowed_headers": texts(false, "Request headers a page may send; `*` for all."),
				"exposed_headers": texts(false, "Response headers a page may read."),
				"max_age_seconds": schema.Int64Attribute{Optional: true, MarkdownDescription: "How long a browser remembers the answer, 0 to 86400."},
			}},
		},
		"object_lock": schema.SingleNestedAttribute{
			Optional: true,
			PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplaceIf(
				func(_ context.Context, req planmodifier.ObjectRequest, resp *objectplanmodifier.RequiresReplaceIfFuncResponse) {
					resp.RequiresReplace = req.StateValue.IsNull() != req.PlanValue.IsNull()
				}, "Object lock is chosen when a bucket is created.", "Object lock is chosen when a bucket is created.")},
			MarkdownDescription: "Lets versions of objects be kept from being deleted for a time. Versioning is then on for good. " +
				"Adding or removing the block creates a new bucket; `default_retention_days` changes in place. A bucket that holds locked versions cannot be destroyed.",
			Attributes: map[string]schema.Attribute{
				"default_retention_days": schema.Int64Attribute{Optional: true,
					MarkdownDescription: "Days each object written from now on is locked for, 1 to 365. Left out: none is locked by itself."},
			},
		},
	}
}

func (r *bucketResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg bucketModel
	diags := &resp.Diagnostics
	diags.Append(req.Config.Get(ctx, &cfg)...)
	if diags.HasError() {
		return
	}
	if known(cfg.ObjectLock) {
		if known(cfg.Versioning) && !cfg.Versioning.ValueBool() {
			diags.AddAttributeError(path.Root("versioning"), "Object lock needs versioning", "A bucket with object_lock keeps versions. Leave versioning out, or set it to true.")
		}
		var lock bucketObjectLockModel
		diags.Append(cfg.ObjectLock.As(ctx, &lock, basetypes.ObjectAsOptions{})...)
		checkRange(diags, path.Root("object_lock").AtName("default_retention_days"), lock.DefaultRetentionDays, 1, retentionDaysMost, "default_retention_days")
	}
	for i, element := range cfg.LifecycleRules.Elements() {
		object, ok := element.(types.Object)
		if !ok || !known(object) {
			continue
		}
		var rule bucketLifecycleModel
		diags.Append(object.As(ctx, &rule, basetypes.ObjectAsOptions{})...)
		at := path.Root("lifecycle_rules").AtListIndex(i)
		checkRange(diags, at.AtName("expire_after_days"), rule.ExpireAfterDays, 1, lifecycleDaysMost, "expire_after_days")
		checkRange(diags, at.AtName("expire_old_versions_after_days"), rule.ExpireOldVersionsAfterDays, 1, lifecycleDaysMost, "expire_old_versions_after_days")
		checkRange(diags, at.AtName("abort_uploads_after_days"), rule.AbortUploadsAfterDays, 1, lifecycleDaysMost, "abort_uploads_after_days")
		if rule.ExpireAfterDays.IsNull() && rule.ExpireOldVersionsAfterDays.IsNull() && rule.AbortUploadsAfterDays.IsNull() {
			diags.AddAttributeError(at, "Rule does nothing", "Set at least one of expire_after_days, expire_old_versions_after_days and abort_uploads_after_days.")
		}
	}
	for i, element := range cfg.CORSRules.Elements() {
		object, ok := element.(types.Object)
		if !ok || !known(object) {
			continue
		}
		var rule bucketCORSModel
		diags.Append(object.As(ctx, &rule, basetypes.ObjectAsOptions{})...)
		at := path.Root("cors_rules").AtListIndex(i)
		checkRange(diags, at.AtName("max_age_seconds"), rule.MaxAgeSeconds, 0, corsAgeMost, "max_age_seconds")
		for j, method := range rule.AllowedMethods.Elements() {
			if text, ok := method.(types.String); ok {
				checkOneOf(diags, at.AtName("allowed_methods").AtListIndex(j), text, "GET", "PUT", "POST", "DELETE", "HEAD")
			}
		}
	}
}

// managed tells whether the configuration has any of the settings.
func (m *bucketSettingsModel) managed() bool {
	return !m.Versioning.IsNull() || !m.PublicRead.IsNull() || !m.LifecycleRules.IsNull() || !m.CORSRules.IsNull() || !m.ObjectLock.IsNull()
}

// lifecycleRules are the rules as the platform takes them; never nil.
func lifecycleRules(ctx context.Context, diags *diag.Diagnostics, list types.List) []platform.BucketLifecycleRule {
	var entries []bucketLifecycleModel
	if known(list) {
		diags.Append(list.ElementsAs(ctx, &entries, false)...)
	}
	rules := make([]platform.BucketLifecycleRule, 0, len(entries))
	for _, e := range entries {
		rules = append(rules, platform.BucketLifecycleRule{
			Prefix: e.Prefix.ValueString(), ExpireAfterDays: intPtr(e.ExpireAfterDays),
			ExpireOldVersionsAfterDays: intPtr(e.ExpireOldVersionsAfterDays), AbortUploadsAfterDays: intPtr(e.AbortUploadsAfterDays),
		})
	}
	return rules
}

// corsRules are the rules as the platform takes them; never nil.
func corsRules(ctx context.Context, diags *diag.Diagnostics, list types.List) []platform.BucketCORSRule {
	var entries []bucketCORSModel
	if known(list) {
		diags.Append(list.ElementsAs(ctx, &entries, false)...)
	}
	rules := make([]platform.BucketCORSRule, 0, len(entries))
	for _, e := range entries {
		rules = append(rules, platform.BucketCORSRule{
			AllowedOrigins: texts(ctx, diags, e.AllowedOrigins), AllowedMethods: texts(ctx, diags, e.AllowedMethods),
			AllowedHeaders: texts(ctx, diags, e.AllowedHeaders), ExposedHeaders: texts(ctx, diags, e.ExposedHeaders), MaxAgeSeconds: intPtr(e.MaxAgeSeconds),
		})
	}
	return rules
}

// texts is a list of the configuration; nil when it is unset or empty.
func texts(ctx context.Context, diags *diag.Diagnostics, list types.List) []string {
	if !known(list) || len(list.Elements()) == 0 {
		return nil
	}
	var out []string
	diags.Append(list.ElementsAs(ctx, &out, false)...)
	return out
}

// textsValue is such a list as the platform has it; null when it is empty.
func textsValue(ctx context.Context, diags *diag.Diagnostics, list []string) types.List {
	if len(list) == 0 {
		return types.ListNull(types.StringType)
	}
	value, d := types.ListValueFrom(ctx, types.StringType, list)
	diags.Append(d...)
	return value
}

// retention is the default retention in days, 0 for none.
func (m *bucketSettingsModel) retention(ctx context.Context, diags *diag.Diagnostics) int {
	var lock bucketObjectLockModel
	if known(m.ObjectLock) {
		diags.Append(m.ObjectLock.As(ctx, &lock, basetypes.ObjectAsOptions{})...)
	}
	return int(lock.DefaultRetentionDays.ValueInt64())
}

// create makes the bucket, with object lock where the plan has it.
func (r *bucketResource) create(ctx context.Context, diags *diag.Diagnostics, plan *bucketModel) (*platform.Bucket, error) {
	if plan.ObjectLock.IsNull() {
		return r.api.CreateBucket(ctx, plan.Name.ValueString())
	}
	lock := platform.BucketObjectLock{}
	if days := plan.retention(ctx, diags); days > 0 {
		lock.DefaultRetentionDays = &days
	}
	return r.api.CreateBucketWithObjectLock(ctx, plan.Name.ValueString(), lock)
}

// apply brings the settings of the bucket from before to m, and reports
// whether all of them took. Only what differs is sent.
func (r *bucketResource) apply(ctx context.Context, diags *diag.Diagnostics, name string, m, before *bucketSettingsModel) bool {
	done := func(what string, settings *platform.BucketSettings, err error) bool {
		if err != nil {
			apiError(diags, what, err)
			return false
		}
		m.PublicURL = types.StringNull()
		if m.PublicRead.ValueBool() {
			m.PublicURL = types.StringPointerValue(settings.PublicURL)
		}
		return true
	}
	// Null is off: for a setting that was managed it switches it off, and a new
	// bucket has none.
	if on := m.Versioning.ValueBool(); on != before.Versioning.ValueBool() && (on || m.ObjectLock.IsNull()) {
		settings, err := r.api.SetBucketVersioning(ctx, name, on)
		if !done("set the versioning of the bucket", settings, err) {
			return false
		}
	} else if !on && !m.Versioning.IsNull() && before.Versioning.IsNull() {
		// Off in the configuration for the first time: the console may have
		// switched it on.
		settings, err := r.api.GetBucketSettings(ctx, name)
		if err == nil && settings.Versioning == platform.BucketVersioningEnabled {
			settings, err = r.api.SetBucketVersioning(ctx, name, false)
		}
		if !done("set the versioning of the bucket", settings, err) {
			return false
		}
	}
	if !m.PublicRead.Equal(before.PublicRead) {
		settings, err := r.api.SetBucketPublicRead(ctx, name, m.PublicRead.ValueBool())
		if !done("set who can read the bucket", settings, err) {
			return false
		}
	}
	if !m.LifecycleRules.Equal(before.LifecycleRules) {
		settings, err := r.api.SetBucketLifecycleRules(ctx, name, lifecycleRules(ctx, diags, m.LifecycleRules))
		if !done("set the lifecycle rules of the bucket", settings, err) {
			return false
		}
	}
	if !m.CORSRules.Equal(before.CORSRules) {
		settings, err := r.api.SetBucketCORSRules(ctx, name, corsRules(ctx, diags, m.CORSRules))
		if !done("set the CORS rules of the bucket", settings, err) {
			return false
		}
	}
	if days := m.retention(ctx, diags); !m.ObjectLock.IsNull() && days != before.retention(ctx, diags) {
		settings, err := r.api.SetBucketDefaultRetention(ctx, name, days)
		if !done("set the default retention of the bucket", settings, err) {
			return false
		}
	}
	return !diags.HasError()
}

// readSettings takes over the settings the configuration manages.
func (m *bucketSettingsModel) readSettings(ctx context.Context, diags *diag.Diagnostics, s *platform.BucketSettings) {
	if !m.Versioning.IsNull() {
		m.Versioning = types.BoolValue(s.Versioning == platform.BucketVersioningEnabled)
	}
	m.PublicURL = types.StringNull()
	if !m.PublicRead.IsNull() {
		m.PublicRead = types.BoolValue(s.PublicRead)
		if s.PublicRead {
			m.PublicURL = types.StringPointerValue(s.PublicURL)
		}
	}
	// Rules that mean the same are kept as they are written.
	if !m.LifecycleRules.IsNull() && !sameRules(lifecycleRules(ctx, diags, m.LifecycleRules), s.LifecycleRules) {
		m.LifecycleRules = lifecycleValue(ctx, diags, s.LifecycleRules)
	}
	if !m.CORSRules.IsNull() && !sameRules(corsRules(ctx, diags, m.CORSRules), plainCORS(s.CORSRules)) {
		m.CORSRules = corsValue(ctx, diags, s.CORSRules)
	}
	if !m.ObjectLock.IsNull() {
		m.ObjectLock = objectLockValue(ctx, diags, s.ObjectLock)
	}
}

func sameRules[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}

// plainCORS has nil for an empty list, as corsRules does.
func plainCORS(rules []platform.BucketCORSRule) []platform.BucketCORSRule {
	out := make([]platform.BucketCORSRule, 0, len(rules))
	for _, rule := range rules {
		for _, list := range []*[]string{&rule.AllowedOrigins, &rule.AllowedMethods, &rule.AllowedHeaders, &rule.ExposedHeaders} {
			if len(*list) == 0 {
				*list = nil
			}
		}
		out = append(out, rule)
	}
	return out
}

func lifecycleValue(ctx context.Context, diags *diag.Diagnostics, rules []platform.BucketLifecycleRule) types.List {
	entries := make([]bucketLifecycleModel, 0, len(rules))
	for _, rule := range rules {
		entries = append(entries, bucketLifecycleModel{
			Prefix: stringOrNull(rule.Prefix), ExpireAfterDays: intValue(rule.ExpireAfterDays),
			ExpireOldVersionsAfterDays: intValue(rule.ExpireOldVersionsAfterDays), AbortUploadsAfterDays: intValue(rule.AbortUploadsAfterDays),
		})
	}
	list, d := types.ListValueFrom(ctx, bucketLifecycleType, entries)
	diags.Append(d...)
	return list
}

func corsValue(ctx context.Context, diags *diag.Diagnostics, rules []platform.BucketCORSRule) types.List {
	entries := make([]bucketCORSModel, 0, len(rules))
	for _, rule := range rules {
		entries = append(entries, bucketCORSModel{
			AllowedOrigins: textsValue(ctx, diags, rule.AllowedOrigins), AllowedMethods: textsValue(ctx, diags, rule.AllowedMethods),
			AllowedHeaders: textsValue(ctx, diags, rule.AllowedHeaders), ExposedHeaders: textsValue(ctx, diags, rule.ExposedHeaders), MaxAgeSeconds: intValue(rule.MaxAgeSeconds),
		})
	}
	list, d := types.ListValueFrom(ctx, bucketCORSType, entries)
	diags.Append(d...)
	return list
}

func objectLockValue(ctx context.Context, diags *diag.Diagnostics, lock *platform.BucketObjectLock) types.Object {
	if lock == nil {
		return types.ObjectNull(bucketObjectLockTypes)
	}
	object, d := types.ObjectValueFrom(ctx, bucketObjectLockTypes, bucketObjectLockModel{DefaultRetentionDays: intValue(lock.DefaultRetentionDays)})
	diags.Append(d...)
	return object
}

// importSettings puts the settings that are not the standard ones into the
// state of an imported bucket: the next plan then shows those the
// configuration does not have.
func (r *bucketResource) importSettings(ctx context.Context, name string, resp *resource.ImportStateResponse) {
	s, err := r.api.GetBucketSettings(ctx, name)
	if err != nil {
		if !isGone(err) { // a bucket that is not there is reported by the import itself
			apiError(&resp.Diagnostics, "read the settings of the bucket", err)
		}
		return
	}
	set := func(attribute string, value any) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attribute), value)...)
	}
	if s.Versioning == platform.BucketVersioningEnabled && s.ObjectLock == nil {
		set("versioning", true)
	}
	if s.PublicRead {
		set("public_read", true)
	}
	if len(s.LifecycleRules) > 0 {
		set("lifecycle_rules", lifecycleValue(ctx, &resp.Diagnostics, s.LifecycleRules))
	}
	if len(s.CORSRules) > 0 {
		set("cors_rules", corsValue(ctx, &resp.Diagnostics, s.CORSRules))
	}
	if s.ObjectLock != nil {
		set("object_lock", objectLockValue(ctx, &resp.Diagnostics, s.ObjectLock))
	}
}

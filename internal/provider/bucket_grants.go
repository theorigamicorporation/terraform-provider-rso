// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// bucketGrantModel is a bucket and what may be done with its objects.
type bucketGrantModel struct {
	Name   types.String `tfsdk:"name"`
	Access types.String `tfsdk:"access"`
}

var bucketGrantType = types.ObjectType{AttrTypes: map[string]attr.Type{"name": types.StringType, "access": types.StringType}}

func bucketGrantObject() schema.NestedAttributeObject {
	return schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"name":   schema.StringAttribute{Required: true, MarkdownDescription: "The bucket: `rso_bucket.example.name`, not its `bucket`."},
		"access": schema.StringAttribute{Required: true, MarkdownDescription: "`READ` to read and list objects, `WRITE` to also write and delete them."},
	}}
}

// checkBucketGrants refuses an access that does not exist and a bucket that is
// named twice.
func checkBucketGrants(ctx context.Context, diags *diag.Diagnostics, at path.Path, grants types.Set) {
	seen := map[string]bool{}
	for _, element := range grants.Elements() {
		object, ok := element.(types.Object)
		if !ok || !known(object) {
			continue
		}
		var grant bucketGrantModel
		diags.Append(object.As(ctx, &grant, basetypes.ObjectAsOptions{})...)
		checkOneOf(diags, at.AtSetValue(object).AtName("access"), grant.Access, platform.BucketRead, platform.BucketWrite)
		if known(grant.Name) {
			if seen[grant.Name.ValueString()] {
				diags.AddAttributeError(at, "Bucket named twice", grant.Name.ValueString()+" is in the list more than once.")
			}
			seen[grant.Name.ValueString()] = true
		}
	}
}

// bucketGrants are the buckets as the platform takes them; never nil.
func bucketGrants(ctx context.Context, diags *diag.Diagnostics, set types.Set) []platform.BucketGrant {
	var entries []bucketGrantModel
	if known(set) {
		diags.Append(set.ElementsAs(ctx, &entries, false)...)
	}
	grants := make([]platform.BucketGrant, 0, len(entries))
	for _, e := range entries {
		grants = append(grants, platform.BucketGrant{Name: e.Name.ValueString(), Access: e.Access.ValueString()})
	}
	return grants
}

func bucketGrantSet(ctx context.Context, diags *diag.Diagnostics, grants []platform.BucketGrant) types.Set {
	entries := make([]bucketGrantModel, 0, len(grants))
	for _, g := range grants {
		entries = append(entries, bucketGrantModel{Name: types.StringValue(g.Name), Access: types.StringValue(g.Access)})
	}
	set, d := types.SetValueFrom(ctx, bucketGrantType, entries)
	diags.Append(d...)
	return set
}

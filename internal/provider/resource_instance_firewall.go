// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// firewallConflicts is how often a change is taken up again after somebody
// else changed the firewall at the same time.
const firewallConflicts = 3

type instanceFirewallResource struct{ api *platform.Client }

type instanceFirewallModel struct {
	ID        types.String `tfsdk:"id"`
	VMID      types.Int64  `tfsdk:"vmid"`
	Enabled   types.Bool   `tfsdk:"enabled"`
	PolicyIn  types.String `tfsdk:"policy_in"`
	PolicyOut types.String `tfsdk:"policy_out"`
	Rules     types.List   `tfsdk:"rules"`
}

type instanceFirewallRule struct {
	Direction        types.String `tfsdk:"direction"`
	Action           types.String `tfsdk:"action"`
	Protocol         types.String `tfsdk:"protocol"`
	Source           types.String `tfsdk:"source"`
	Destination      types.String `tfsdk:"destination"`
	SourcePorts      types.String `tfsdk:"source_ports"`
	DestinationPorts types.String `tfsdk:"destination_ports"`
	Comment          types.String `tfsdk:"comment"`
	Enabled          types.Bool   `tfsdk:"enabled"`
}

func NewInstanceFirewallResource() resource.Resource { return &instanceFirewallResource{} }

func (r *instanceFirewallResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance_firewall"
}

func (r *instanceFirewallResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The firewall of an instance: whether it is on, what happens to traffic no rule matches, and the ordered list of rules. " +
			"Rules are matched top to bottom and the first that matches decides. Use one `rso_instance_firewall` per instance.\n\n" +
			"**What to know before using it:**\n\n" +
			"- **The resource owns the whole list.** Rules added elsewhere show up in the next plan as rules to remove. " +
			"Creating the resource is refused while the instance already has other rules: import it then, and look at the plan.\n" +
			"- **Rules an administrator of the platform set** with features this resource does not have stay in the list where they are. They are not shown and cannot be changed or removed. The first rule of an otherwise empty list goes above them.\n" +
			"- **Changes are made one rule at a time**, in an order that keeps every rule that stays in force. A new rule is added switched off, moved to its place and then switched on. " +
			"When the firewall is being turned on, the rules are put in place first.\n" +
			"- **Mind your own access.** With `policy_in = \"DROP\"` an instance is reachable only through what the rules accept, SSH included.\n" +
			"- **Destroy turns the firewall off**, deletes the rules and sets the policies back to `DROP` in and `ACCEPT` out, as on a new instance. " +
			"The instance is then reachable on every port from wherever its network can be reached.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Same as `vmid`."},
			"vmid": schema.Int64Attribute{
				Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				MarkdownDescription: "The instance, `rso_instance.<name>.vmid`. Changing it destroys the firewall of the one and creates that of the other.",
			},
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether the rules and policies are applied at all. Default `true`.",
			},
			"policy_in": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(platform.FirewallDrop),
				MarkdownDescription: "What happens to incoming traffic no rule matches: `ACCEPT`, `DROP`, or `REJECT`, which answers the sender. Default `DROP`.",
			},
			"policy_out": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(platform.FirewallAccept),
				MarkdownDescription: "What happens to outgoing traffic no rule matches. Default `ACCEPT`.",
			},
			"rules": schema.ListNestedAttribute{
				Optional:            true,
				MarkdownDescription: "The rules, top to bottom. Two rules must differ in more than `enabled`. Leave out for no rules.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"direction": schema.StringAttribute{Required: true, MarkdownDescription: "`IN` or `OUT`, as seen from the instance."},
					"action":    schema.StringAttribute{Required: true, MarkdownDescription: "`ACCEPT`, `DROP` or `REJECT`."},
					"protocol":  schema.StringAttribute{Optional: true, MarkdownDescription: "`TCP`, `UDP`, `ICMP` or `ICMPV6`. Leave out for any."},
					"source": schema.StringAttribute{Optional: true, MarkdownDescription: "Source addresses or networks, comma-separated without spaces, such as `198.51.100.0/24`. " +
						"At most 20, all IPv4 or all IPv6. Leave out for any."},
					"destination":       schema.StringAttribute{Optional: true, MarkdownDescription: "Destination addresses or networks, as `source`."},
					"source_ports":      schema.StringAttribute{Optional: true, MarkdownDescription: "Source ports, as `destination_ports`."},
					"destination_ports": schema.StringAttribute{Optional: true, MarkdownDescription: "Ports and `from:to` ranges, comma-separated without spaces, such as `80,443,8000:8100`. At most 15, a range counting as two. Needs the protocol `TCP` or `UDP`. Leave out for any."},
					"comment":           schema.StringAttribute{Optional: true, MarkdownDescription: "One line of text, at most 200 characters."},
					"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
						MarkdownDescription: "Set to `false` to keep the rule in the list without applying it. Default `true`."},
				}},
			},
		},
	}
}

func (r *instanceFirewallResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *instanceFirewallResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg instanceFirewallModel
	diags := &resp.Diagnostics
	diags.Append(req.Config.Get(ctx, &cfg)...)
	if diags.HasError() {
		return
	}
	actions := []string{platform.FirewallAccept, platform.FirewallDrop, platform.FirewallReject}
	checkOneOf(diags, path.Root("policy_in"), cfg.PolicyIn, actions...)
	checkOneOf(diags, path.Root("policy_out"), cfg.PolicyOut, actions...)
	if !known(cfg.Rules) {
		return
	}
	var seen []platform.FirewallRule
	for i, element := range cfg.Rules.Elements() {
		object, ok := element.(types.Object)
		if !ok || !known(object) {
			continue
		}
		var rule instanceFirewallRule
		diags.Append(object.As(ctx, &rule, basetypes.ObjectAsOptions{})...)
		at := path.Root("rules").AtListIndex(i)
		checkOneOf(diags, at.AtName("direction"), rule.Direction, platform.FirewallIn, platform.FirewallOut)
		checkOneOf(diags, at.AtName("action"), rule.Action, actions...)
		checkOneOf(diags, at.AtName("protocol"), rule.Protocol, platform.FirewallTCP, platform.FirewallUDP, platform.FirewallICMP, platform.FirewallICMPv6)
		checkFirewallMatch(diags, at, rule)
		if rule.unknown() {
			continue
		}
		written := rule.input()
		for _, other := range seen {
			if sameButEnabled(other, written) {
				diags.AddAttributeError(at, "Rule written twice", "Another rule above says the same: only the first of them ever matches. Remove one, or tell them apart with a comment.")
				break
			}
		}
		seen = append(seen, written)
	}
}

// checkFirewallMatch checks what a rule matches: its addresses, ports and
// comment, and whether they go together.
func checkFirewallMatch(diags *diag.Diagnostics, at path.Path, rule instanceFirewallRule) {
	refuse := func(attribute string, err error) {
		if err != nil {
			diags.AddAttributeError(at.AtName(attribute), "Invalid firewall rule", err.Error()+".")
		}
	}
	family := map[string]bool{}
	for attribute, value := range map[string]types.String{"source": rule.Source, "destination": rule.Destination} {
		if known(value) {
			ipv4, err := checkAddresses(value.ValueString())
			refuse(attribute, err)
			if err == nil {
				family[attribute] = ipv4
			}
		}
	}
	source, hasSource := family["source"]
	destination, hasDestination := family["destination"]
	if hasSource && hasDestination && source != destination {
		refuse("destination", errors.New("source and destination must both be IPv4 or both IPv6"))
	}
	if hasSource || hasDestination {
		ipv4 := (hasSource && source) || (!hasSource && destination)
		switch {
		case rule.Protocol.ValueString() == platform.FirewallICMP && !ipv4:
			refuse("protocol", errors.New("ICMP is for IPv4 addresses; use ICMPV6"))
		case rule.Protocol.ValueString() == platform.FirewallICMPv6 && ipv4:
			refuse("protocol", errors.New("ICMPV6 is for IPv6 addresses; use ICMP"))
		}
	}
	for attribute, value := range map[string]types.String{"source_ports": rule.SourcePorts, "destination_ports": rule.DestinationPorts} {
		if !known(value) {
			continue
		}
		refuse(attribute, checkPorts(value.ValueString()))
		if p := rule.Protocol.ValueString(); !rule.Protocol.IsUnknown() && p != platform.FirewallTCP && p != platform.FirewallUDP {
			refuse(attribute, errors.New("ports need the protocol TCP or UDP"))
		}
	}
	if known(rule.Comment) {
		refuse("comment", checkComment(rule.Comment.ValueString()))
	}
}

func (f instanceFirewallRule) unknown() bool {
	for _, v := range []types.String{f.Direction, f.Action, f.Protocol, f.Source, f.Destination, f.SourcePorts, f.DestinationPorts, f.Comment} {
		if v.IsUnknown() {
			return true
		}
	}
	return false
}

func (f instanceFirewallRule) input() platform.FirewallRule {
	return platform.FirewallRule{
		Direction: f.Direction.ValueString(), Action: f.Action.ValueString(), Protocol: textPtr(f.Protocol),
		Source: textPtr(f.Source), Dest: textPtr(f.Destination), SourcePorts: textPtr(f.SourcePorts), DestPorts: textPtr(f.DestinationPorts),
		Comment: textPtr(f.Comment), Enabled: f.Enabled.ValueBool(),
	}
}

func (m *instanceFirewallModel) wantedRules(ctx context.Context, diags *diag.Diagnostics) []platform.FirewallRule {
	var rules []instanceFirewallRule
	diags.Append(m.Rules.ElementsAs(ctx, &rules, false)...)
	out := make([]platform.FirewallRule, 0, len(rules))
	for _, rule := range rules {
		out = append(out, rule.input())
	}
	return out
}

// set takes over what the platform holds.
func (m *instanceFirewallModel) set(ctx context.Context, a *platform.InstanceFirewall, diags *diag.Diagnostics) {
	m.ID, m.Enabled = types.StringValue(strconv.FormatInt(m.VMID.ValueInt64(), 10)), types.BoolValue(a.Enabled)
	m.PolicyIn, m.PolicyOut = types.StringValue(a.PolicyIn), types.StringValue(a.PolicyOut)
	held := editableRules(a.Rules)
	if len(held) == 0 && len(m.Rules.Elements()) == 0 {
		return // no rules, written as an empty list or not at all
	}
	rules := make([]instanceFirewallRule, 0, len(held))
	for _, rule := range held {
		rules = append(rules, instanceFirewallRule{
			Direction: types.StringValue(rule.Direction), Action: types.StringValue(rule.Action), Protocol: types.StringPointerValue(rule.Protocol),
			Source: types.StringPointerValue(rule.Source), Destination: types.StringPointerValue(rule.Dest),
			SourcePorts: types.StringPointerValue(rule.SourcePorts), DestinationPorts: types.StringPointerValue(rule.DestPorts),
			Comment: types.StringPointerValue(rule.Comment), Enabled: types.BoolValue(rule.Enabled),
		})
	}
	list, d := types.ListValueFrom(ctx, m.Rules.ElementType(ctx), rules)
	diags.Append(d...)
	m.Rules = list
}

// apply makes the firewall what is wanted. A firewall that is being turned
// off is turned off first, so that a list half way done applies to nothing.
func (r *instanceFirewallResource) apply(ctx context.Context, vmid int, now *platform.InstanceFirewall, options platform.FirewallOptions, rules []platform.FirewallRule) error {
	var err error
	if now.Enabled && !*options.Enabled {
		if now, err = r.setOptions(ctx, vmid, now, options); err != nil {
			return err
		}
	}
	if now, err = r.setRules(ctx, vmid, now, rules); err != nil {
		return err
	}
	_, err = r.setOptions(ctx, vmid, now, options)
	return err
}

func (r *instanceFirewallResource) setOptions(ctx context.Context, vmid int, now *platform.InstanceFirewall, options platform.FirewallOptions) (*platform.InstanceFirewall, error) {
	if now.Enabled == *options.Enabled && now.PolicyIn == *options.PolicyIn && now.PolicyOut == *options.PolicyOut {
		return now, nil
	}
	// Every option is given, so which version it was made from does not matter.
	return r.api.SetInstanceFirewallOptions(ctx, vmid, options)
}

// setRules goes from the list as it is to the wanted one, step by step. When
// somebody else changed the list in between it is read and compared again.
func (r *instanceFirewallResource) setRules(ctx context.Context, vmid int, now *platform.InstanceFirewall, wanted []platform.FirewallRule) (*platform.InstanceFirewall, error) {
	conflicts := 0
	// Each wanted rule takes at most a few steps, each held one is deleted
	// once; more than that means the list does not take what it is given.
	for steps := 4 * (len(now.Rules) + len(wanted) + 1); steps > 0; steps-- {
		step := nextFirewallStep(now.Rules, wanted)
		if step.kind == firewallDone {
			return now, nil
		}
		changed, err := r.take(ctx, vmid, now, step)
		if platform.IsConflict(err) && conflicts < firewallConflicts {
			conflicts++
			changed, err = r.api.GetInstanceFirewall(ctx, vmid)
		}
		if err != nil {
			return nil, err
		}
		now = changed
	}
	return nil, errors.New("the rules read back differently from what was sent; is something else changing this firewall?")
}

// take does one step.
func (r *instanceFirewallResource) take(ctx context.Context, vmid int, now *platform.InstanceFirewall, step firewallStep) (*platform.InstanceFirewall, error) {
	digest := func(f *platform.InstanceFirewall) string {
		if f.RulesDigest == nil {
			return ""
		}
		return *f.RulesDigest
	}
	switch step.kind {
	case firewallUpdate:
		return r.api.UpdateFirewallRule(ctx, vmid, step.pos, digest(now), step.rule)
	case firewallMove:
		return r.api.MoveFirewallRule(ctx, vmid, step.pos, step.to, digest(now))
	case firewallDelete:
		return r.api.DeleteFirewallRule(ctx, vmid, step.pos, digest(now))
	}
	// A new rule always starts at the top. Until it is where it belongs it
	// must not decide anything; the next step switches it on.
	rule := step.rule
	if now.Enabled {
		rule.Enabled = false
	}
	added, err := r.api.AddFirewallRule(ctx, vmid, rule)
	if err != nil || step.to == 0 {
		return added, err
	}
	if len(added.Rules) != len(now.Rules)+1 || !sameRule(added.Rules[0].FirewallRule, rule) {
		return added, nil // the list changed meanwhile: compare again
	}
	return r.api.MoveFirewallRule(ctx, vmid, 0, step.to, digest(added))
}

func (m *instanceFirewallModel) options() platform.FirewallOptions {
	return platform.FirewallOptions{Enabled: m.Enabled.ValueBoolPointer(), PolicyIn: m.PolicyIn.ValueStringPointer(), PolicyOut: m.PolicyOut.ValueStringPointer()}
}

// save makes the firewall what the plan says.
func (r *instanceFirewallResource) save(ctx context.Context, plan *instanceFirewallModel, now *platform.InstanceFirewall, wanted []platform.FirewallRule, diags *diag.Diagnostics) {
	if err := r.apply(ctx, int(plan.VMID.ValueInt64()), now, plan.options(), wanted); err != nil {
		apiError(diags, "change the instance's firewall", err)
		return
	}
	if plan.Enabled.ValueBool() && now.SiteFirewallEnabled != nil && !*now.SiteFirewallEnabled {
		diags.AddWarning("The firewall is not applied",
			"The rules of the instance are in place, but the firewall of the whole site is switched off, so no instance's rules are applied. Ask the platform's operator.")
	}
}

func (r *instanceFirewallResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan instanceFirewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	wanted := plan.wantedRules(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	now, err := r.api.GetInstanceFirewall(ctx, int(plan.VMID.ValueInt64()))
	if err != nil {
		apiError(&resp.Diagnostics, "read the instance's firewall", err)
		return
	}
	if held := editableRules(now.Rules); len(held) > 0 && nextFirewallStep(now.Rules, wanted).kind != firewallDone {
		resp.Diagnostics.AddError("The instance has firewall rules already", fmt.Sprintf(
			"The firewall of the instance %d holds %d rules that are not the ones in the configuration, and creating this resource would remove them. Nothing was changed. "+
				"To take the firewall over, import it (terraform import <address of this resource> %d) and look at the plan, or delete the rules first.",
			plan.VMID.ValueInt64(), len(held), plan.VMID.ValueInt64()))
		return
	}
	// From here on the firewall is this resource's, also when a step fails.
	plan.ID = types.StringValue(strconv.FormatInt(plan.VMID.ValueInt64(), 10))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	r.save(ctx, &plan, now, wanted, &resp.Diagnostics)
}

func (r *instanceFirewallResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state instanceFirewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	firewall, err := r.api.GetInstanceFirewall(ctx, int(state.VMID.ValueInt64()))
	if isGone(err) { // the instance, and its firewall with it
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiError(&resp.Diagnostics, "read the instance's firewall", err)
		return
	}
	state.set(ctx, firewall, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *instanceFirewallResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan instanceFirewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	wanted := plan.wantedRules(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	now, err := r.api.GetInstanceFirewall(ctx, int(plan.VMID.ValueInt64()))
	if err != nil {
		apiError(&resp.Diagnostics, "read the instance's firewall", err)
		return
	}
	r.save(ctx, &plan, now, wanted, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *instanceFirewallResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state instanceFirewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vmid := int(state.VMID.ValueInt64())
	now, err := r.api.GetInstanceFirewall(ctx, vmid)
	if err == nil {
		off, in, out := false, platform.FirewallDrop, platform.FirewallAccept
		err = r.apply(ctx, vmid, now, platform.FirewallOptions{Enabled: &off, PolicyIn: &in, PolicyOut: &out}, nil)
	}
	if err != nil && !isGone(err) {
		apiError(&resp.Diagnostics, "turn the instance's firewall off and delete its rules", err)
	}
}

func (r *instanceFirewallResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	vmid, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import id", "Import an instance's firewall by the instance's numeric vmid.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vmid"), vmid)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

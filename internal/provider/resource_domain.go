// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/theorigamicorporation/rsodev-go/platform"
)

// errDomainsOff is a read that found nothing because domains of your own are
// switched off: the platform then answers with an empty list, which must not
// be taken for "the domain was removed".
var errDomainsOff = &platform.Error{
	Errors: []platform.GraphQLError{{
		Message:    "Custom domains are not enabled on this platform yet",
		Extensions: map[string]any{"code": platform.CodeNotConfigured},
	}},
}

// findDomain reads one registered domain; nil when the tenant does not have it.
func findDomain(ctx context.Context, api *platform.Client, name string) (*platform.Domain, error) {
	domains, err := api.ListDomains(ctx)
	if err != nil {
		return nil, err
	}
	for i := range domains {
		if domains[i].Domain == name {
			return &domains[i], nil
		}
	}
	available, err := api.DomainsAvailable(ctx)
	if err != nil {
		return nil, err
	}
	if !available {
		return nil, errDomainsOff
	}
	return nil, nil
}

// ---- rso_domain ---------------------------------------------------------------

type domainResource struct{ api *platform.Client }

type domainModel struct {
	ID             types.String `tfsdk:"id"`
	Domain         types.String `tfsdk:"domain"`
	Status         types.String `tfsdk:"status"`
	ChallengeName  types.String `tfsdk:"challenge_name"`
	ChallengeValue types.String `tfsdk:"challenge_value"`
}

func NewDomainResource() resource.Resource { return &domainResource{} }

func (r *domainResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain"
}

func (r *domainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A domain of your own, registered with the platform. Registering it only names the proof the platform asks for: " +
			"a TXT record `challenge_name` with the value `challenge_value`, created where the domain's DNS is hosted today. " +
			"`rso_domain_verification` then waits until the platform has seen that record. " +
			"A verified domain is what `rso_exposed_host` and `rso_dns_zone` need. Keep the TXT record: the platform looks for it again from time to time, " +
			"and a domain whose record stays away loses its verification and gets a new challenge.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The domain name."},
			"domain": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "The domain, e.g. `example.com` or `shop.example.com`, in lower case without a trailing dot. It covers every name below it. Changing it registers another domain.",
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`PENDING` until the TXT record has been seen, `VERIFIED`, or `LAPSED` when the record went away. Refer to `rso_domain_verification` to wait for `VERIFIED`.",
			},
			"challenge_name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Name of the TXT record that proves the domain, e.g. `_rso-challenge.example.com`.",
			},
			"challenge_value": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Value of the TXT record. It changes when the domain lapses.",
			},
		},
	}
}

func (r *domainResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *domainResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg domainModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	checkHostName(&resp.Diagnostics, "domain", cfg.Domain)
}

func (m *domainModel) set(a *platform.Domain) {
	m.ID = types.StringValue(a.Domain)
	m.Domain = types.StringValue(a.Domain)
	m.Status = types.StringValue(a.Status)
	m.ChallengeName = types.StringValue(a.ChallengeName)
	m.ChallengeValue = types.StringValue(a.ChallengeValue)
}

func (r *domainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan domainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	registered, err := r.api.RegisterDomain(ctx, plan.Domain.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "register the domain", err)
		return
	}
	plan.set(registered)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *domainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state domainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	domain, err := findDomain(ctx, r.api, state.ID.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the domain", err)
		return
	}
	if domain == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(domain)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is never called: the one argument replaces the resource.
func (r *domainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan domainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *domainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state domainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.RemoveDomain(ctx, state.ID.ValueString())
	if err != nil && !platform.IsNotFound(err) {
		apiError(&resp.Diagnostics, "remove the domain", err)
	}
}

func (r *domainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---- rso_domain_verification --------------------------------------------------

// domainPollInterval is the pause between two looks for the TXT record. The
// platform allows a tenant ten a minute.
var domainPollInterval = 15 * time.Second

// Codes the platform answers a check with that mean "ask again".
const (
	codeRateLimited   = "RATE_LIMITED"
	codeUpstreamError = "UPSTREAM_ERROR"
)

const defaultVerificationTimeout = "10m"

type domainVerificationResource struct{ api *platform.Client }

type domainVerificationModel struct {
	ID         types.String `tfsdk:"id"`
	Domain     types.String `tfsdk:"domain"`
	Timeout    types.String `tfsdk:"timeout"`
	Status     types.String `tfsdk:"status"`
	VerifiedAt types.String `tfsdk:"verified_at"`
}

func NewDomainVerificationResource() resource.Resource { return &domainVerificationResource{} }

func (r *domainVerificationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain_verification"
}

func (r *domainVerificationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Waits until the platform has verified an `rso_domain`: it asks the platform to look for the domain's TXT record in public DNS, " +
			"again and again until the record is seen or `timeout` passes. It is a resource of its own because the TXT record needs the challenge of `rso_domain`, " +
			"and the verification needs the TXT record: with the record created in the same configuration (by the provider of the DNS service the domain uses) and named in `depends_on`, " +
			"one `apply` registers the domain, publishes the record and verifies. Everything that needs a verified domain should take the domain from this resource's `domain`. " +
			"Destroying it changes nothing on the platform; a verification that was lost (the record went away) is noticed at the next plan and done again.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The domain name."},
			"domain": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "The registered domain: `rso_domain.<name>.domain`. Changing it verifies another domain.",
			},
			"timeout": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString(defaultVerificationTimeout),
				MarkdownDescription: "How long to wait for the TXT record to be seen, as a duration such as `90s`, `10m` or `1h`. Default `10m`. " +
					"A record that was just created can take a few minutes to reach public resolvers.",
			},
			"status":      schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`VERIFIED`."},
			"verified_at": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "When the platform verified the domain."},
		},
	}
}

func (r *domainVerificationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.api = apiClient(req.ProviderData, &resp.Diagnostics)
}

func (r *domainVerificationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg domainVerificationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if cfg.Timeout.IsNull() || cfg.Timeout.IsUnknown() {
		return
	}
	if d, err := time.ParseDuration(cfg.Timeout.ValueString()); err != nil || d <= 0 {
		resp.Diagnostics.AddAttributeError(path.Root("timeout"), "Invalid timeout",
			fmt.Sprintf("%q is not a duration. Write it like 90s, 10m or 1h.", cfg.Timeout.ValueString()))
	}
}

func (m *domainVerificationModel) set(a *platform.Domain) {
	m.ID = types.StringValue(a.Domain)
	m.Domain = types.StringValue(a.Domain)
	m.Status = types.StringValue(a.Status)
	m.VerifiedAt = types.StringPointerValue(a.VerifiedAt)
}

// verificationTimeoutError is a wait that ended without the record being seen.
type verificationTimeoutError struct {
	domain  *platform.Domain
	timeout time.Duration
	last    error
}

func (e *verificationTimeoutError) Error() string {
	return fmt.Sprintf("the TXT record %s with the value %q was not seen in public DNS within %s (last answer: %s)",
		e.domain.ChallengeName, e.domain.ChallengeValue, e.timeout, e.last)
}

// waitVerified asks the platform to look for the TXT record until it is seen.
func waitVerified(ctx context.Context, api *platform.Client, domain *platform.Domain, timeout time.Duration) (*platform.Domain, error) {
	deadline := time.Now().Add(timeout)
	for {
		verified, err := api.VerifyDomain(ctx, domain.Domain)
		if err == nil {
			return verified, nil
		}
		again := platform.HasCode(err, platform.CodeVerificationFailed) || platform.HasCode(err, codeRateLimited) || platform.HasCode(err, codeUpstreamError)
		if !again {
			return nil, err
		}
		if time.Now().Add(domainPollInterval).After(deadline) {
			return nil, &verificationTimeoutError{domain: domain, timeout: timeout, last: err}
		}
		if err := sleep(ctx, domainPollInterval); err != nil {
			return nil, err
		}
	}
}

func (r *domainVerificationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan domainVerificationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, err := time.ParseDuration(plan.Timeout.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("timeout"), "Invalid timeout", err.Error())
		return
	}
	name := plan.Domain.ValueString()
	domain, err := findDomain(ctx, r.api, name)
	if err != nil {
		apiError(&resp.Diagnostics, "read the domain", err)
		return
	}
	if domain == nil {
		resp.Diagnostics.AddAttributeError(path.Root("domain"), "Domain not registered",
			fmt.Sprintf("The tenant has no domain %s. Register it with rso_domain and refer to that resource's domain here.", name))
		return
	}
	if domain.Status != platform.DomainVerified {
		verified, err := waitVerified(ctx, r.api, domain, timeout)
		var late *verificationTimeoutError
		switch {
		case errors.As(err, &late):
			resp.Diagnostics.AddError("Domain not verified yet", fmt.Sprintf(
				"Could not verify the domain %s: %s.\n\n"+
					"Check that the record exists where the domain's DNS is hosted (rso_domain's challenge_name and challenge_value), "+
					"that this resource depends on it, and apply again: a record that was looked for before it existed can stay unseen until resolvers forget the miss. "+
					"Raise timeout if the DNS service is slow to publish.", name, err))
			return
		case err != nil:
			apiError(&resp.Diagnostics, "verify the domain", err)
			return
		}
		domain = verified
	}
	plan.set(domain)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read drops a verification the platform no longer holds, so that the next
// apply verifies again (after the TXT record follows a new challenge).
func (r *domainVerificationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state domainVerificationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	domain, err := findDomain(ctx, r.api, state.ID.ValueString())
	if err != nil {
		apiError(&resp.Diagnostics, "read the domain", err)
		return
	}
	if domain == nil || domain.Status != platform.DomainVerified {
		resp.State.RemoveResource(ctx)
		return
	}
	if state.Timeout.IsNull() || state.Timeout.IsUnknown() {
		state.Timeout = types.StringValue(defaultVerificationTimeout) // after import
	}
	state.set(domain)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update only takes a new timeout into the state; it is used when verifying.
func (r *domainVerificationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state domainVerificationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.Timeout = plan.Timeout
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete only forgets the verification: the domain stays verified until its
// rso_domain is removed or its TXT record goes away.
func (r *domainVerificationResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *domainVerificationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

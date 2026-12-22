package application

import (
	"context"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	cc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/customercredit"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/insurance"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Export credit insurance (WBS S8-01; api/creditinsurance.go; the rules are domain package insurance's): the policy, the
// insurer's limit for a buyer under it, and a credit limit that rests on one. What a command names of POL (R33), PTY (R43)
// and EVD (R75) it reads before STL's transaction. In it, own roots are locked in one order: the customer's credit, the
// policy, the buyer limit; CreditInsuranceGuard v1 takes the last two in the same order in FUL's transaction.

// change runs a command on an object that is recorded already. Before the transaction it reads the evidence (EVD); in it,
// load locks the object, one the caller does not see or at another version than the command expects is refused (stands says
// both), and apply changes it.
type change[T any] struct {
	s        Service
	path     string // the member that names the object
	version  int64  // the version the command expects
	evidence []string
	reason   string
	load     func(ctx context.Context, exec bentopg.Executor) (*T, error)
	stands   func(d authorization.Decision, x *T) (seen bool, version int64)
	apply    func(ctx context.Context, exec bentopg.Executor, x *T, by fr.Act) (action.Outcome, error)

	sources map[string]bool
	object  *T
}

func (h *change[T]) Prepare(ctx context.Context) (err error) {
	h.sources, err = h.s.resolveEvidence(ctx, h.evidence)
	return err
}

func (h *change[T]) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.object, err = h.load(ctx, exec)
	return err
}

func (h *change[T]) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	seen, version := false, int64(0)
	if h.object != nil {
		seen, version = h.stands(d, h.object)
	}
	switch {
	case !seen:
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, h.path, "")
	case version != h.version:
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	if err := evidenceFound(h.sources, h.evidence, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	return h.apply(ctx, exec, h.object, fundAct(d, kernel.Instant(h.s.Clock.Now()), h.reason))
}

// party returns what PTY says of party id, nil when id is "" or PTY shows no such party.
func (s Service) party(ctx context.Context, id string) (*ptyapi.PartyRef, error) {
	if id == "" {
		return nil, nil
	}
	found, err := s.Upstream.Parties.ResolveParties(ctx, ptyapi.Resolve{PartyIDs: []string{id}})
	if p, ok := found.Parties[id]; ok && err == nil {
		return &p, nil
	}
	return nil, err
}

// companyZone returns the time zone of the company's profile in force now (POL's ConfigAt v1, R33), which says what
// calendar day an instant is; a company without one is refused at path.
func (s Service) companyZone(ctx context.Context, path string) (*time.Location, error) {
	p, err := identity.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Upstream.Configs.ConfigAt(ctx, polapi.ConfigAtQuery{Kind: polapi.KindCompanyProfile, ConfigID: string(p.Scope.Company),
		At: s.Clock.Now()})
	if err != nil {
		return nil, err
	}
	if r.Code != "" || r.Data.CompanyProfile == nil {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "POL has no company profile in force, whose time zone says what day it is")
	}
	return time.LoadLocation(r.Data.CompanyProfile.TimeZone)
}

// insuranceTerms is when the terms of a command are valid and apply; its Validate accepted them.
func insuranceTerms(from, until, effective string) insurance.Period {
	var p insurance.Period
	p.ValidFrom, _ = kernel.ParseTimestamp(from)
	p.ValidUntil, _ = kernel.ParseTimestamp(until)
	if effective != "" {
		p.From, _ = kernel.ParseTimestamp(effective)
	}
	return p
}

func policyOutcome(p *insurance.Policy, status, event string, fields map[string]any) action.Outcome {
	version := p.Entries.Version()
	fields["policy_id"], fields["policy_version"] = p.ID, version
	return action.Outcome{ObjectID: p.ID, RowVersion: version, Status: status, Events: []action.Event{{Type: event,
		AggregateType: "CreditInsurancePolicy", AggregateID: p.ID, AggregateVersion: version, Fields: fields}}}
}

func buyerLimitOutcome(l *insurance.BuyerLimit, status, event string, fields map[string]any) action.Outcome {
	version := l.Entries.Version()
	fields["insured_limit_id"], fields["limit_version"], fields["policy_id"], fields["party_id"] = l.ID, version, l.PolicyID, l.PartyID
	return action.Outcome{ObjectID: l.ID, RowVersion: version, Status: status, Events: []action.Event{{Type: event,
		AggregateType: "InsuredBuyerLimit", AggregateID: l.ID, AggregateVersion: version, Fields: fields}}}
}

// recordPolicy runs credit_insurance.record_policy.
type recordPolicy struct {
	s        Service
	cmd      api.RecordInsurancePolicy
	insurer  *ptyapi.PartyRef
	sources  map[string]bool
	currency polapi.ResolvedConfig
	policy   *insurance.Policy
}

func (h *recordPolicy) Prepare(ctx context.Context) (err error) {
	if h.insurer, err = h.s.party(ctx, h.cmd.Insurer.PartyID); err != nil {
		return err
	}
	if h.sources, err = h.s.resolveEvidence(ctx, h.cmd.EvidenceIDs); err != nil {
		return err
	}
	configs, err := h.s.resolveConfigs(ctx, h.s.Clock.Now(), map[string]polapi.ConfigRef{"/args/currency": polRef(h.cmd.Currency)})
	h.currency = configs["/args/currency"]
	return err
}

func (h *recordPolicy) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.policy, err = postgres.LoadPolicy(ctx, exec, scope(ctx), h.cmd.PolicyID, postgres.ForUpdate)
	return err
}

func (h *recordPolicy) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, c, now := scope(ctx), h.cmd, kernel.Instant(h.s.Clock.Now())
	switch {
	case h.policy == nil && c.ExpectedVersion > 0:
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/policy_id", "")
	case h.policy != nil && h.policy.Entries.Version() != c.ExpectedVersion:
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	case c.Insurer.PartyID != "" && (h.insurer == nil || h.insurer.Status != ptyapi.StatusConfirmed):
		return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/insurer/party_id", "PTY shows no such confirmed party")
	}
	if err := evidenceFound(h.sources, c.EvidenceIDs, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	currency, err := currencyOf(h.currency, "/args/currency")
	if err != nil {
		return action.Outcome{}, err
	}
	if err = guardConfig(ctx, exec, polRef(c.Currency), h.currency.ContentHash, now, "/args/currency"); err != nil {
		return action.Outcome{}, err
	}
	p := &insurance.Policy{ID: c.PolicyID, Number: c.PolicyNumber, InsurerPartyID: c.Insurer.PartyID, InsurerName: c.Insurer.Name, Currency: currency,
		CurrencyRevision: c.Currency.Revision}
	if h.policy != nil {
		if err = h.policy.Same(p); err != nil {
			return action.Outcome{}, err
		}
		p = h.policy
	} else if other, err := postgres.PolicyByNumber(ctx, exec, sc, c.PolicyNumber); err != nil {
		return action.Outcome{}, err
	} else if other != "" {
		return action.Outcome{}, api.Reject(api.CodeBusinessKeyConflict, "/args/policy_number", "Policy "+other+" has this number")
	}
	terms := insurance.PolicyTerms{DeclareWithin: *c.DeclareWithinDays, ReportWithin: *c.ReportWithinDays}
	terms.Commercial, _ = kernel.ParseDecimal(c.CommercialPercent, api.PercentFormat)
	terms.Political, _ = kernel.ParseDecimal(c.PoliticalPercent, api.PercentFormat)
	if terms.MaximumLiability, err = amountIn(currency, c.MaximumLiability, "/args/maximum_liability"); err != nil {
		return action.Outcome{}, err
	}
	if err = p.Record(terms, insuranceTerms(c.ValidFrom, c.ValidUntil, c.EffectiveFrom), c.EvidenceIDs, fundAct(d, now, c.Reason)); err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.SavePolicy(ctx, exec, sc, p); err != nil {
		return action.Outcome{}, err
	}
	return policyOutcome(p, api.InsuranceRecorded, api.EventInsurancePolicyRecorded, map[string]any{
		"effective_from": kernel.FormatTimestamp(p.Entries.Last().From)}), nil
}

// RecordInsurancePolicy records terms of a policy (credit_insurance.record_policy). Human only.
func (s Service) RecordInsurancePolicy(ctx context.Context, cmd api.RecordInsurancePolicy) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandRecordInsurancePolicy, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.PolicyID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), &recordPolicy{s: s, cmd: cmd})
}

// EndInsurancePolicy records the insurer's end of a policy (credit_insurance.end_policy). Human only.
func (s Service) EndInsurancePolicy(ctx context.Context, cmd api.EndInsurancePolicy) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandEndInsurancePolicy, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.PolicyID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), &change[insurance.Policy]{s: s, path: "/args/policy_id", version: cmd.ExpectedVersion,
		evidence: cmd.EvidenceIDs, reason: cmd.Reason,
		load: func(ctx context.Context, exec bentopg.Executor) (*insurance.Policy, error) {
			return postgres.LoadPolicy(ctx, exec, scope(ctx), cmd.PolicyID, postgres.ForUpdate)
		},
		stands: func(_ authorization.Decision, p *insurance.Policy) (bool, int64) { return true, p.Entries.Version() },
		apply: func(ctx context.Context, exec bentopg.Executor, p *insurance.Policy, by fr.Act) (action.Outcome, error) {
			from, _ := kernel.ParseTimestamp(cmd.EndedFrom)
			if err := p.End(from, cmd.EvidenceIDs, by); err != nil {
				return action.Outcome{}, err
			}
			return policyOutcome(p, api.InsuranceEnded, api.EventInsurancePolicyEnded, map[string]any{"ended_from": kernel.FormatTimestamp(from)}),
				postgres.SavePolicy(ctx, exec, scope(ctx), p)
		}})
}

// recordBuyerLimit runs credit_insurance.record_buyer_limit. It locks the policy FOR UPDATE, so that two limits of one
// customer cannot both take a payment mode.
type recordBuyerLimit struct {
	s        Service
	cmd      api.RecordBuyerLimit
	customer *ptyapi.PartyRef
	sources  map[string]bool
	currency polapi.ResolvedConfig
	policy   *insurance.Policy
	limit    *insurance.BuyerLimit
}

func (h *recordBuyerLimit) Prepare(ctx context.Context) (err error) {
	if h.customer, err = h.s.party(ctx, h.cmd.PartyID); err != nil {
		return err
	}
	if h.sources, err = h.s.resolveEvidence(ctx, h.cmd.EvidenceIDs); err != nil {
		return err
	}
	configs, err := h.s.resolveConfigs(ctx, h.s.Clock.Now(), map[string]polapi.ConfigRef{"/args/currency": polRef(h.cmd.Currency)})
	h.currency = configs["/args/currency"]
	return err
}

func (h *recordBuyerLimit) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	if h.policy, err = postgres.LoadPolicy(ctx, exec, scope(ctx), h.cmd.PolicyID, postgres.ForUpdate); err != nil {
		return err
	}
	h.limit, err = postgres.LoadBuyerLimit(ctx, exec, scope(ctx), h.cmd.InsuredLimitID, postgres.ForUpdate)
	return err
}

func (h *recordBuyerLimit) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, c, now := scope(ctx), h.cmd, kernel.Instant(h.s.Clock.Now())
	switch {
	case h.limit == nil && c.ExpectedVersion > 0:
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/insured_limit_id", "")
	case h.limit != nil && h.limit.Entries.Version() != c.ExpectedVersion:
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	case h.policy == nil:
		return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/policy_id", "STL has no such credit insurance policy")
	case h.customer == nil || h.customer.Status != ptyapi.StatusConfirmed || !slices.Contains(h.customer.Roles, ptyapi.RoleCustomer):
		return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/party_id", "PTY shows no such confirmed customer")
	}
	if err := evidenceFound(h.sources, c.EvidenceIDs, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	currency, err := currencyOf(h.currency, "/args/currency")
	if err != nil {
		return action.Outcome{}, err
	}
	if err = guardConfig(ctx, exec, polRef(c.Currency), h.currency.ContentHash, now, "/args/currency"); err != nil {
		return action.Outcome{}, err
	}
	l := &insurance.BuyerLimit{ID: c.InsuredLimitID, PolicyID: c.PolicyID, PartyID: c.PartyID, Currency: currency,
		CurrencyRevision: c.Currency.Revision, OwnerActor: d.Actor.ID, OwnerTeam: d.Team}
	if h.limit != nil {
		if err = h.limit.Same(l); err != nil {
			return action.Outcome{}, err
		}
		l = h.limit
	}
	others, err := postgres.BuyerLimitsOf(ctx, exec, sc, c.PolicyID, c.PartyID)
	if err != nil {
		return action.Outcome{}, err
	}
	others = slices.DeleteFunc(others, func(o insurance.BuyerLimit) bool { return o.ID == l.ID || o.Currency != l.Currency })
	terms := insurance.LimitTerms{MaxTermDays: *c.MaxTermDays, PaymentModes: c.PaymentModes, ApprovalNumber: c.ApprovalNumber, Conditions: c.Conditions}
	if terms.Approved, err = amountIn(currency, c.ApprovedAmount, "/args/approved_amount"); err != nil {
		return action.Outcome{}, err
	}
	if err = l.Record(h.policy, others, terms, insuranceTerms(c.ValidFrom, c.ValidUntil, c.EffectiveFrom), c.EvidenceIDs,
		fundAct(d, now, c.Reason)); err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.SaveBuyerLimit(ctx, exec, sc, l); err != nil {
		return action.Outcome{}, err
	}
	return buyerLimitOutcome(l, api.InsuranceRecorded, api.EventBuyerLimitRecorded, map[string]any{
		"effective_from": kernel.FormatTimestamp(l.Entries.Last().From)}), nil
}

// RecordBuyerLimit records terms of an insured buyer limit (credit_insurance.record_buyer_limit). Human only.
func (s Service) RecordBuyerLimit(ctx context.Context, cmd api.RecordBuyerLimit) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandRecordBuyerLimit, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.InsuredLimitID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), &recordBuyerLimit{s: s, cmd: cmd})
}

// EndBuyerLimit records the insurer's end of a buyer limit (credit_insurance.end_buyer_limit). Human only.
func (s Service) EndBuyerLimit(ctx context.Context, cmd api.EndBuyerLimit) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandEndBuyerLimit, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.InsuredLimitID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), &change[insurance.BuyerLimit]{s: s, path: "/args/insured_limit_id", version: cmd.ExpectedVersion,
		evidence: cmd.EvidenceIDs, reason: cmd.Reason,
		load: func(ctx context.Context, exec bentopg.Executor) (*insurance.BuyerLimit, error) {
			return postgres.LoadBuyerLimit(ctx, exec, scope(ctx), cmd.InsuredLimitID, postgres.ForUpdate)
		},
		stands: func(_ authorization.Decision, l *insurance.BuyerLimit) (bool, int64) {
			return true, l.Entries.Version()
		},
		apply: func(ctx context.Context, exec bentopg.Executor, l *insurance.BuyerLimit, by fr.Act) (action.Outcome, error) {
			from, _ := kernel.ParseTimestamp(cmd.EndedFrom)
			if err := l.End(from, cmd.EvidenceIDs, by); err != nil {
				return action.Outcome{}, err
			}
			return buyerLimitOutcome(l, api.InsuranceEnded, api.EventBuyerLimitEnded, map[string]any{"ended_from": kernel.FormatTimestamp(from)}),
				postgres.SaveBuyerLimit(ctx, exec, scope(ctx), l)
		}})
}

// restsOnInsured checks at now that limit request r may rest on the insured buyer limit it names, if it names one
// (STL-INV-024). It locks the policy and the buyer limit FOR SHARE: what they say when r is decided stands until then.
func restsOnInsured(ctx context.Context, exec bentopg.Executor, r *cc.LimitRequest, now time.Time, at insurance.Paths) error {
	id := r.InsuredLimitID()
	if id == "" {
		return nil
	}
	p, l, err := postgres.LoadInsured(ctx, exec, scope(ctx), id, postgres.ForShare)
	if err != nil {
		return err
	}
	if l == nil {
		return kernel.Reject(kernel.CodeReferenceInvalid, at.Limit, "STL has no such insured buyer limit")
	}
	return insurance.Rests(p, l, insurance.CreditLimit{PartyID: r.PartyID, Amount: r.Sinosure.Amount, ValidFrom: r.ValidFrom, ValidUntil: r.ValidUntil},
		now, at)
}

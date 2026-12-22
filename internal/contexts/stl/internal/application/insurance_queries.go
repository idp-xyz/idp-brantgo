package application

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/insurance"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of export credit insurance (api/creditinsurance.go). Policies and buyer limits are shown to every reader of
// the company, as customer_credit.get shows its limit versions; a declaration, and the shipments under a buyer limit, by
// the limit's owner. States are those at the instant the answer names.

func policyTermsView(e *insurance.Entry[insurance.PolicyTerms]) api.InsurancePolicyTermsView {
	x := e.Terms
	return api.InsurancePolicyTermsView{ValidFrom: e.ValidFrom, ValidUntil: e.Until, CommercialPercent: x.Commercial.String(),
		PoliticalPercent: x.Political.String(), MaximumLiabilityMinor: x.MaximumLiability.MinorString(), DeclareWithinDays: x.DeclareWithin,
		ReportWithinDays: x.ReportWithin}
}

func limitTermsView(e *insurance.Entry[insurance.LimitTerms]) api.BuyerLimitTermsView {
	x := e.Terms
	return api.BuyerLimitTermsView{ValidFrom: e.ValidFrom, ValidUntil: e.Until, ApprovedMinor: x.Approved.MinorString(), MaxTermDays: x.MaxTermDays,
		PaymentModes: x.PaymentModes, ApprovalNumber: x.ApprovalNumber, Conditions: x.Conditions}
}

// endedFrom is from when the insurer ended what stands ended at now.
func endedFrom[T any](es insurance.Entries[T], now time.Time) time.Time {
	if e := es.At(now); e != nil && e.Terms == nil {
		return e.From
	}
	return time.Time{}
}

func policySummary(p *insurance.Policy, now time.Time) api.InsurancePolicySummary {
	return api.InsurancePolicySummary{PolicyID: p.ID, RowVersion: p.Entries.Version(), PolicyNumber: p.Number, InsurerPartyID: p.InsurerPartyID,
		InsurerName: p.InsurerName, Currency: p.Currency.Code(), MinorUnits: p.Currency.MinorUnits(), State: p.Entries.State(now),
		EndedFrom: endedFrom(p.Entries, now), Terms: policyTermsView(p.Entries.Shown(now)), UpdatedAt: p.Entries.Last().By.At}
}

func limitSummary(l *insurance.BuyerLimit, p *insurance.Policy, now time.Time) api.BuyerLimitSummary {
	return api.BuyerLimitSummary{InsuredLimitID: l.ID, RowVersion: l.Entries.Version(), PolicyID: l.PolicyID, PolicyNumber: p.Number, PartyID: l.PartyID,
		Currency: l.Currency.Code(), MinorUnits: l.Currency.MinorUnits(), State: l.Entries.State(now), EndedFrom: endedFrom(l.Entries, now),
		Terms: limitTermsView(l.Entries.Shown(now)), UpdatedAt: l.Entries.Last().By.At}
}

// limitStanding is buyer limit l under policy p at now with what is open under it.
func limitStanding(ctx context.Context, exec bentopg.Executor, l *insurance.BuyerLimit, p *insurance.Policy, now time.Time) (api.BuyerLimitStandingView, error) {
	open, err := postgres.InsuredOpen(ctx, exec, scope(ctx), l)
	if err != nil {
		return api.BuyerLimitStandingView{}, err
	}
	v := api.BuyerLimitStandingView{BuyerLimitSummary: limitSummary(l, p, now), PolicyState: p.Entries.State(now), OpenMinor: open.MinorString()}
	if v.State == insurance.StateInForce && v.PolicyState == insurance.StateInForce {
		left, err := l.Entries.At(now).Terms.Approved.Sub(open)
		if err != nil {
			return api.BuyerLimitStandingView{}, err
		}
		if left.Sign() < 0 {
			left = zeroIn(l.Currency)
		}
		v.RemainingMinor = left.MinorString()
	}
	return v, nil
}

// insuredLimit is the insured buyer limit id a credit limit rests on, nil for none.
func insuredLimit(ctx context.Context, exec bentopg.Executor, id string, now time.Time) (*api.BuyerLimitStandingView, error) {
	if id == "" {
		return nil, nil
	}
	p, l, err := postgres.LoadInsured(ctx, exec, scope(ctx), id, postgres.NoLock)
	if err != nil {
		return nil, err
	}
	v, err := limitStanding(ctx, exec, l, p, now)
	return &v, err
}

// ListInsurancePolicies returns a page of the policies (credit_insurance_policy.list).
func (s Service) ListInsurancePolicies(ctx context.Context, q api.InsurancePolicyListQuery) (api.InsurancePolicyPage, error) {
	now := kernel.Instant(s.Clock.Now())
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListInsurancePolicies, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.InsurancePolicySummary, error) {
			list, err := postgres.ListPolicies(ctx, exec, scope(ctx), q, now, sight)
			out := make([]api.InsurancePolicySummary, len(list))
			for i := range list {
				out[i] = policySummary(&list[i], now)
			}
			return out, err
		}, func(p api.InsurancePolicySummary) kernel.ListCursor {
			return kernel.ListCursor{At: p.UpdatedAt, ID: p.PolicyID}
		})
	return api.InsurancePolicyPage{Policies: rows, CheckedAt: now, Next: next}, err
}

// GetInsurancePolicy returns a policy (credit_insurance_policy.get).
func (s Service) GetInsurancePolicy(ctx context.Context, id string) (api.InsurancePolicyView, error) {
	var v api.InsurancePolicyView
	err := s.read(ctx, api.CommandGetInsurancePolicy, id, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		p, err := postgres.LoadPolicy(ctx, exec, sc, id, postgres.NoLock)
		if err != nil {
			return err
		}
		if p == nil {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v = api.InsurancePolicyView{InsurancePolicySummary: policySummary(p, now), BuyerLimits: []api.BuyerLimitSummary{}, CheckedAt: now}
		for i := range p.Entries {
			e := &p.Entries[i]
			x := api.InsurancePolicyVersionView{Version: e.Version, EffectiveFrom: e.From, Reason: e.By.Reason, EvidenceIDs: e.EvidenceIDs,
				RecordedBy: e.By.By, RecordedAt: e.By.At}
			if e.Terms != nil {
				terms := policyTermsView(e)
				x.Terms = &terms
			}
			v.Versions = append(v.Versions, x)
		}
		limits, err := postgres.BuyerLimitsOf(ctx, exec, sc, id, "")
		for i := range limits {
			v.BuyerLimits = append(v.BuyerLimits, limitSummary(&limits[i], p, now))
		}
		return err
	})
	return v, err
}

// ListBuyerLimits returns a page of the insured buyer limits (insured_buyer_limit.list).
func (s Service) ListBuyerLimits(ctx context.Context, q api.BuyerLimitListQuery) (api.BuyerLimitPage, error) {
	now := kernel.Instant(s.Clock.Now())
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListBuyerLimits, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.BuyerLimitSummary, error) {
			list, err := postgres.ListBuyerLimits(ctx, exec, scope(ctx), q, now, sight)
			if err != nil {
				return nil, err
			}
			ids := make([]string, len(list))
			for i, l := range list {
				ids[i] = l.PolicyID
			}
			policies, err := postgres.LoadPolicies(ctx, exec, scope(ctx), ids)
			if err != nil {
				return nil, err
			}
			out := make([]api.BuyerLimitSummary, len(list))
			for i := range list {
				out[i] = limitSummary(&list[i], policies[list[i].PolicyID], now)
			}
			return out, nil
		}, func(l api.BuyerLimitSummary) kernel.ListCursor {
			return kernel.ListCursor{At: l.UpdatedAt, ID: l.InsuredLimitID}
		})
	return api.BuyerLimitPage{BuyerLimits: rows, CheckedAt: now, Next: next}, err
}

// GetBuyerLimit returns an insured buyer limit (insured_buyer_limit.get).
func (s Service) GetBuyerLimit(ctx context.Context, id string) (api.BuyerLimitView, error) {
	var v api.BuyerLimitView
	err := s.read(ctx, api.CommandGetBuyerLimit, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		p, l, err := postgres.LoadInsured(ctx, exec, sc, id, postgres.NoLock)
		if err != nil {
			return err
		}
		if l == nil {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v = api.BuyerLimitView{CreditLimits: []api.LimitVersionView{}, CheckedAt: now}
		if v.BuyerLimitStandingView, err = limitStanding(ctx, exec, l, p, now); err != nil {
			return err
		}
		for i := range l.Entries {
			e := &l.Entries[i]
			x := api.BuyerLimitVersionView{Version: e.Version, EffectiveFrom: e.From, Reason: e.By.Reason, EvidenceIDs: e.EvidenceIDs, RecordedBy: e.By.By,
				RecordedAt: e.By.At}
			if e.Terms != nil {
				terms := limitTermsView(e)
				x.Terms = &terms
			}
			v.Versions = append(v.Versions, x)
		}
		versions, err := postgres.LoadVersions(ctx, exec, sc, l.PartyID)
		if err != nil {
			return err
		}
		for i := range versions {
			if versions[i].InsuredLimitID == id {
				v.CreditLimits = append(v.CreditLimits, versionView(&versions[i], now))
			}
		}
		if !d.Sees(l.OwnerActor, l.OwnerTeam) {
			return nil
		}
		shipments, err := postgres.InsuredShipments(ctx, exec, sc, id, "")
		v.Shipments = []api.InsuredShipmentView{}
		for _, x := range shipments {
			v.Shipments = append(v.Shipments, api.InsuredShipmentView{ShipmentID: x.ID, OrderID: x.OrderID, OrderRevision: x.OrderRevision,
				LimitVersion: x.LimitVersion, ShippedAt: x.ShippedAt, Currency: x.OnCredit.Currency().Code(), MinorUnits: x.OnCredit.Currency().MinorUnits(),
				OnCreditMinor: x.OnCredit.MinorString(), OpenMinor: x.Open.MinorString(), LimitOpenMinor: x.LimitOpen.MinorString()})
		}
		return err
	})
	return v, err
}

func declarationSummary(x *insurance.Declaration, policyNumber string, now time.Time) api.DeclarationSummary {
	s := x.Shipment
	v := api.DeclarationSummary{ShipmentID: s.ID, RowVersion: x.Version, State: x.State(now), OrderID: s.OrderID, PartyID: s.PartyID,
		InsuredLimitID: s.LimitID, PolicyID: s.PolicyID, PolicyNumber: policyNumber, Currency: s.OnCredit.Currency().Code(),
		MinorUnits: s.OnCredit.Currency().MinorUnits(), OnCreditMinor: s.OnCredit.MinorString(), ShippedOn: api.FormatDate(x.ShippedOn),
		DeclareBy: api.FormatDate(x.DeclareBy), UpdatedAt: x.Changed()}
	if n := len(x.Entries); n > 0 {
		e := x.Entries[n-1]
		v.DeclaredOn, v.DeclarationNumber, v.DeclaredMinor = api.FormatDate(e.On), e.Number, e.Amount.MinorString()
	}
	return v
}

// ListDeclarations returns a page of the declarations the caller sees (insurance_declaration.list).
func (s Service) ListDeclarations(ctx context.Context, q api.DeclarationListQuery) (api.DeclarationPage, error) {
	now := kernel.Instant(s.Clock.Now())
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListDeclarations, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.DeclarationSummary, error) {
			list, err := postgres.ListDeclarations(ctx, exec, scope(ctx), q, now, sight)
			if err != nil {
				return nil, err
			}
			ids := make([]string, len(list))
			for i, x := range list {
				ids[i] = x.Shipment.PolicyID
			}
			policies, err := postgres.LoadPolicies(ctx, exec, scope(ctx), ids)
			if err != nil {
				return nil, err
			}
			out := make([]api.DeclarationSummary, len(list))
			for i := range list {
				out[i] = declarationSummary(&list[i], policies[list[i].Shipment.PolicyID].Number, now)
			}
			return out, nil
		}, func(x api.DeclarationSummary) kernel.ListCursor {
			return kernel.ListCursor{At: x.UpdatedAt, ID: x.ShipmentID}
		})
	return api.DeclarationPage{Declarations: rows, CheckedAt: now, Next: next}, err
}

// GetDeclaration returns the declaration of a shipment (insurance_declaration.get).
func (s Service) GetDeclaration(ctx context.Context, shipmentID string) (api.DeclarationView, error) {
	var v api.DeclarationView
	err := s.read(ctx, api.CommandGetDeclaration, shipmentID, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		x, err := postgres.LoadDeclaration(ctx, exec, sc, shipmentID, false)
		if err != nil {
			return err
		}
		if x == nil || !d.Sees(x.OwnerActor, x.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		sh := x.Shipment
		p, err := postgres.LoadPolicy(ctx, exec, sc, sh.PolicyID, postgres.NoLock)
		if err != nil {
			return err
		}
		open, err := postgres.InsuredShipments(ctx, exec, sc, sh.LimitID, sh.ID)
		if err != nil {
			return err
		}
		v = api.DeclarationView{DeclarationSummary: declarationSummary(x, p.Number, now), OrderRevision: sh.OrderRevision, LimitVersion: sh.LimitVersion,
			PolicyVersion: sh.PolicyVersion, ShippedAt: sh.ShippedAt, TimeZone: x.Zone.String(), OpenedAt: x.Opened.At,
			Versions: []api.DeclarationVersionView{}, OpenMinor: open[0].Open.MinorString(), Overdue: []api.OverdueInstallmentView{}, CheckedAt: now}
		for _, e := range x.Entries {
			v.Versions = append(v.Versions, api.DeclarationVersionView{Version: e.Version, DeclaredOn: api.FormatDate(e.On), DeclarationNumber: e.Number,
				AmountMinor: e.Amount.MinorString(), Reason: e.By.Reason, EvidenceIDs: e.EvidenceIDs, RecordedBy: e.By.By, RecordedAt: e.By.At})
		}
		if a := x.Dismissed; a != nil {
			v.DismissedBy, v.DismissedAt, v.DismissReason, v.DismissEvidenceIDs = &a.By, a.At, a.Reason, x.DismissEvidence
		}
		overdue, err := postgres.OverdueOnCredit(ctx, exec, sc, sh.ID, now)
		terms := p.Entries.Of(sh.PolicyVersion).Terms
		for _, o := range overdue {
			v.Overdue = append(v.Overdue, api.OverdueInstallmentView{StatementID: o.StatementID, StageID: o.StageID, DueAt: o.DueAt, AmountMinor: o.Amount,
				OpenMinor: o.Open, ReportBy: api.FormatDate(terms.ReportBy(o.DueAt, x.Zone))})
		}
		return err
	})
	return v, err
}

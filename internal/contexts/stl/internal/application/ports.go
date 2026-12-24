package application

import (
	"context"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	cc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/customercredit"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Orders is STL's port to TRD (Context Map R32 TRD→STL, OHS, "OrderCommercialSnapshot v1（草稿与生效
// 订单；付款阶段、金额与信用部分）", guardLock false; risk: 付款计划被当作应收或到账). STL reads an order
// before its transaction and never locks a TRD row: TRD calls STL's CreditGuard v1 instead (R57).
//
//   - ResolveOrders, before STL's transaction: what TRD says of each order now — drafts and active
//     orders — at its current revision: the binding, its state, the customer, the POL currency
//     revision its amounts are in, the payment stages of its sealed calculation with their amounts
//     and release control (D-5), and CreditPortionMinor, the stages due after shipment or invoice
//     without document control; for an active order also the revisions its amendments pending
//     approval or approved propose, with theirs (S5 D-9: credit.reserve may reserve one before
//     the amendment is applied). Orders outside the caller's company or data scope are absent.
//
// adapters/orders implements the port on trdapi (OrderSnapshotLookups.ResolveOrderSnapshots); tests
// implement it to steer TRD's answers.
type Orders interface {
	ResolveOrders(ctx context.Context, orderIDs []string) (map[string]Order, error)
}

// OrderRevisions is the optional half of STL's port to TRD for OrderRevisionRef v1 (Context Map R32 "订单修订的
// Incoterm（费用承担核对，S5R-D24，经 OrderRevisionRef v1）", no lock): ResolveOrderIncoterms answers, for order bindings,
// the Incoterm the revision seals (or TRD derives for a revision written before S5R-D35); absent bindings are revisions
// TRD does not show intact. adapters/orders implements it when TRD's lookups answer OrderRevisionLookups; a port that
// does not implement it leaves the Incoterm of the order's snapshot (Order.Incoterm).
type OrderRevisions interface {
	ResolveOrderIncoterms(ctx context.Context, bindings []OrderBinding) (map[OrderBinding]string, error)
}

// OrderSet is every order a caller reads: All, or the orders OrderIDs.
type OrderSet struct {
	All      bool
	OrderIDs []string
}

// OrderSightSet is the half of STL's port to TRD order_result.list uses (ui-reads-d): every order the caller of ctx
// reads, decided as the lookups behind ResolveOrders decide which orders they answer (an active grant; the order's
// quote within the caller's data scope) — TRD's OrderSightSetLookups, one statement of TRD's, asked before STL's
// transaction, so that the list's own query holds only the results of orders the caller reads. adapters/orders
// implements it; without it the list does not answer (it fails closed: it never reads rows to judge them after).
type OrderSightSet interface {
	ReadableOrderSet(ctx context.Context) (OrderSet, error)
}

// Order states TRD reports (SM-TRD-ORDER).
const (
	OrderDraft  = "draft"
	OrderActive = "active"
)

// OrderBinding is an order at an order revision and its order hash (TRD OrderBinding).
type OrderBinding struct {
	OrderID       string
	OrderRevision int64
	OrderHash     string
}

// OrderStage is one payment stage of the order revision (TRD's sealed calculation, Payments): its
// trigger (order_confirmed, before_shipment, after_shipment, after_invoice), days, percentage,
// scheduled amount in minor units of the order currency, release control ("" or documents), what the
// customer pays it by (Instrument: "" a remittance, S8-01), and whether TRD counts it in the credit
// portion (OnCredit).
type OrderStage struct {
	StageID        string
	Trigger        string
	Days           int
	Percent        string
	AmountMinor    string
	ReleaseControl string
	Instrument     string
	OnCredit       bool
}

// CurrencyRef is the POL currency revision an order's amounts are in.
type CurrencyRef struct {
	ID       string
	Revision int64
}

// Order is what TRD says of an order now (OrderCommercialSnapshot v1). Code is "" when its sealed
// revision is intact, REFERENCE_INVALID otherwise. Proposed are the revisions the open amendments
// of an active order propose, which TRD derives (S5 D-9).
type Order struct {
	Binding            OrderBinding
	Status             string
	Code               string
	CustomerID         string
	Currency           CurrencyRef
	Stages             []OrderStage
	CreditPortionMinor string
	// OverShipmentAllowanceMinor is what an over shipment within the order's delivery tolerance can
	// add to the customer's debt at the current revision (TRD OrderTerms, ADR-BR-EXT-007): "" for
	// none.
	OverShipmentAllowanceMinor string
	Proposed                   []ProposedRevision
	Analysis                   *OrderAnalysis // TRD AnalysisFX (C8: the basis of a cross-currency application's FX difference)
	// C9 (order result): how TRD ended the order (order.close, order.close_remainder, order.cancel, ...; "" while
	// it is a draft or active) and the current revision's net sales in minor units of the order currency.
	Ended    string
	NetMinor string
	// Supplied is what the company supplies to the factory itself by the costing of the current revision's lines (NB-07);
	// nil: nothing.
	Supplied *OrderSupplied
	// S5R-D24: the Incoterm of the POL trade_terms revision the order's current revision binds (TRD TradeTerms).
	Incoterm string
	// OldNumber is an opening order's number in the old system it was brought in from (TRD's opening orders; ""
	// for any other order).
	OldNumber string
	// S8-01 (the review of a letter of credit): the named place the order binds, and its delivery.
	NamedPlace string
	Delivery   OrderDelivery
}

// OrderSupplied is the cost of what the company supplies to the factory itself (cut_make_trim; TRD
// OrderLine.SuppliedMinor), by line in minor units of the order's analysis currency, and the lines whose costing cost
// TRD does not state.
type OrderSupplied struct {
	LinesMinor []string
	Unpriced   []string
}

// OrderDelivery is the delivery the order promises: Milestone (goods_ready, handover or arrival) on Date, or, when Date is
// "", Days calendar or working days (DayBasis) after an event.
type OrderDelivery struct {
	Milestone string
	Date      string
	Days      int
	DayBasis  string
}

// OrderAnalysis is the order's analysis rate (TRD AnalysisFX, baseline 4.5): one unit of OrderCurrency is Rate
// units of Currency, the pricing policy's comparison currency ("" Rate: the same currency, exactly 1).
type OrderAnalysis struct {
	OrderCurrency    string
	Currency         string
	Rate             string
	CurrencyRevision int64 // the POL currency revision of Currency (C9: its minor units)
}

// ProposedRevision is a revision an amendment of the order proposes: the order at the revision
// number and hash order.amendment.apply would produce, with that revision's payment stages and
// credit portion in the order currency (TRD ProposedRevision, those TRD derives now only).
type ProposedRevision struct {
	AmendmentID        string
	Binding            OrderBinding
	Stages             []OrderStage
	CreditPortionMinor string
	// OverShipmentAllowanceMinor is the proposed revision's allowance (ADR-BR-EXT-007).
	OverShipmentAllowanceMinor string
}

// allowance returns the over-shipment allowance of the order revision b binds, in minor units of
// the order currency: "" when TRD states none or b is neither the current revision nor one an
// amendment of an active order proposes.
func (o Order) allowance(b OrderBinding) string {
	if b == o.Binding {
		return o.OverShipmentAllowanceMinor
	}
	if o.Status != OrderActive {
		return ""
	}
	for _, p := range o.Proposed {
		if p.Binding == b {
			return p.OverShipmentAllowanceMinor
		}
	}
	return ""
}

// revision returns the stages and credit portion of the order revision b binds: the current
// revision, or a revision an amendment proposes (only of an active order). ok is false for any
// other binding.
func (o Order) revision(b OrderBinding) (stages []OrderStage, portion string, ok bool) {
	if b == o.Binding {
		return o.Stages, o.CreditPortionMinor, true
	}
	if o.Status != OrderActive {
		return nil, "", false
	}
	for _, p := range o.Proposed {
		if p.Binding == b {
			return p.Stages, p.CreditPortionMinor, true
		}
	}
	return nil, "", false
}

// numbers reports whether revision is the order's current revision number or one an amendment of
// it proposes.
func (o Order) numbers(revision int64) bool {
	if revision == o.Binding.OrderRevision {
		return true
	}
	for _, p := range o.Proposed {
		if o.Status == OrderActive && p.Binding.OrderRevision == revision {
			return true
		}
	}
	return false
}

func polRef(r api.ConfigRef) polapi.ConfigRef {
	return polapi.ConfigRef{Kind: r.Kind, ConfigID: r.ConfigID, Revision: r.Revision}
}

// resolveConfigs asks POL, before STL's transaction, for refs at at; absent references are
// REFERENCE_INVALID at their paths.
func (s Service) resolveConfigs(ctx context.Context, at time.Time, refs map[string]polapi.ConfigRef) (map[string]polapi.ResolvedConfig, error) {
	list := make([]polapi.ConfigRef, 0, len(refs))
	for _, r := range refs {
		if !slices.Contains(list, r) { // several paths may name one revision; POL takes it once
			list = append(list, r)
		}
	}
	found, err := s.Upstream.Configs.ResolveConfigs(ctx, list, at)
	if err != nil {
		return nil, err
	}
	out := map[string]polapi.ResolvedConfig{}
	for path, r := range refs {
		rc, ok := found[r]
		if !ok {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "POL has no such configuration revision")
		}
		out[path] = rc
	}
	return out, nil
}

// creditPolicy checks a resolved credit_policy revision: in force, with its data.
func creditPolicy(rc polapi.ResolvedConfig, path string) (*polapi.CreditPolicy, error) {
	if err := rc.Check(path); err != nil {
		return nil, err
	}
	if rc.Data.CreditPolicy == nil {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "Not a credit policy")
	}
	return rc.Data.CreditPolicy, nil
}

// policyOf is a credit_policy revision as STL judges by it, its amounts in c, the policy's currency
// with its minor units.
func policyOf(rc polapi.ResolvedConfig, c kernel.Currency) (cc.Policy, error) {
	p := rc.Data.CreditPolicy
	path := "/args/credit_policy"
	if p == nil {
		return cc.Policy{}, kernel.Reject(kernel.CodeReferenceInvalid, path, "Not a credit policy")
	}
	if p.Currency != c.Code() {
		return cc.Policy{}, api.Reject(api.CodeFXScopeMismatch, path, "The credit policy is in "+p.Currency+", the amount in "+c.Code())
	}
	if p.ReservationValidityDays < 1 || p.DecisionValidityDays < 1 {
		// A revision saved before S5 states no validities; STL fails closed (POL CreditPolicy).
		return cc.Policy{}, kernel.Reject(kernel.CodeReferenceInvalid, path, "The credit policy states no reservation or decision validity")
	}
	out := cc.Policy{Use: cc.ConfigUse{ID: rc.Ref.ConfigID, Revision: rc.Ref.Revision, Hash: rc.ContentHash}, Currency: c,
		LimitSources: p.LimitSources, OverdueToleranceDays: p.OverdueToleranceDays, DocumentsSecured: p.DocumentsSecured,
		ReservationValidityDays: p.ReservationValidityDays, DecisionValidityDays: p.DecisionValidityDays,
		TwoApproversAboveTop: p.TwoApproversAboveTop}
	var err error
	if out.DefaultLimit, err = kernel.ParseAmount(c, p.DefaultLimit); err != nil {
		return cc.Policy{}, kernel.Reject(kernel.CodeReferenceInvalid, path, "The default limit has more digits than "+c.Code())
	}
	for _, t := range p.ApprovalTiers {
		m, err := kernel.ParseAmount(c, t.MaxAmount)
		if err != nil {
			return cc.Policy{}, kernel.Reject(kernel.CodeReferenceInvalid, path, "A tier has more digits than "+c.Code())
		}
		out.Tiers = append(out.Tiers, cc.Tier{Level: t.Level, Max: m})
	}
	return out, nil
}

// guardConfig re-checks, inside STL's transaction and after its root is locked, a POL revision STL
// decides by, through POL's ConfigGuard v1 with STL's executor (R33 guard lock): in force at at and
// at the content hash read before the transaction (REFERENCE_STALE otherwise). The row stays locked
// FOR SHARE until STL commits.
func guardConfig(ctx context.Context, exec bentopg.Executor, ref polapi.ConfigRef, hash string, at time.Time, path string) error {
	v, err := polapi.ScanConfigGuard(ref, exec.QueryRow(ctx, polapi.ConfigGuardSQL, polapi.ConfigGuardArgs(ref, at)...).Scan)
	if err != nil {
		return err
	}
	if err = v.Check(path); err != nil {
		return err
	}
	if v.ContentHash != hash {
		return api.Reject(api.CodeReferenceStale, path, "The configuration revision changed since it was read")
	}
	return nil
}

// approver is the deciding human with the role templates its roles resolve to (D-6), read in the
// transaction after the ledger authorized it.
func (s Service) approver(ctx context.Context, exec bentopg.Executor, actor kernel.ActorRef) (cc.Approver, error) {
	templates, err := s.Grants.Templates(ctx, exec, scope(ctx), actor.ID)
	return cc.Approver{Actor: actor, Templates: templates}, err
}

func configOf(u cc.ConfigUse, kind string) api.ConfigRef {
	return api.ConfigRef{Kind: kind, ConfigID: u.ID, Revision: u.Revision}
}

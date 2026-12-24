package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// ActiveOrderRef v1 (Context Map R19 TRD->PUR, Customer/Supplier with guardLock: 已生效且订单审批未撤销的
// 订单行与商业快照; risk 订单审批撤销后仍编制草稿). PUR resolves an order before its transaction
// (ActiveOrderLookups) and binds it as an OrderBinding — the order, its order revision and order
// hash — then re-checks it inside its own transaction with OrderGuard v1 and keeps it so until that
// transaction ends.
//
// OrderGuard v1 is a SECURITY DEFINER function in TRD's schema with a fixed search_path
// (migrations/trd/000005_trd_sales_orders.sql, return column document_profile added in
// migrations/trd/000013_trd_document_profile.sql, the four tolerance columns in
// migrations/trd/000016_trd_delivery_tolerance.sql):
//
//	brant_trd.guard_order_active_v1(p_order_id text, p_order_revision bigint, p_order_hash text)
//	    RETURNS TABLE (known boolean, status text, order_revision bigint, order_hash text, quote_id text, revision bigint,
//	                   business_hash text, review_id text, approval_revoked boolean, code text, document_profile text,
//	                   tolerance_short_pct text, tolerance_over_pct text, tolerance_line_short_pct text,
//	                   tolerance_line_over_pct text)
//
// The tolerance columns are the order's delivery tolerance (ADR-BR-EXT-007; DeliveryTolerance), the
// same for every revision of the order: decimal ratios, "0.00000000" on an order without one.
//
// It always returns one row in the caller's scope (app.tenant_id and app.company_id) and locks the
// one order row FOR SHARE in the caller's transaction. order.approval.revoke, the order's activation
// and every later order command lock that row FOR UPDATE and move its row version, so each either
// committed before the guard read it, and the verdict says so, or waits until the caller's
// transaction ends; a guard called while one of them holds the row waits for it and reads the order
// as it left it. The guard locks no quote row: TRD's order commands lock the quote root first and
// the order second, and a downstream that locked its own root first and then the order never waits
// on a TRD lock held in the other order. A caller locks its own aggregate root FOR UPDATE first:
//
//	b := trdapi.OrderBinding{OrderID: id, OrderRevision: rev, OrderHash: hash}
//	row := exec.QueryRow(ctx, trdapi.OrderGuardSQL, trdapi.OrderGuardArgs(b)...)
//	verdict, err := trdapi.ScanOrderGuard(b, row.Scan)
//	if err == nil {
//		err = verdict.Check("/args/order_ref")
//	}
//
// The guard does not apply the caller's data scope (own, team): the caller checks visibility when it
// resolves the order before its transaction (ActiveOrderLookups).
const (
	OrderGuardFunction = "brant_trd.guard_order_active_v1"
	OrderGuardSQL      = `SELECT known, status, order_revision, order_hash, quote_id, revision, business_hash, review_id, approval_revoked,
		code, document_profile, tolerance_short_pct, tolerance_over_pct, tolerance_line_short_pct, tolerance_line_over_pct
		FROM brant_trd.guard_order_active_v1($1, $2, $3)`
)

// OrderBinding is an order as a downstream fact binds it: the order at an order revision and its
// order hash.
type OrderBinding struct {
	OrderID       string
	OrderRevision int64
	OrderHash     string
}

// OrderGuardArgs returns the arguments of OrderGuardSQL for b.
func OrderGuardArgs(b OrderBinding) []any { return []any{b.OrderID, b.OrderRevision, b.OrderHash} }

// OrderVerdict is the guard's answer for Ref. Known is false, with Code REFERENCE_INVALID, for an
// order that does not exist in the caller's company. Otherwise the fields are the order's — its
// state, order revision and hash, the quote revision it converted, the review whose approval
// activated it and whether that approval was revoked — and Code is empty when the order is active at
// the bound revision and hash with its activating approval in force, REFERENCE_STALE (409) at
// another order revision or hash, ORDER_NOT_ACTIVE when it is not active, and
// ORDER_APPROVAL_REVOKED when its activating approval was revoked.
type OrderVerdict struct {
	Ref              OrderBinding
	Known            bool
	Status           string
	OrderRevision    int64
	OrderHash        string
	QuoteID          string
	BusinessRevision int64
	BusinessHash     string
	ReviewID         string
	ApprovalRevoked  bool
	Code             string
	DocumentProfile  string
	// Tolerance is the order's delivery tolerance (ADR-BR-EXT-007): the zero value on an order that
	// states none, and on an unknown order.
	Tolerance DeliveryTolerance
}

// ScanOrderGuard reads the row of OrderGuardSQL for b through scan, such as a pgx row's Scan.
func ScanOrderGuard(b OrderBinding, scan func(dest ...any) error) (OrderVerdict, error) {
	v := OrderVerdict{Ref: b}
	var status, hash, quote, bhash, review, code, profile, short, over, lineShort, lineOver *string
	var revision, brev *int64
	if err := scan(&v.Known, &status, &revision, &hash, &quote, &brev, &bhash, &review, &v.ApprovalRevoked, &code, &profile,
		&short, &over, &lineShort, &lineOver); err != nil {
		return OrderVerdict{}, err
	}
	for _, f := range []struct {
		from *string
		to   *string
	}{{status, &v.Status}, {hash, &v.OrderHash}, {quote, &v.QuoteID}, {bhash, &v.BusinessHash}, {review, &v.ReviewID}, {code, &v.Code}, {profile, &v.DocumentProfile},
		{short, &v.Tolerance.ShortPct}, {over, &v.Tolerance.OverPct}, {lineShort, &v.Tolerance.PerLineShortPct},
		{lineOver, &v.Tolerance.PerLineOverPct}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if revision != nil {
		v.OrderRevision = *revision
	}
	if brev != nil {
		v.BusinessRevision = *brev
	}
	return v, nil
}

// Usable reports whether the order is active at the bound revision and hash with its activating
// approval in force.
func (v OrderVerdict) Usable() bool { return v.Known && v.Code == "" }

// Check returns nil for a usable order and its refusal at path of the caller's request otherwise:
// REFERENCE_INVALID, REFERENCE_STALE (409), ORDER_NOT_ACTIVE or ORDER_APPROVAL_REVOKED.
func (v OrderVerdict) Check(path string) error {
	switch {
	case v.Usable():
		return nil
	case !v.Known || v.Code == "":
		return kernel.Reject(kernel.CodeReferenceInvalid, path, "")
	}
	return refuse(v.Code, path)
}

// OrderLine is an order line as ActiveOrderRef v1 shows it: the quoted line (its RFQ line, SKU
// specification, quantity and unit, unit price with its price basis quantity and discount ratio —
// net = quantity × unit price ÷ price basis quantity × (1 − discount ratio) — S5R-D35), its quantity
// in the costing's unit (the calculation's cost scope binding) and its amounts in the quote
// currency's minor units.
//
// CostMinor (S5R-D33; OrderCommercialSnapshot v1 and OrderRevisionRef v1, "" in ActiveOrderRef v1)
// is the line's sealed costing cost, the expected cost of a line no purchase commitment covers
// yet: what the cost snapshot the source quote revision adopted (CostSnapshotRef v1 at its result
// hash, frozen) costs the line's RFQ line, in minor units of the calculation's comparison currency
// (OrderSnapshotFact.AnalysisFX.ComparisonCurrencyRef), at the costed quantity; for a quantity an
// amendment changed, that cost × the line's normalized quantity ÷ the costed quantity, rounded
// HALF_UP to the minor unit once. It is "" for a line no costing priced — added by an amendment, or
// of another SKU specification — and when CST does not show the caller the snapshot.
//
// SuppliedMinor (S7-03, NB-07) is the part of CostMinor that the company supplies to the factory itself
// under cut_make_trim: the materials, minimums and one-off fees of the cost BOM, for the same quantity
// by the same rule. No purchase commitment of an order line buys it. It is "" for a line whose costing
// has none (a full package, a generic order) and wherever CostMinor is.
type OrderLine struct {
	LineID             string
	RfqLineID          string
	Sku                SkuRef
	Quantity           string
	UnitRef            ConfigRef
	NormalizedQuantity string
	CostUnit           string
	UnitPrice          string
	PriceBasisQuantity string
	DiscountRatio      string
	NetMinor           string
	TaxMinor           string
	PayableMinor       string
	CostMinor          string
	SuppliedMinor      string
}

// ActiveOrderFact is what TRD says of an order now (ActiveOrderRef v1): its binding (OrderBinding),
// state and row version, the quote revision it converted with the customer, currency, source RFQ,
// cost snapshot, delivery requirement and lines of its snapshot, when and on which review it was activated, whether that approval was revoked, and
// Code, the first reason it does not serve new downstream work now ("" when it does; the guard's
// codes). Terms are the current revision's trade terms, customer addresses with their roles, payment
// terms and payment plan with its credit portion (Context Map R27 for FUL; OrderTerms, read from what
// TRD sealed as OrderSnapshotLookups describes).
//
// An opening order (opening.go) has Origin OriginOpening and OldNumber, the number of the order it is the
// remainder of. It converted no quote, so RfqRef and CostSnapshotRef are the zero value as the quote and
// the acceptance are: nothing of it was asked for or costed here.
type ActiveOrderFact struct {
	Binding          OrderBinding
	Status           string
	RowVersion       int64
	Origin           string
	OldNumber        string
	QuoteID          string
	BusinessRevision int64
	BusinessHash     string
	AcceptanceID     string
	CustomerRef      PartyRef
	CurrencyRef      ConfigRef
	RfqRef           RfqRef          // the source RFQ the quote answered (PUR-INV-004)
	CostSnapshotRef  CostSnapshotRef // the cost snapshot the quote adopted (R21)
	Delivery         Delivery        // the customer's delivery requirement (PUR-INV-006)
	Lines            []OrderLine
	Terms            OrderTerms // R27: trade terms, address roles, payment stages
	ReviewID         string
	ActivatedAt      time.Time
	ApprovalRevoked  bool
	Code             string
	DocumentProfile  string
}

// Check returns nil when the order serves new downstream work now and its refusal at path
// otherwise.
func (f ActiveOrderFact) Check(path string) error {
	if f.Code == "" {
		return nil
	}
	return refuse(f.Code, path)
}

// MaxOrderRefs bounds one order lookup.
const MaxOrderRefs = 200

// ActiveOrderLookups answer ActiveOrderRef v1 lookups of the contexts downstream of TRD (PUR, R19).
// Like Lookups, they need no permission beyond an active grant; orders of quotes outside the
// caller's data scope are absent. Ask before opening your own transaction; inside it, use
// OrderGuard v1.
type ActiveOrderLookups interface {
	// ResolveActiveOrders answers at most MaxOrderRefs order IDs.
	ResolveActiveOrders(ctx context.Context, orderIDs []string) (map[string]ActiveOrderFact, error)
}

// OrderSightLookups answer the sight half of ActiveOrderRef v1 alone: which of the orders named the
// caller reads, decided exactly as ActiveOrderLookups decides which orders it answers — an active
// grant, and the order's quote within the caller's data scope — without any fact of the order. It
// is for a downstream list read that must know, for the orders of a page, whether its reader reads
// each of them (the read by ID of a purchase commitment asks ResolveActiveOrders for that alone):
// one statement for the page where the facts cost a dozen per order. An order the caller does not
// read, and one that does not exist, are absent from the answer.
type OrderSightLookups interface {
	// ReadableOrders answers at most MaxOrderRefs order IDs.
	ReadableOrders(ctx context.Context, orderIDs []string) (map[string]bool, error)
}

// ReadableOrderSet is every order of the caller's company the caller reads: All when the caller's data
// scope reaches every quote owner (company scope), otherwise OrderIDs, the orders whose quote's owner
// is within that scope (its own, or its team's), in ID order.
type ReadableOrderSet struct {
	All      bool
	OrderIDs []string
}

// OrderSightSetLookups answer the sight OrderSightLookups answers order by order as one set, for the
// caller of ctx: decided exactly as ActiveOrderLookups decides which orders it answers (an active
// grant, the order's quote within the caller's data scope), in one statement of TRD's with TRD's
// executor, no lock. It is for a downstream list read whose rows rest on an order and whose read by ID
// answers NOT_FOUND for an order TRD does not show (STL's order_result.list, ui-reads-d): the reader's
// orders go into the list's own query, so that no row of an order it does not read is ever read,
// counted or named in a cursor. Ask it before your own transaction. A draft order is in the set (the
// sight says nothing of state).
type OrderSightSetLookups interface {
	ReadableOrderSet(ctx context.Context) (ReadableOrderSet, error)
}

// ValidateOrderIDs checks a lookup's order IDs.
func ValidateOrderIDs(ids []string) error {
	if len(ids) > MaxOrderRefs {
		return schema("/order_ids")
	}
	for i, id := range ids {
		if !kernel.ValidIdentifier(id) {
			return schema(index("/order_ids", i))
		}
	}
	return nil
}

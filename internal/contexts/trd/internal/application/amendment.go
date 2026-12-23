package application

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/amendment"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/calc"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/order"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The active order's amendments (WBS S3-15; api/amendment.go): order.amendment.prepare (human or
// AI), submit, decide, apply and withdraw (human only).
//
// Each runs as an order command (order.go): the quote root FOR UPDATE, then the order FOR UPDATE
// (which loads its amendments: every amendment write happens under that lock), then the ledger's
// authority guard row FOR SHARE. An amendment that grows a line of a multi_order quote must fit
// that line's remaining cap (QUOTE_REMAINING_INSUFFICIENT at the line quantity). The increase is
// the new quantity minus what this order already holds on quote_order_consumption, so that
// quantity is not counted twice; apply appends only the increase, under the quote lock already
// taken. A decrease appends nothing. Cancelling still does not. A quote that is not multi_order
// is unchanged. Prepare and apply read, before the transaction, what POL says of
// the references the proposal adopts that the current revision does not bind (units, conversions,
// tax applications and profiles, payment terms, trade terms) and what the next revision seals
// (S5R-D35, D40: the Incoterm, the customer addresses' countries, the notify party's address; POL
// and PTY; amendmentSeal) and turn it into orderrev.Facts; apply re-checks inside its transaction,
// after the decider's grant (Authorizer.Qualify, FOR SHARE), CAT's SkuGuard for every SKU
// specification it adopts, POL's ConfigGuard for every POL revision it adopts, with the content hash
// read before (REFERENCE_STALE when it moved), and PTY's AddressRoleGuard for a notify party it
// binds anew, in context code order; then, once the revision the proposal yields is derived, STL's CreditGuard for that
// revision when it asks more credit than the current one (S5 D-9, TRD-INV-022:
// CREDIT_RESERVATION_REQUIRED; amendedCredit). Trade compliance is not checked at apply: the new
// revision has no conclusion, CNX opens a pending check for it and FUL's release gate blocks
// shipment until it is clear (D-9, CNX-INV-001); the commit evidence says so
// (api.GuardNotCheckedAtApply). Prepare and apply judge QUANTITY_BELOW_SHIPPED on what FUL
// confirmed, read inside their transaction after the order lock without a lock (ShipmentFacts v1,
// order_facts.go, S5 D-1); the commit evidence and OrderAmended name it (fulfilment_source) and
// record STK's reservations as not_enabled (D-10). Prepare also reads, before its transaction, what
// PUR, FUL and STL say of the order and pre-fills the impact areas the preparer left unassessed as
// open items (amendment.Prefill; WF-06 step 1).

// adopted is a POL revision a proposal adopts, its content hash as read and where the proposal
// names it.
type adopted struct {
	ref  polapi.ConfigRef
	hash string
	path string
}

// spec is a CAT SKU specification a proposal adopts and where.
type spec struct {
	ref  catapi.SpecRef
	path string
}

// amendmentInputs is what an amendment command resolved before its transaction: the facts, and the
// POL revisions, CAT specifications and PTY addresses (the notify party, S5R-D40) it adopts anew.
type amendmentInputs struct {
	facts     orderrev.Facts
	configs   []adopted
	specs     []spec
	addresses []adoptedAddress
}

// proposalOf is the domain proposal of a prepare command.
func proposalOf(cmd api.PrepareAmendment) orderrev.Proposal {
	p := orderrev.Proposal{Lines: []orderrev.ProposedLine{}, Charges: []orderrev.ProposedCharge{}}
	for _, l := range cmd.Lines {
		p.Lines = append(p.Lines, orderrev.ProposedLine{LineID: l.LineID, Sku: quote.SkuRef{SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision},
			Quantity: l.Quantity, Unit: ref(l.UnitRef), Conversion: optRef(l.ConversionRef), UnitPrice: l.UnitPrice,
			PriceBasisQuantity: l.PriceBasisQuantity, DiscountRatio: l.DiscountRatio, TaxApplication: ref(l.TaxApplicationRef)})
	}
	for _, c := range cmd.Charges {
		p.Charges = append(p.Charges, orderrev.ProposedCharge{ChargeID: c.ChargeID, Amount: c.Amount})
	}
	p.Terms = termsOf(cmd.Terms)
	return p
}

// termsOf are the terms a command states of an order revision.
func termsOf(t api.AmendmentTerms) orderrev.Terms {
	d := t.Delivery
	delivery := quote.Delivery{Kind: d.Kind, Date: d.Date, Days: d.Days, DayBasis: d.DayBasis, Calendar: optRef(d.CalendarRef),
		Milestone: d.Milestone, Place: business(d.PlaceRef), TimeZone: d.TimeZone}
	if d.AnchorRef != nil {
		a := business(*d.AnchorRef)
		delivery.Anchor = &a
	}
	out := orderrev.Terms{TradeTerms: ref(t.TradeTermsRef), NamedPlace: business(t.NamedPlaceRef), PaymentTerms: ref(t.PaymentTermsRef),
		Delivery: delivery}
	if n := t.NotifyPartyRef; n != nil {
		out.NotifyParty = &quote.AddressRef{PartyID: n.PartyID, PartyRevision: n.PartyRevision, AddressID: n.AddressID}
	}
	return out
}

func polRef(r quote.Ref) polapi.ConfigRef {
	return polapi.ConfigRef{Kind: r.Kind, ConfigID: r.ID, Revision: r.Revision}
}

// amendmentInputs resolves, before the transaction of order id, what proposal p needs that the
// order's current revision does not hold (orderrev.Facts), at instant at: the order currency's minor
// units; the units, conversions, tax applications and payment terms of the lines and terms that
// change; and the POL revisions and CAT specifications p newly adopts. A reference the current
// revision binds is read whatever its state; one p adopts anew must be in force (POL's verdict at its
// path). An unknown order, or one that is not active, resolves nothing: the transaction refuses it.
func (s Service) amendmentInputs(ctx context.Context, id string, p orderrev.Proposal, base string, at time.Time) (amendmentInputs, error) {
	var in amendmentInputs
	o, _, err := s.orderOf(ctx, id)
	if err != nil || o == nil || o.Status != order.Active {
		return in, err
	}
	r, err := o.Revision()
	if err != nil {
		return in, err
	}
	in.facts = orderrev.Facts{Units: map[string]calc.Unit{}, Measures: map[orderrev.Measure]orderrev.Measurement{},
		Taxes: map[quote.Ref]*calc.TaxApplication{}}
	need := map[polapi.ConfigRef]string{polRef(r.Currency): ""} // the path of a reference adopted anew; "" when bound already
	adopt := func(q quote.Ref, path string) {
		if _, ok := need[polRef(q)]; !ok || path != "" {
			need[polRef(q)] = path
		}
	}
	read := func(q quote.Ref) {
		if _, ok := need[polRef(q)]; !ok {
			need[polRef(q)] = ""
		}
	}
	type pending struct {
		conversion quote.Ref
		pl         orderrev.ProposedLine
		path       string
		measure    bool
	}
	var conversions []pending
	var taxes []orderrev.ProposedLine
	for i, pl := range p.Lines {
		path := base + "/lines/" + itoa(int64(i))
		cur := r.Line(pl.LineID)
		sameSku := cur != nil && cur.Sku == pl.Sku
		if !sameSku {
			in.specs = append(in.specs, spec{ref: catapi.SpecRef{SkuID: pl.Sku.SkuID, SpecRevision: pl.Sku.SpecRevision}, path: path + "/sku_ref"})
		}
		if !sameSku || cur.Tax.Application != pl.TaxApplication {
			adopt(pl.TaxApplication, path+"/tax_application_ref")
			taxes = append(taxes, pl)
		}
		q, qerr := kernel.ParseDecimal(pl.Quantity, kernel.QuantityFormat)
		curQ, cerr := kernel.ParseDecimal(func() string {
			if cur == nil {
				return ""
			}
			return cur.Quantity
		}(), wideDecimal)
		if sameSku && qerr == nil && cerr == nil && q.Equal(curQ) {
			continue // unchanged quantities need no unit facts
		}
		if cur != nil && cur.Unit == pl.Unit {
			read(pl.Unit)
		} else {
			adopt(pl.Unit, path+"/unit_ref")
		}
		switch {
		case sameSku && cur.Conversion != nil:
			conversions = append(conversions, pending{conversion: *cur.Conversion, pl: pl, path: path + "/conversion_ref"})
		case !sameSku && pl.Conversion != nil:
			conversions = append(conversions, pending{conversion: *pl.Conversion, pl: pl, path: path + "/conversion_ref", measure: true})
		case !sameSku:
			in.facts.Measures[orderrev.Measure{Sku: pl.Sku, Unit: pl.Unit.ID}] = orderrev.Measurement{CostUnit: pl.Unit.ID}
		}
	}
	if p.Terms.PaymentTerms != r.Terms.PaymentTerms {
		adopt(p.Terms.PaymentTerms, base+"/terms/payment_terms_ref")
	}
	if p.Terms.TradeTerms != r.Terms.TradeTerms {
		adopt(p.Terms.TradeTerms, base+"/terms/trade_terms_ref")
	} else if r.Seal == nil {
		read(p.Terms.TradeTerms) // its Incoterm, for the seal (S5R-D35)
	}
	got, err := s.resolve(ctx, need, at, &in)
	if err != nil {
		return in, err
	}
	if in.facts.Seal, err = s.amendmentSeal(ctx, r, p, got, base, &in); err != nil {
		return in, err
	}
	if c := got[polRef(r.Currency)].Data.Currency; c != nil {
		if in.facts.Currency, err = kernel.NewCurrency(c.Code, c.MinorUnits); err != nil {
			return in, kernel.Reject(kernel.CodeReferenceInvalid, "/order/currency_ref", err.Error())
		}
	}
	for ref, rc := range got {
		if u := rc.Data.Unit; u != nil && ref.Kind == quote.KindUnit {
			in.facts.Units[u.Code] = calc.Unit{Code: u.Code, Precision: u.Precision}
		}
	}
	// The tax applications' profiles, read as their applications name them.
	profiles := map[polapi.ConfigRef]string{}
	for _, pl := range taxes {
		if t := got[polRef(pl.TaxApplication)].Data.TaxApplication; t != nil {
			profiles[t.TaxProfile] = ""
		}
	}
	gotProfiles, err := s.resolve(ctx, profiles, at, &in)
	if err != nil {
		return in, err
	}
	for _, pl := range taxes {
		t := got[polRef(pl.TaxApplication)].Data.TaxApplication
		if t == nil {
			continue // Next refuses the line: the application's profile is needed
		}
		if fact := taxFact(pl.TaxApplication, t, gotProfiles[t.TaxProfile].Data.TaxProfile); fact != nil {
			in.facts.Taxes[pl.TaxApplication] = fact
		}
	}
	if p.Terms.PaymentTerms != r.Terms.PaymentTerms {
		if pt := got[polRef(p.Terms.PaymentTerms)].Data.PaymentTerms; pt != nil {
			in.facts.Stages = stageFacts(pt)
		}
	}
	// Conversions: POL's own lookup, in force, with the cost unit's precision.
	for _, c := range conversions {
		x, err := s.Upstream.Configs.LookupUnitConversion(ctx, polapi.UnitQuery{Conversion: polRef(c.conversion), SkuID: c.pl.Sku.SkuID,
			SpecRevision: c.pl.Sku.SpecRevision, At: at})
		if err != nil {
			return in, moved(err, "/", c.path)
		}
		to := string(x.To)
		in.facts.Units[to] = calc.Unit{Code: to, Precision: x.ToPrecision}
		in.configs = append(in.configs, adopted{ref: polRef(c.conversion), hash: x.ContentHash, path: c.path})
		if c.measure {
			in.facts.Measures[orderrev.Measure{Sku: c.pl.Sku, Unit: c.pl.Unit.ID}] = conversionFact(c.conversion, c.pl.Sku, x)
		}
	}
	return in, nil
}

// taxFact is POL's tax application t, of revision r, with its profile p; nil when the profile is not known
// or states no rate.
func taxFact(r quote.Ref, t *polapi.TaxApplication, p *polapi.TaxProfile) *calc.TaxApplication {
	if p == nil {
		return nil
	}
	rate, err := kernel.ParseDecimal(p.Rate, kernel.FactorFormat)
	if err != nil {
		return nil
	}
	return &calc.TaxApplication{Ref: quote.CalcRef(r), Side: t.Side, SubjectKind: t.SubjectKind, SubjectID: t.SubjectID, PartyID: t.PartyID,
		Profile: calc.TaxProfile{Ref: calc.Ref{Kind: t.TaxProfile.Kind, ID: t.TaxProfile.ConfigID, Revision: t.TaxProfile.Revision}, Rate: rate,
			PriceBasis: calc.PriceBasis(p.PriceBasis), Recovery: p.RecoveryTreatment}}
}

// conversionFact is what POL's conversion x, of revision r, measures sku in.
func conversionFact(r quote.Ref, sku quote.SkuRef, x polapi.QuantityConversion) orderrev.Measurement {
	return orderrev.Measurement{CostUnit: string(x.To), Conversion: &calc.Conversion{Ref: quote.CalcRef(r), SkuID: sku.SkuID,
		SpecRevision: sku.SpecRevision, From: string(x.From), To: string(x.To), Factor: x.Factor}}
}

// stageFacts are the stages of POL's payment terms t.
func stageFacts(t *polapi.PaymentTerms) []orderrev.Stage {
	var calendar *quote.Ref
	if c := t.Calendar; c != nil {
		calendar = &quote.Ref{Kind: c.Kind, ID: c.ConfigID, Revision: c.Revision}
	}
	out := make([]orderrev.Stage, 0, len(t.Stages))
	for _, st := range t.Stages {
		out = append(out, orderrev.Stage{StageID: st.StageID, Percent: st.Percent, Trigger: st.Trigger, Days: st.Days, DayBasis: t.DayBasis,
			Calendar: calendar, ReleaseControl: st.ReleaseControl, Instrument: st.Instrument})
	}
	return out
}

// wideDecimal reads stored quantities.
var wideDecimal = kernel.DecimalFormat{IntDigits: 24, Scale: 24}

// resolve asks POL for refs at instant at; a reference with a path is adopted anew and must be in
// force (POL's refusal at that path), and goes into in.configs for the transaction's guard.
func (s Service) resolve(ctx context.Context, refs map[polapi.ConfigRef]string, at time.Time, in *amendmentInputs) (map[polapi.ConfigRef]polapi.ResolvedConfig, error) {
	if len(refs) == 0 {
		return map[polapi.ConfigRef]polapi.ResolvedConfig{}, nil
	}
	list := make([]polapi.ConfigRef, 0, len(refs))
	for r := range refs {
		list = append(list, r)
	}
	slices.SortFunc(list, func(a, b polapi.ConfigRef) int {
		return strings.Compare(a.Kind+"/"+a.ConfigID+"/"+itoa(a.Revision), b.Kind+"/"+b.ConfigID+"/"+itoa(b.Revision))
	})
	got, err := s.Upstream.Configs.ResolveConfigs(ctx, list, at)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		path := refs[r]
		if path == "" {
			continue
		}
		rc, ok := got[r]
		if !ok {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "")
		}
		if err := rc.Check(path); err != nil {
			return nil, err
		}
		in.configs = append(in.configs, adopted{ref: r, hash: rc.ContentHash, path: path})
	}
	return got, nil
}

// guardAdopted re-checks, inside the transaction after the order's locks and the authority guard,
// the SKU specifications (CAT SkuGuard) and POL revisions (ConfigGuard, content hash as read) the
// proposal adopts, in context code order, and returns their evidence entries.
func guardAdopted(ctx context.Context, exec bentopg.Executor, in amendmentInputs, at time.Time) ([]quote.Entry, error) {
	var entries []quote.Entry
	specs := slices.Clone(in.specs)
	slices.SortFunc(specs, func(a, b spec) int {
		return strings.Compare(a.ref.SkuID+"@"+itoa(a.ref.SpecRevision), b.ref.SkuID+"@"+itoa(b.ref.SpecRevision))
	})
	for _, sp := range specs {
		v, err := catapi.ScanSkuGuard(sp.ref, exec.QueryRow(ctx, catapi.SkuGuardSQL, catapi.SkuGuardArgs(sp.ref)...).Scan)
		if err != nil {
			return nil, err
		}
		if err = v.Check(sp.path); err != nil {
			return nil, err
		}
		entries = append(entries, quote.Entry{Name: "cat:" + sp.ref.SkuID + "@" + itoa(sp.ref.SpecRevision), Value: "current"})
	}
	configs := slices.Clone(in.configs)
	slices.SortFunc(configs, func(a, b adopted) int {
		return strings.Compare(a.ref.Kind+"/"+a.ref.ConfigID+"/"+itoa(a.ref.Revision), b.ref.Kind+"/"+b.ref.ConfigID+"/"+itoa(b.ref.Revision))
	})
	seen := map[polapi.ConfigRef]bool{}
	for _, c := range configs {
		if seen[c.ref] {
			continue
		}
		seen[c.ref] = true
		v, err := polapi.ScanConfigGuard(c.ref, exec.QueryRow(ctx, polapi.ConfigGuardSQL, polapi.ConfigGuardArgs(c.ref, at)...).Scan)
		if err != nil {
			return nil, err
		}
		if err = v.Check(c.path); err != nil {
			return nil, err
		}
		if v.ContentHash != c.hash {
			return nil, api.Reject(api.CodeReferenceStale, c.path)
		}
		entries = append(entries, quote.Entry{Name: "pol:" + c.ref.Kind + ":" + c.ref.ConfigID + "@" + itoa(c.ref.Revision), Value: "in_force/" + c.hash})
	}
	// PTY (R13): the notify party the proposal binds anew (S5R-D40), AddressRoleGuard v1.
	for _, a := range in.addresses {
		if err := guardAddress(ctx, exec, a.ref, a.path); err != nil {
			return nil, err
		}
		entries = append(entries, quote.Entry{Name: "pty:" + a.ref.PartyID + "@" + itoa(a.ref.PartyRevision) + ":" + a.ref.AddressID, Value: "current"})
	}
	return entries, nil
}

// checkCited refuses evidence the actor does not read (REFERENCE_INVALID at path/<i>/source_id).
func checkCited(es []quote.Evidence, readable map[string]bool, path string) error {
	for i, e := range es {
		if !readable[e.SourceID] {
			return kernel.Reject(kernel.CodeReferenceInvalid, path+"/"+itoa(int64(i))+"/source_id", "")
		}
	}
	return nil
}

func impactOf(as []api.ImpactAssessment) []amendment.Assessment {
	out := make([]amendment.Assessment, len(as))
	for i, a := range as {
		out[i] = amendment.Assessment{Area: a.Area, Status: a.Status, Note: a.Note, Evidence: evidence(a.Evidence)}
	}
	return out
}

// saveAmendment writes the order command's amendment and answers with the amendment's version and
// state.
func (h *orderCommand) saveAmendment(ctx context.Context, exec bentopg.Executor, a *amendment.Amendment, events ...action.Event) (action.Outcome, error) {
	out, err := h.save(ctx, exec, string(a.Status), events...)
	out.RowVersion = a.Version
	return out, err
}

// amendmentEvent is an amendment event on the SalesOrder aggregate, at the order's row version, so
// that it is ordered with the order's other events.
func (h *orderCommand) amendmentEvent(eventType string, a *amendment.Amendment, fields map[string]any) action.Event {
	base := map[string]any{"amendment_id": a.ID, "amendment_hash": a.Hash, "amendment_version": a.Version, "amendment_status": string(a.Status),
		"base_order_revision": a.Content.Base.Revision, "base_order_hash": a.Content.Base.Hash}
	for k, v := range fields {
		base[k] = v
	}
	return h.event(eventType, base)
}

// diffFields are what OrderAmended and OrderAmendmentRequested say of the change.
func diffFields(d *orderrev.Diff) map[string]any {
	lines := make([]map[string]any, 0, len(d.Lines))
	for _, l := range d.Lines {
		lines = append(lines, map[string]any{"line_id": l.LineID, "change": l.Change, "fields": strings.Join(l.Fields, ","), "from_quantity": l.From,
			"to_quantity": l.To, "unit": l.Unit})
	}
	charges := make([]map[string]any, 0, len(d.Charges))
	for _, c := range d.Charges {
		charges = append(charges, map[string]any{"charge_id": c.ChargeID, "change": c.Change, "from_amount": c.From, "to_amount": c.To})
	}
	return map[string]any{"changed_lines": lines, "changed_charges": charges, "changed_terms": strings.Join(d.Terms, ","),
		"from_payable_minor": d.From.Payable, "to_payable_minor": d.To.Payable, "from_net_minor": d.From.Net, "to_net_minor": d.To.Net}
}

// PrepareAmendment prepares an amendment of an active order (order.amendment.prepare).
func (s Service) PrepareAmendment(ctx context.Context, cmd api.PrepareAmendment) (api.AmendmentReceipt, error) {
	h := &orderCommand{s: s, orderID: cmd.OrderID}
	p := proposalOf(cmd)
	src := amendment.Source{Kind: cmd.Source.Kind, ResponseID: cmd.Source.ResponseID, Evidence: evidence(cmd.Source.Evidence)}
	impact := impactOf(cmd.Impact)
	var in amendmentInputs
	var facts impactFacts
	var readable map[string]bool
	h.prepare = func(ctx context.Context) error {
		ids := evidenceIDs(src.Evidence)
		for _, a := range impact {
			ids = append(ids, evidenceIDs(a.Evidence)...)
		}
		var err error
		if readable, err = s.readEvidence(ctx, ids); err != nil {
			return err
		}
		if in, err = s.amendmentInputs(ctx, cmd.OrderID, p, "/args", s.Clock.Now()); err != nil {
			return err
		}
		facts, err = s.readImpactFacts(ctx, cmd.OrderID, s.Clock.Now())
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := h.admit(ctx, exec, d, "/args/order_id"); err != nil {
			return action.Outcome{}, err
		}
		if err := checkCited(src.Evidence, readable, "/args/source/evidence"); err != nil {
			return action.Outcome{}, err
		}
		for i, a := range impact {
			if err := checkCited(a.Evidence, readable, "/args/impact/"+itoa(int64(i))+"/evidence"); err != nil {
				return action.Outcome{}, err
			}
		}
		if src.Kind == amendment.SourceCustomerResponse {
			if h.o.Old != nil {
				return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/source/kind", "The order was brought in from an old system and has "+
					"no quote a customer responded to; name the customer's PO revision or the confirmed proposal as evidence")
			}
			r, err := postgres.LoadResponse(ctx, exec, scope(ctx), src.ResponseID)
			if err != nil {
				return action.Outcome{}, err
			}
			if r == nil || r.QuoteID != h.o.Source.QuoteID {
				return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/source/response_id", "No such response of the order's quote")
			}
		}
		f, err := s.activeFulfilment(ctx, exec, h.o)
		if err != nil {
			return action.Outcome{}, err
		}
		a, preview, diff, err := h.o.PrepareAmendment(amendment.Preparation{AmendmentID: cmd.AmendmentID, OrderID: cmd.OrderID,
			ExpectedVersion: cmd.ExpectedVersion, Base: orderrev.Link{Revision: cmd.ExpectedOrderRevision, Hash: cmd.ExpectedOrderHash},
			Source: src, Proposal: p, Impact: amendment.Prefill(impact, facts.notes(p.Terms.PaymentTerms))}, f, in.facts, d.Actor, d.Epoch,
			s.Clock.Now())
		if err != nil {
			return action.Outcome{}, err
		}
		// The proposal is valid. Refuse a growth the remaining cap does not cover, before the
		// draft is saved. Apply checks again and is what appends the ledger.
		if _, err = s.amendmentCap(ctx, exec, h.q, h.o, partialLines(p.Lines), "/args"); err != nil {
			return action.Outcome{}, err
		}
		fields := diffFields(diff)
		fields["preview_order_revision"], fields["preview_order_hash"] = preview.Number, preview.Hash
		fields["source_kind"], fields["response_id"] = src.Kind, src.ResponseID
		fields["open_items"] = strings.Join(a.OpenItems(), ",")
		return h.saveAmendment(ctx, exec, a, h.amendmentEvent(api.EventOrderAmendmentRequested, a, fields))
	}
	return s.runAmendment(ctx, api.CommandPrepareAmendment, cmd.IdempotencyKey, cmd.OrderID, "", cmd, cmd.Validate(), h, cmd.AmendmentID)
}

// SubmitAmendment submits a draft amendment for approval (order.amendment.submit).
func (s Service) SubmitAmendment(ctx context.Context, cmd api.SubmitAmendment) (api.AmendmentReceipt, error) {
	h := &orderCommand{s: s, orderID: cmd.OrderID}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := h.admit(ctx, exec, d, "/args/order_id"); err != nil {
			return action.Outcome{}, err
		}
		a, err := h.o.SubmitAmendment(cmd.AmendmentID, cmd.ExpectedVersion, d.Actor, d.Epoch, s.Clock.Now())
		if err != nil {
			return action.Outcome{}, err
		}
		return h.saveAmendment(ctx, exec, a)
	}
	return s.runAmendment(ctx, api.CommandSubmitAmendment, cmd.IdempotencyKey, cmd.OrderID, "", cmd, cmd.Validate(), h, cmd.AmendmentID)
}

// DecideAmendment approves or rejects a pending amendment (order.amendment.decide).
func (s Service) DecideAmendment(ctx context.Context, cmd api.DecideAmendment) (api.AmendmentReceipt, error) {
	h := &orderCommand{s: s, orderID: cmd.OrderID}
	proofs := evidence(cmd.Evidence)
	var readable map[string]bool
	h.prepare = func(ctx context.Context) error {
		var err error
		readable, err = s.readEvidence(ctx, evidenceIDs(proofs))
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := h.admit(ctx, exec, d, "/args/order_id"); err != nil {
			return action.Outcome{}, err
		}
		own, err := s.Ledger.Authorizer.Qualify(ctx, exec, d.Actor.ID)
		if err != nil {
			return action.Outcome{}, err
		}
		if !own.Holds(amendment.PermissionRead) {
			// The decider reads what it approves now, as an order reviewer must.
			return action.Outcome{}, kernel.Reject(kernel.CodePermissionDenied, "/", "")
		}
		a, err := h.o.DecideAmendment(cmd.AmendmentID, cmd.ExpectedVersion, amendment.Decision{Hash: cmd.AmendmentHash,
			Approve: cmd.Decision == api.DecisionApprove, Reason: cmd.Reason, Evidence: proofs}, d.Actor, d.Epoch, s.Clock.Now())
		if err != nil {
			return action.Outcome{}, err
		}
		if err = checkCited(proofs, readable, "/args/evidence"); err != nil {
			return action.Outcome{}, err
		}
		return h.saveAmendment(ctx, exec, a, h.amendmentEvent(api.EventOrderAmendmentDecided, a, map[string]any{"decision": cmd.Decision,
			"decided_by": a.Decided.By.ID}))
	}
	return s.runAmendment(ctx, api.CommandDecideAmendment, cmd.IdempotencyKey, cmd.OrderID, cmd.Reason, cmd, cmd.Validate(), h, cmd.AmendmentID)
}

// errNumberNotPrepared is how the transaction of order.amendment.apply says that the amendment is
// applicable now and was not when the preparation read it, so that no number was taken for it. It
// never leaves ApplyAmendment: the command is prepared again.
var errNumberNotPrepared = errors.New("trd: the amendment became applicable after its number was to be prepared")

// amendmentApplied is what applying an amendment decided, before anything is written.
type amendmentApplied struct {
	a         *amendment.Amendment
	diff      *orderrev.Diff
	f         orderrev.Fulfilment
	unchecked []string
	credit    []quote.Entry
	grown     []order.Consumption
}

// ApplyAmendment applies an approved amendment: the order moves to its next revision
// (order.amendment.apply).
//
// The application numbers the amendment (S7-12; document type order_amendment, business reference
// api.AmendmentRef, the company's numbering rule in force for the type). Before TRD's transaction,
// Prepare:
//
//  1. reads the quote root and the order in a TRD transaction of its own and judges whether the
//     caller sees them (and the root's object control): an actor who does not see the order is
//     answered NOT_FOUND before anything is read upstream or asked of POL in their name;
//  2. reads what the application re-checks upstream (amendmentInputs, the industry policy);
//  3. reads the order again and asks whether the amendment is one the transaction goes on to apply
//     (approved at the expected version, on an active order it is not stale for) — what needs no
//     lock of another context. Since the review round of S7-12 batch 2 the preparation runs none of
//     the upstream guards (the sample approvals, CAT, POL, STL's credit): they lock rows of other
//     contexts FOR SHARE, which a transaction does only after it locked its own root, so they run
//     in the transaction alone; an application one of them refuses after the number was issued
//     leaves the number with the amendment for its next application;
//  4. has POL issue the amendment's number (number.issue as the applying human, NumberIssue v1,
//     R15). POL returns the number a business reference has, so an application that does not
//     commit and is sent again applies with the same number.
//
// An amendment that is not applicable as read takes no number, and the transaction decides: it
// refuses, as it always did — or it finds the amendment applicable after all, because the command
// that approved it committed while this one waited for the order (a decision and an application
// sent at once). That is no refusal and no error: the transaction is rolled back, the command is
// prepared again on what has been committed since, takes its number and applies (ApplyAmendment's
// loop). The transaction stores the number as the amendment becomes applied
// (Amendment.TakeNumber).
func (s Service) ApplyAmendment(ctx context.Context, cmd api.ApplyAmendment) (api.AmendmentReceipt, error) {
	h := &orderCommand{s: s, orderID: cmd.OrderID}
	var in amendmentInputs
	var number string
	// applicable says whether amendment a of order o is one the transaction goes on to apply.
	applicable := func(o *order.Order, a *amendment.Amendment) bool {
		return a != nil && a.Status == amendment.Approved && a.Version == cmd.ExpectedVersion && o.Status == order.Active &&
			!a.Stale(amendment.Order{Status: orderrev.Active, Current: current(o)})
	}
	// apply judges the application on x — the quote root and the order as read, or as locked — at
	// now and applies the amendment to x's order: every check of the command, in its order.
	apply := func(ctx context.Context, exec bentopg.Executor, d authorization.Decision, x *orderCommand, now time.Time) (amendmentApplied, error) {
		var out amendmentApplied
		if err := x.admit(ctx, exec, d, "/args/order_id"); err != nil {
			return out, err
		}
		standings := s.standings(ctx, exec, x.q)
		// The decider's grant first (the authority guard, the first upstream guard in lock order),
		// then CAT and POL.
		if a := x.o.Amendment(cmd.AmendmentID); a != nil && a.Decided != nil {
			if _, err := standings(a.Decided.By.ID); err != nil {
				return out, err
			}
		}
		var upstream []quote.Entry
		if a := x.o.Amendment(cmd.AmendmentID); applicable(x.o, a) {
			var err error
			if x.o.DocumentProfile == string(plugin.ProfileApparel) {
				// An apparel order (order_industry.go): the lines the order has once the amendment is
				// applied need the sample approval the policy requires, for their specification revision,
				// before CAT's SkuGuard. A missing approval the policy lets a person accept goes on with
				// the amendment a reviewer approved; anything else refuses the application.
				samples, err := s.guardOrderSamples(ctx, exec, x.industry, proposalSampleLines(a.Content.Proposal.Lines, "/proposal"), "/args/order_id")
				if err != nil {
					return out, err
				}
				if samples.refusal != nil {
					return out, samples.refusal
				}
			}
			if upstream, err = guardAdopted(ctx, exec, in, now); err != nil {
				return out, err
			}
		}
		upstream = append([]quote.Entry{{Name: "upstream_checked_at", Value: kernel.FormatTimestamp(now)}}, upstream...)
		upstream = append(upstream, quote.Entry{Name: api.GuardCNXTradeCompliance, Value: api.GuardNotCheckedAtApply},
			quote.Entry{Name: api.GuardSTKReservations, Value: api.NotEnabled})
		var err error
		if out.f, err = s.activeFulfilment(ctx, exec, x.o); err != nil {
			return out, err
		}
		if out.f.Source == orderrev.NotWired {
			out.unchecked = append(out.unchecked, api.GuardFULShipments)
		}
		out.a, _, out.diff, err = x.o.ApplyAmendment(cmd.AmendmentID, amendment.Applying{ExpectedVersion: cmd.ExpectedVersion,
			IdempotencyKey: cmd.IdempotencyKey, Fulfilment: out.f, Facts: in.facts, Upstream: upstream, ControlEpoch: x.q.Control.Epoch,
			Guard: func(next *orderrev.Revision) ([]quote.Entry, error) {
				// Next has accepted the proposal. In the transaction the quote root is locked FOR UPDATE,
				// so the ledger sum is the quantity already placed. Credit follows the cap.
				if am := x.o.Amendment(cmd.AmendmentID); am != nil {
					var capErr error
					out.grown, capErr = s.amendmentCap(ctx, exec, x.q, x.o, partialLines(am.Content.Proposal.Lines), "/proposal")
					if capErr != nil {
						return nil, capErr
					}
				}
				c, err := s.amendedCredit(ctx, exec, x.o, next, now)
				if err != nil {
					return nil, err
				}
				if c.unchecked != "" {
					out.unchecked = append(out.unchecked, c.unchecked)
				}
				out.credit = c.entries
				return c.entries, c.refusal
			}}, standings, d.Actor, d.Epoch, now)
		return out, err
	}
	// read loads the quote root and the order as they stand, without locks.
	read := func(ctx context.Context, exec bentopg.Executor) (*orderCommand, error) {
		x := &orderCommand{s: s, orderID: cmd.OrderID, industry: h.industry}
		quoteID, err := postgres.OrderQuote(ctx, exec, scope(ctx), cmd.OrderID)
		if err != nil || quoteID == "" {
			return x, err
		}
		if x.q, err = postgres.LoadOrderRoot(ctx, exec, scope(ctx), quoteID, postgres.NoLock); err != nil {
			return x, err
		}
		x.o, err = postgres.LoadOrder(ctx, exec, scope(ctx), cmd.OrderID, postgres.NoLock)
		return x, err
	}
	h.prepare = func(ctx context.Context) error {
		number, in, h.industry = "", amendmentInputs{}, nil
		// Who asks, first: nothing is read upstream and nothing asked of POL for an order the caller
		// does not see.
		var proposal *orderrev.Proposal
		err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			x, err := read(ctx, exec)
			if err != nil {
				return err
			}
			if err = x.admit(ctx, exec, d, "/args/order_id"); err != nil {
				return err
			}
			if a := x.o.Amendment(cmd.AmendmentID); a != nil {
				proposal = &a.Content.Proposal
			}
			return nil
		})
		if err != nil || proposal == nil {
			return err // an amendment the order does not have: the transaction refuses it
		}
		if in, err = s.amendmentInputs(ctx, cmd.OrderID, *proposal, "/proposal", s.Clock.Now()); err != nil {
			return err
		}
		if h.industry, err = s.orderIndustryOf(ctx, cmd.OrderID); err != nil {
			return err
		}
		// The application on the order as read, as far as it is judged without the locks of other
		// contexts (S7-12 review round): who sees the order, and the amendment approved at the expected
		// version on an active order it is not stale for. The checks that read upstream under a lock
		// (the sample approvals, CAT, POL, the credit) run in the transaction only, where they always
		// ran; an application one of them refuses after the number was issued leaves the number with
		// the amendment for its next application.
		wanted := false
		err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			x, err := read(ctx, exec)
			if err != nil {
				return err
			}
			if err = x.admit(ctx, exec, d, "/args/order_id"); err != nil {
				return err
			}
			wanted = applicable(x.o, x.o.Amendment(cmd.AmendmentID))
			return nil
		})
		if err != nil || !wanted {
			return err // the transaction decides, and takes no number
		}
		number, err = s.issueNumber(ctx, api.CommandApplyAmendment, cmd.IdempotencyKey, polapi.DocumentTypeOrderAmendment,
			api.AmendmentRef(cmd.OrderID, cmd.AmendmentID), "/args/amendment_id")
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		now := s.Clock.Now()
		out, err := apply(ctx, exec, d, h, now)
		if err != nil {
			return action.Outcome{}, err
		}
		if number == "" {
			return action.Outcome{}, errNumberNotPrepared
		}
		a := out.a
		if err = a.TakeNumber(number); err != nil {
			return action.Outcome{}, err
		}
		if len(out.grown) > 0 {
			for i := range out.grown {
				out.grown[i].OrderRevision = h.o.OrderRevision
				out.grown[i].Recorded = quote.Act{By: d.Actor, Epoch: d.Epoch, At: kernel.Instant(now)}
			}
			h.o.Consumption = out.grown
		}
		fields := diffFields(out.diff)
		fields["from_order_revision"], fields["from_order_hash"] = a.Applied.From.Revision, a.Applied.From.Hash
		fields["fulfilment_source"] = out.f.Source
		fields["unchecked_guards"] = joinGuards(out.unchecked)
		// As in OrderActivated: whether and which reservation covers the new revision (PL-12).
		fields["credit_guard"], fields["credit_reservation_id"] = entryValue(out.credit, api.GuardSTLCredit), entryValue(out.credit, api.EvidenceCreditReservation)
		fields["applied_at"] = kernel.FormatTimestamp(a.Applied.Act.At)
		fields["amendment_number"] = a.Number // the amendment's formal number (S7-12)
		return h.saveAmendment(ctx, exec, a, h.amendmentEvent(api.EventOrderAmended, a, fields))
	}
	// Prepared again when the transaction found the amendment applicable and the preparation had
	// not (errNumberNotPrepared): the command that made it applicable has committed by then — the
	// transaction waited for it on the order — so the second preparation reads it applicable. A
	// third finding is not expected; it is answered as the conflict a caller retries on.
	for attempt := 1; ; attempt++ {
		r, err := s.runAmendment(ctx, api.CommandApplyAmendment, cmd.IdempotencyKey, cmd.OrderID, "", cmd, cmd.Validate(), h, cmd.AmendmentID)
		if !errors.Is(err, errNumberNotPrepared) {
			return r, err
		}
		if attempt == 3 {
			conflict := kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
			if auditErr := s.Ledger.AuditRejected(ctx, api.CommandApplyAmendment, cmd.OrderID, kernel.CodeVersionConflict); auditErr != nil {
				return api.AmendmentReceipt{}, errors.Join(conflict, auditErr)
			}
			return api.AmendmentReceipt{}, conflict
		}
	}
}

// partialLines is a proposal's lines as the cap reads them, in proposal order.
func partialLines(lines []orderrev.ProposedLine) []order.PartialLine {
	out := make([]order.PartialLine, len(lines))
	for i, l := range lines {
		out[i] = order.PartialLine{LineID: l.LineID, Quantity: l.Quantity}
	}
	return out
}

// amendmentCap is the ledger rows an amendment of a multi_order order would append, or the
// refusal when the increase does not fit. The quote root is locked FOR UPDATE by the caller.
// A quote that is not multi_order, and an order that is not, change nothing.
func (s Service) amendmentCap(ctx context.Context, exec bentopg.Executor, q *quote.Quote, o *order.Order, lines []order.PartialLine, path string) ([]order.Consumption, error) {
	if o == nil || q == nil || o.Slot != quote.SlotMultiOrder {
		return nil, nil
	}
	rev := q.Revision(o.Source.Revision)
	if rev == nil || rev.Seal == nil {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, path, "")
	}
	doc, err := quote.ParseCommercial(rev.Seal.Commercial, rev.Seal.BusinessHash)
	if err != nil {
		return nil, err
	}
	if doc.Data.ConversionMode != quote.ModeMultiOrder {
		return nil, nil
	}
	consumed, err := postgres.ConsumedQuantities(ctx, exec, scope(ctx), o.Source.QuoteID)
	if err != nil {
		return nil, err
	}
	own, err := postgres.ConsumedByOrder(ctx, exec, scope(ctx), o.ID)
	if err != nil {
		return nil, err
	}
	return order.AmendmentConsumption(doc, lines, consumed, own, path)
}

// current is the order's current revision for a staleness check, nil when it cannot be read (the
// command refuses then).
func current(o *order.Order) *orderrev.Revision {
	r, err := o.Revision()
	if err != nil {
		return nil
	}
	return r
}

// WithdrawAmendment withdraws a draft or pending amendment (order.amendment.withdraw).
func (s Service) WithdrawAmendment(ctx context.Context, cmd api.WithdrawAmendment) (api.AmendmentReceipt, error) {
	h := &orderCommand{s: s, orderID: cmd.OrderID}
	proofs := evidence(cmd.Evidence)
	var readable map[string]bool
	h.prepare = func(ctx context.Context) error {
		var err error
		readable, err = s.readEvidence(ctx, evidenceIDs(proofs))
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := h.admit(ctx, exec, d, "/args/order_id"); err != nil {
			return action.Outcome{}, err
		}
		a, err := h.o.WithdrawAmendment(cmd.AmendmentID, cmd.ExpectedVersion, quote.Act{By: d.Actor, Epoch: d.Epoch, At: s.Clock.Now(),
			Reason: cmd.Reason, Evidence: proofs})
		if err != nil {
			return action.Outcome{}, err
		}
		if err = checkCited(proofs, readable, "/args/evidence"); err != nil {
			return action.Outcome{}, err
		}
		return h.saveAmendment(ctx, exec, a, h.amendmentEvent(api.EventOrderAmendmentWithdrawn, a, nil))
	}
	return s.runAmendment(ctx, api.CommandWithdrawAmendment, cmd.IdempotencyKey, cmd.OrderID, cmd.Reason, cmd, cmd.Validate(), h, cmd.AmendmentID)
}

// runAmendment runs an amendment command and completes its receipt from the stored order.
func (s Service) runAmendment(ctx context.Context, name, key, orderID, reason string, req api.Command, validation error, h *orderCommand,
	amendmentID string) (api.AmendmentReceipt, error) {
	res, err := s.run(ctx, action.Command{Name: name, IdempotencyKey: key, ObjectID: orderID, Reason: reason}, req, validation, h)
	if err != nil {
		return api.AmendmentReceipt{}, err
	}
	out := api.AmendmentReceipt{Receipt: res, AmendmentID: amendmentID}
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		o, err := postgres.LoadOrder(ctx, exec, scope(ctx), res.ObjectID, postgres.NoLock)
		if err != nil || o == nil {
			return err
		}
		out.OrderRevision, out.OrderHash, out.OrderStatus, out.OrderRowVersion = o.OrderRevision, o.OrderHash, string(o.Status), o.RowVersion
		if a := o.Amendment(amendmentID); a != nil {
			out.AmendmentHash, out.BaseRevision, out.BaseHash = a.Hash, a.Content.Base.Revision, a.Content.Base.Hash
		}
		return nil
	})
	return out, err
}

// amendmentViews are the order's later revisions, amendments, their commit evidence and end as the
// reads show them.
func amendmentViews(o *order.Order, v *api.OrderView) {
	v.SnapshotHash = o.SnapshotHash
	if o.OrderRevision > 1 {
		if r, err := o.Revision(); err == nil {
			v.CurrentRevision = string(r.Document)
		}
	}
	for _, r := range o.Revisions {
		v.Revisions = append(v.Revisions, api.OrderRevisionView{OrderRevision: r.Revision, OrderHash: r.Hash, PreviousHash: r.PreviousHash,
			AmendmentID: r.AmendmentID, AmendmentHash: r.AmendmentHash, RowVersion: r.RowVersion, At: r.At})
	}
	st := amendment.Order{Status: orderrev.Status(o.Status), Current: current(o)}
	for _, a := range o.Amendments {
		doc, _ := a.Document()
		av := api.OrderAmendmentView{AmendmentID: a.ID, Number: a.Number, Version: a.Version, Status: string(a.Status), BaseRevision: a.Content.Base.Revision,
			BaseHash: a.Content.Base.Hash, AmendmentHash: a.Hash, Content: string(doc), Preparers: a.Preparers(), OpenItems: a.OpenItems(),
			Stale: a.Stale(st)}
		if x := a.Submitted; x != nil {
			av.SubmittedBy, av.SubmittedAt = x.By, x.At
		}
		if x := a.Decided; x != nil {
			av.DecidedBy, av.DecidedAt, av.Reason = x.By, x.At, x.Reason
		}
		if x := a.Applied; x != nil {
			av.AppliedBy, av.AppliedAt, av.AppliedRevision = x.Act.By, x.Act.At, x.To.Revision
		}
		if x := a.Withdrawn; x != nil {
			av.WithdrawnBy, av.WithdrawnAt, av.WithdrawReason = x.By, x.At, x.Reason
		}
		v.Amendments = append(v.Amendments, av)
	}
	for _, c := range o.AmendmentCommits {
		entries := map[string]string{}
		for _, e := range c.Entries {
			entries[e.Name] = e.Value
		}
		doc, _ := c.EntriesJSON()
		v.AmendmentCommits = append(v.AmendmentCommits, api.OrderCommitView{IdempotencyKey: c.IdempotencyKey, OrderRevision: c.OrderRevision,
			OrderHash: c.OrderHash, AuthorityEpoch: c.AuthorityEpoch, ControlEpoch: c.ControlEpoch, RowVersion: c.RowVersion, CommittedBy: c.By,
			CommittedAt: c.At, Entries: entries, EntriesSHA256: quote.Hash(doc)})
	}
	if e := o.End; e != nil {
		ev := &api.OrderEndView{Command: e.Command, Status: string(e.Status), OrderRevision: e.OrderRevision, OrderHash: e.OrderHash,
			FulfilmentSource: e.Fulfilment, DownstreamSource: e.Downstream, EndedBy: e.Act.By, EndedAt: e.Act.At, Reason: e.Act.Reason,
			Evidence: apiEvidence(e.Act.Evidence), RowVersion: e.RowVersion}
		for _, l := range e.Lines {
			ev.Lines = append(ev.Lines, api.OrderEndLine(l))
		}
		v.End = ev
	}
}

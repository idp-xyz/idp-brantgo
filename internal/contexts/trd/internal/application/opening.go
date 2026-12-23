package application

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/calc"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/order"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The opening orders (F11, baseline 11.2; TRD-INV-027; api/opening.go): order.opening.record,
// order.opening.decide and the check of the first.
//
// Lock order: an opening order converts no quote, so its commands lock a root of its own FOR UPDATE
// first (order.OpeningRootID), which holds who sees it and its object control as a quote's root does, then
// the order, then the authority guard; order.opening.decide then calls the upstream guards of
// order.activate that judge the order itself, in context code order: CAT SampleGuard (apparel) and
// SkuGuard, CNX TradeComplianceGuard, POL ConfigGuard, PTY AddressRoleGuard and PartyScreeningGuard, STL
// CreditGuard. CST and INQ are not asked: nothing of the order was costed or requested here.

// CommandCheckOpeningOrder is the audited check of order.opening.record.
const CommandCheckOpeningOrder = "order.opening.record.check"

// openingOrderOf is the domain's opening order of a record command, in the scope sc.
func openingOrderOf(cmd api.RecordOpeningOrder, sc kernel.Scope) orderrev.OpeningOrder {
	o := orderrev.OpeningOrder{Scope: orderrev.Scope{Tenant: string(sc.Tenant), Company: string(sc.Company)}, OrderID: cmd.OrderID,
		Number: cmd.OldNumber, ContractDate: cmd.ContractDate, Evidence: evidence(cmd.Evidence), Issuer: ref(cmd.IssuerRef),
		Customer: quote.PartyRef{PartyID: cmd.CustomerRef.PartyID, Revision: cmd.CustomerRef.Revision},
		Contact:  quote.ContactRef{ContactID: cmd.ContactRef.ContactID, RowVersion: cmd.ContactRef.RowVersion}, Currency: ref(cmd.CurrencyRef),
		Terms: termsOf(cmd.Terms), LegalTermsRef: optRef(cmd.LegalTermsRef)}
	o.Cutoff, _ = kernel.ParseTimestamp(cmd.CutoffAt)
	for _, a := range cmd.CustomerAddressRefs {
		o.Addresses = append(o.Addresses, quote.AddressRef{PartyID: a.PartyID, PartyRevision: a.PartyRevision, AddressID: a.AddressID})
	}
	for _, l := range cmd.Lines {
		o.Lines = append(o.Lines, orderrev.OpenLine{ContractQuantity: l.ContractQuantity, ShippedQuantity: l.ShippedQuantity,
			ProposedLine: orderrev.ProposedLine{LineID: l.LineID, Sku: quote.SkuRef{SkuID: l.Sku.SkuID, SpecRevision: l.Sku.SpecRevision},
				Unit: ref(l.UnitRef), Conversion: optRef(l.ConversionRef), UnitPrice: l.UnitPrice, PriceBasisQuantity: l.PriceBasisQuantity,
				DiscountRatio: l.DiscountRatio, TaxApplication: ref(l.TaxApplicationRef)}})
	}
	for _, c := range cmd.Charges {
		o.Charges = append(o.Charges, orderrev.OpenCharge{ChargeID: c.ChargeID, FeeCategory: ref(c.FeeCategoryRef), ObligationKey: c.ObligationKey,
			Amount: c.Amount, Inclusion: c.Inclusion, IncludedLineID: c.IncludedLineID, TaxApplication: ref(c.TaxApplicationRef)})
	}
	for _, p := range cmd.PaymentPlan {
		o.Payments = append(o.Payments, orderrev.OpenPayment{StageID: p.StageID, AmountMinor: p.AmountMinor})
	}
	if a := cmd.Analysis; a != nil {
		o.Analysis = &orderrev.OpeningAnalysis{ComparisonCurrency: ref(a.ComparisonCurrencyRef), FXRate: optRef(a.FXRateRef)}
	}
	return o
}

// opened is what a record command was judged to be before its transaction: revision 1 of the order, or
// the problems that stand in its way, and the document profile. computed is the revision as far as it
// could be formed, also when something else stands in the way: a source nobody registered yet.
type opened struct {
	revision *orderrev.Revision
	computed *orderrev.Revision
	problems []error
	profile  plugin.DocumentProfile
}

// open resolves every reference of cmd, each context in a transaction of its own, and forms the
// order's revision 1 (orderrev.Settle, orderrev.Open).
func (s Service) open(ctx context.Context, cmd api.RecordOpeningOrder) (opened, error) {
	p, err := identity.FromContext(ctx)
	if err != nil {
		return opened{}, err
	}
	at := kernel.Instant(s.Clock.Now())
	o := openingOrderOf(cmd, p.Scope)
	out := opened{}
	if out.profile, err = plugin.Canonical(cmd.DocumentProfile, "/args/document_profile"); err != nil {
		return opened{}, err
	}
	d := quote.Data{Customer: &o.Customer, Contact: &o.Contact, Addresses: o.Addresses, Evidence: o.Evidence}
	for _, l := range o.Lines {
		d.Lines = append(d.Lines, quote.Line{Sku: l.Sku})
	}
	f, err := s.facts(ctx, d, at)
	if err != nil {
		return opened{}, err
	}
	var refs []quote.Ref
	for _, x := range o.Fields("/args") {
		refs = append(refs, x.Ref)
	}
	if a := o.Analysis; a != nil {
		refs = append(refs, a.ComparisonCurrency)
		if a.FXRate != nil {
			refs = append(refs, *a.FXRate)
		}
	}
	if err = s.configs(ctx, refs, at, &f); err != nil {
		return opened{}, err
	}
	problems := o.Settle(f.Facts, "/args")
	facts := orderrev.OpeningFacts{At: at}
	more, err := s.openingFacts(ctx, o, f, at, &facts)
	if err != nil {
		return opened{}, err
	}
	revision, found := orderrev.Open(o, facts, "/args")
	out.problems, out.computed = orderrev.Problems(append(problems, more...), found), revision
	if len(out.problems) == 0 {
		out.revision = revision
	}
	return out, nil
}

// openingFacts completes facts, what orderrev.Open computes o with, from what the owners said (f), POL's
// unit conversions and PTY's addresses, and returns the problems it finds: a conversion that does not
// convert, a notify party that does not serve, an analysis currency or rate POL does not know.
func (s Service) openingFacts(ctx context.Context, o orderrev.OpeningOrder, f facts, at time.Time, facts *orderrev.OpeningFacts) ([]error, error) {
	var problems []error
	data := func(r quote.Ref) polapi.ConfigData { return f.configs[polRef(r)].Data }
	facts.Units, facts.Measures = map[string]calc.Unit{}, map[orderrev.Measure]orderrev.Measurement{}
	facts.Taxes, facts.Fees = map[quote.Ref]*calc.TaxApplication{}, map[quote.Ref]*calc.FeeCategory{}
	if c := data(o.Currency).Currency; c != nil {
		facts.Currency, _ = kernel.NewCurrency(c.Code, c.MinorUnits)
	}
	if t := data(o.Terms.PaymentTerms).PaymentTerms; t != nil {
		facts.Stages = stageFacts(t)
	}
	tax := func(r quote.Ref) {
		if t := data(r).TaxApplication; t != nil {
			if fact := taxFact(r, t, f.configs[t.TaxProfile].Data.TaxProfile); fact != nil {
				facts.Taxes[r] = fact
			}
		}
	}
	for i, l := range o.Lines {
		if u := data(l.Unit).Unit; u != nil {
			facts.Units[l.Unit.ID] = calc.Unit{Code: u.Code, Precision: u.Precision}
		}
		tax(l.TaxApplication)
		measure := orderrev.Measure{Sku: l.Sku, Unit: l.Unit.ID}
		if l.Conversion == nil {
			facts.Measures[measure] = orderrev.Measurement{CostUnit: l.Unit.ID}
			continue
		}
		x, err := s.Upstream.Configs.LookupUnitConversion(ctx, polapi.UnitQuery{Conversion: polRef(*l.Conversion), SkuID: l.Sku.SkuID,
			SpecRevision: l.Sku.SpecRevision, At: at})
		if _, refused := kernel.AsRejection(err); refused {
			problems = append(problems, moved(err, "/", index("/args/lines", i)+"/conversion_ref"))
			continue
		}
		if err != nil {
			return nil, err
		}
		facts.Units[string(x.To)] = calc.Unit{Code: string(x.To), Precision: x.ToPrecision}
		facts.Measures[measure] = conversionFact(*l.Conversion, l.Sku, x)
	}
	for _, c := range o.Charges {
		if x := data(c.FeeCategory).FeeCategory; x != nil {
			facts.Fees[c.FeeCategory] = &calc.FeeCategory{Ref: quote.CalcRef(c.FeeCategory), Side: x.Side, Inclusion: x.Inclusion}
		}
		tax(c.TaxApplication)
	}
	if a := o.Analysis; a != nil {
		if data(a.ComparisonCurrency).Currency == nil {
			problems = append(problems, kernel.Reject(kernel.CodeReferenceInvalid, "/args/analysis/comparison_currency_ref", "No currency with this ID and revision"))
		}
		if a.FXRate != nil {
			x := data(*a.FXRate).FXRate
			if x == nil {
				problems = append(problems, kernel.Reject(kernel.CodeReferenceInvalid, "/args/analysis/fx_rate_ref", "No fx_rate with this ID and revision"))
			} else {
				rate, err := kernel.ParseDecimal(x.Rate, kernel.FactorFormat)
				if err != nil {
					return nil, err
				}
				facts.FX = &orderrev.StatedRate{From: x.FromCurrency, To: x.ToCurrency, Purpose: x.Purpose, Rate: rate}
			}
		}
	}
	seal, more, err := s.openingSeal(ctx, o, data(o.Terms.TradeTerms).TradeTerms)
	facts.Seal = seal
	return append(problems, more...), err
}

// openingSeal resolves what revision 1 of o seals of its trade terms and parties (S5R-D35, D40): the
// Incoterm and edition of trade, the countries of the customer's addresses and the notify party, which
// must be current.
func (s Service) openingSeal(ctx context.Context, o orderrev.OpeningOrder, trade *polapi.TradeTerms) (*orderrev.SealFacts, []error, error) {
	var refs []ptyapi.AddressRoleRef
	for _, a := range o.Addresses {
		refs = append(refs, ptyRef(a))
	}
	n := o.Terms.NotifyParty
	if n != nil {
		refs = append(refs, ptyRef(*n))
	}
	got, err := s.resolveAddresses(ctx, refs)
	if err != nil {
		return nil, nil, err
	}
	seal := &orderrev.SealFacts{TradeTerms: o.Terms.TradeTerms, Countries: map[string]string{}}
	if trade != nil {
		seal.Incoterm, seal.Edition = trade.Incoterm, trade.Edition
	}
	for _, a := range o.Addresses {
		seal.Countries[a.AddressID] = got[ptyRef(a)].Country
	}
	if n == nil {
		return seal, nil, nil
	}
	const path = "/args/terms/notify_party_ref"
	x, ok := got[ptyRef(*n)]
	if !ok {
		return seal, []error{kernel.Reject(kernel.CodeReferenceInvalid, path, "No such address that you may see")}, nil
	}
	if err := x.Check(path); err != nil {
		return seal, []error{err}, nil //nolint:nilerr // it is one of the problems
	}
	seal.Notify = &orderrev.NotifyFact{Ref: *n, Role: x.Role, Address: x.Address, Country: x.Country}
	return seal, nil, nil
}

// openingHere judges, on TRD's own rows, what stands in the way of recording cmd: its order ID is taken
// (BUSINESS_KEY_CONFLICT), the old order is in Brant already (OPENING_ORDER_DUPLICATE), a line does not
// belong on a document of its profile (DOCUMENT_PROFILE_MISMATCH, asked of CAT) or the apparel plugin
// is not active.
func (s Service) openingHere(ctx context.Context, exec bentopg.Executor, cmd api.RecordOpeningOrder, profile plugin.DocumentProfile, taken bool,
	d authorization.Decision) ([]error, error) {
	var problems []error
	if taken {
		problems = append(problems, kernel.RejectAs(api.CodeBusinessKeyConflict, kernel.CategoryConflict, "/args/order_id", "Another order has this ID"))
	}
	id, err := postgres.OpeningOf(ctx, exec, scope(ctx), cmd.CustomerRef.PartyID, cmd.OldNumber)
	if err != nil {
		return nil, err
	}
	if id != "" {
		root, err := postgres.LoadRoot(ctx, exec, scope(ctx), order.OpeningRootID(id))
		if err != nil {
			return nil, err
		}
		problems = append(problems, duplicate(id, root != nil && d.Sees(root.OwnerActor, root.OwnerTeam)))
	}
	skus := make([]string, len(cmd.Lines))
	for i, l := range cmd.Lines {
		skus[i] = l.Sku.SkuID
	}
	misfits, err := skusOfOtherProfile(ctx, exec, skus, profile)
	if err != nil {
		return nil, err
	}
	for _, i := range misfits {
		problems = append(problems, plugin.ProfileMismatch(index("/args/lines", i)+"/sku_ref"))
	}
	if profile == plugin.ProfileApparel {
		if _, err := s.industryActive(ctx, exec, quote.StageFreeze, "/args/document_profile"); err != nil {
			if _, refused := kernel.AsRejection(err); !refused {
				return nil, err
			}
			problems = append(problems, err)
		}
	}
	return problems, nil
}

// duplicate refuses an old order that is in Brant already as order id, which it names to a caller who
// sees it.
func duplicate(id string, seen bool) error {
	reason := "An order of this customer with this number was brought in already"
	if seen {
		reason += ": order " + id + "; cancel that one first if it is wrong"
	}
	return kernel.RejectAs(api.CodeOpeningOrderDuplicate, kernel.CategoryConflict, "/args/old_number", reason)
}

// allOf is one rejection of every problem: the code of the first, and each at its path, with its own
// code in the reason when it is another. Nil for none; an error that is no rejection is returned alone.
func allOf(problems []error) error {
	var out *kernel.Rejection
	for _, err := range problems {
		rej, ok := kernel.AsRejection(err)
		switch {
		case !ok:
			return err
		case out == nil:
			first := *rej
			first.Fields = slices.Clone(rej.Fields)
			out = &first
			continue
		}
		for _, f := range rej.Fields {
			if rej.Code != out.Code && f.Reason != rej.Code {
				f = kernel.RejectAs(rej.Code, rej.Category, f.Path, rej.Code+": "+f.Reason).Fields[0]
			}
			out.Fields = append(out.Fields, f)
		}
	}
	if out == nil {
		return nil
	}
	return out
}

// RecordOpeningOrder records an open order of the old system as a draft order with its review open
// (order.opening.record). What it decides, it decides on the order's own root and the unique old number;
// the recorder owns the order, as whoever saves a quote owns the quote.
func (s Service) RecordOpeningOrder(ctx context.Context, cmd api.RecordOpeningOrder) (api.OrderReceipt, error) {
	h := &orderCommand{s: s, orderID: cmd.OrderID, reviewID: cmd.ReviewID, quoteID: order.OpeningRootID(cmd.OrderID), preparing: true, opening: true}
	var in opened
	h.prepare = func(ctx context.Context) error {
		var err error
		in, err = s.open(ctx, cmd)
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		here, err := s.openingHere(ctx, exec, cmd, in.profile, h.o != nil, d)
		if err != nil {
			return action.Outcome{}, err
		}
		if err = allOf(append(here, in.problems...)); err != nil {
			return action.Outcome{}, err
		}
		now := s.Clock.Now()
		if h.o, err = order.RecordOpening(in.revision, string(in.profile), cmd.ReviewID, d.Actor, d.Epoch, now); err != nil {
			return action.Outcome{}, err
		}
		h.q = quote.New(order.OpeningRootID(cmd.OrderID), d.Actor.ID, d.Team)
		h.q.RootVersion, h.q.DocumentProfile = 1, string(in.profile)
		out, err := h.save(ctx, exec, string(h.o.Status), h.event(api.EventOrderPrepared, map[string]any{"review_id": cmd.ReviewID,
			"contract_date": h.o.Old.ContractDate, "cutoff_at": kernel.FormatTimestamp(h.o.Old.CutoffAt), "customer_party_id": cmd.CustomerRef.PartyID,
			"customer_revision": cmd.CustomerRef.Revision}))
		if errors.Is(err, postgres.ErrOpeningTwice) {
			return action.Outcome{}, duplicate("", false) // recorded by another command since openingHere read
		}
		return out, err
	}
	res, err := s.run(ctx, action.Command{Name: api.CommandRecordOpeningOrder, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.OrderID}, cmd,
		cmd.Validate(), h)
	if err != nil {
		return api.OrderReceipt{}, err
	}
	return s.orderReceipt(ctx, res, cmd.ReviewID)
}

// CheckOpeningOrder says what order.opening.record would answer to cmd now (api.OpeningOrderChecks): the
// problems the command would refuse with, one by one, or the amounts and the payment plan the order
// would have. It takes no lock and writes the audit entry only. Its idempotency key is not judged.
func (s Service) CheckOpeningOrder(ctx context.Context, cmd api.RecordOpeningOrder) (api.OpeningOrderCheck, error) {
	cmd.IdempotencyKey = checkKey
	if err := s.authorizeCheck(ctx, CommandCheckOpeningOrder, cmd.OrderID); err != nil {
		return api.OpeningOrderCheck{}, err
	}
	out := api.OpeningOrderCheck{OrderID: cmd.OrderID}
	in := opened{}
	malformed := cmd.Validate()
	if malformed == nil {
		var err error
		if in, err = s.open(ctx, cmd); err != nil {
			return api.OpeningOrderCheck{}, s.rejectedAs(ctx, CommandCheckOpeningOrder, cmd.OrderID, err)
		}
	}
	var problems []error
	err := s.Ledger.Read(ctx, CommandCheckOpeningOrder, cmd.OrderID, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		out.CheckedAt = kernel.Instant(s.Clock.Now())
		if malformed != nil {
			problems = []error{malformed}
			return nil //nolint:nilerr // it is the answer
		}
		o, err := postgres.LoadOrder(ctx, exec, scope(ctx), cmd.OrderID, postgres.NoLock)
		if err != nil {
			return err
		}
		here, err := s.openingHere(ctx, exec, cmd, in.profile, o != nil, d)
		problems = append(here, in.problems...)
		return err
	})
	if err != nil {
		return api.OpeningOrderCheck{}, err
	}
	for _, err := range problems {
		rej, ok := kernel.AsRejection(err)
		if !ok {
			return api.OpeningOrderCheck{}, err
		}
		for _, f := range rej.Fields {
			out.Problems = append(out.Problems, api.OpeningProblem{Code: rej.Code, Path: f.Path, Reason: f.Reason})
		}
	}
	out.Recordable = len(out.Problems) == 0
	r := in.computed
	if r == nil {
		return out, nil
	}
	currencies, err := configsOf(ctx, s, []api.ConfigRef{apiRef(r.Currency)}, func(d polapi.ConfigData) *polapi.Currency { return d.Currency })
	if err != nil {
		return api.OpeningOrderCheck{}, err
	}
	if c, ok := currencies[apiRef(r.Currency)]; ok {
		out.Currency, out.MinorUnits = c.Code, &c.MinorUnits
	}
	out.NetMinor, out.TaxMinor, out.PayableMinor = r.Amounts.Net, r.Amounts.Tax, r.Amounts.Payable
	for _, l := range r.Lines {
		a, _ := r.LineAmounts(l.LineID)
		out.Lines = append(out.Lines, api.OpeningLineAmount{LineID: l.LineID, OpenQuantity: l.Quantity, PayableMinor: a.PayableMinor})
	}
	out.PaymentPlan, _, err = paymentPlan(r)
	return out, err
}

// errOwnRowsPass stops order.opening.decide's preparation where the upstream guards would begin: what TRD
// judges on its own rows lets the approval through.
var errOwnRowsPass = errors.New("trd: the opening order's own rows pass")

// DecideOpeningOrder approves an opening order, which makes it active, or rejects and so cancels it
// (order.opening.decide). An approval takes the order's number from POL before the transaction, once
// TRD's own rows let it through, as order.activate does.
func (s Service) DecideOpeningOrder(ctx context.Context, cmd api.DecideOpeningOrder) (api.OrderReceipt, error) {
	h := &orderCommand{s: s, orderID: cmd.OrderID, reviewID: cmd.ReviewID}
	decision := order.Decision{ReviewID: cmd.ReviewID, OrderHash: cmd.OrderHash, Approve: cmd.Decision == api.DecisionApprove,
		Reason: cmd.Reason, Evidence: evidence(cmd.Evidence)}
	for _, r := range cmd.RiskAcknowledgements {
		decision.Acknowledged = append(decision.Acknowledged, order.Risk{Path: r.Path, Code: r.Code, Detail: r.Detail})
	}
	var readable map[string]bool
	var contact *order.Risk
	var number string
	decide := func(ctx context.Context, exec bentopg.Executor, d authorization.Decision, x *orderCommand,
		upstream func() (order.Activation, error), now time.Time) (*order.Review, *order.Commit, error) {
		if err := x.admit(ctx, exec, d, "/args/order_id"); err != nil {
			return nil, nil, err
		}
		if err := x.o.Check(cmd.ExpectedVersion); err != nil {
			return nil, nil, err
		}
		own, err := s.Ledger.Authorizer.Qualify(ctx, exec, d.Actor.ID)
		if err != nil {
			return nil, nil, err
		}
		if !own.Holds(order.PermissionRead) { // a reviewer reads what it approves now, as order.review.decide asks
			return nil, nil, kernel.Reject(kernel.CodePermissionDenied, "/", "")
		}
		if err := checkCited(decision.Evidence, readable, "/args/evidence"); err != nil {
			return nil, nil, err
		}
		if _, err := x.o.Verify(scope(ctx), "/args/order_id"); err != nil {
			return nil, nil, err
		}
		return x.o.DecideOpening(decision, d.Actor, d.Epoch, upstream, now)
	}
	h.prepare = func(ctx context.Context) error {
		number, contact = "", nil
		var err error
		if readable, err = s.readEvidence(ctx, evidenceIDs(decision.Evidence)); err != nil || !decision.Approve {
			return err
		}
		if contact, err = s.openingContact(ctx, cmd.OrderID); err != nil {
			return err
		}
		err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			x, err := s.readOrder(ctx, exec, cmd.OrderID)
			if err != nil {
				return err
			}
			_, _, err = decide(ctx, exec, d, x, func() (order.Activation, error) { return order.Activation{}, errOwnRowsPass }, s.Clock.Now())
			return err
		})
		if !errors.Is(err, errOwnRowsPass) {
			return err
		}
		number, err = s.issueNumber(ctx, api.CommandDecideOpeningOrder, cmd.IdempotencyKey, polapi.DocumentTypeOrder, cmd.OrderID, "/args/order_id")
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		now := s.Clock.Now()
		var up upstreamFound
		r, c, err := decide(ctx, exec, d, h, func() (order.Activation, error) {
			var err error
			if up, err = s.openingUpstream(ctx, exec, h, contact, now); err == nil {
				err = up.refusal
			}
			return order.Activation{IdempotencyKey: cmd.IdempotencyKey, Risks: up.risks, Upstream: up.entries, ControlEpoch: h.q.Control.Epoch}, err
		}, now)
		if err != nil {
			return action.Outcome{}, err
		}
		fields := map[string]any{"review_id": r.ID, "reviewer_id": r.Decided.By.ID}
		if c == nil {
			fields["decision"], fields["conversion_slot"] = cmd.Decision, h.o.Slot
			return h.save(ctx, exec, string(h.o.Status), h.event(api.EventOrderCancelled, fields))
		}
		if err = h.o.TakeNumber(number); err != nil {
			return action.Outcome{}, err
		}
		fields["order_number"], fields["risks_acknowledged"] = h.o.Number, len(up.risks)
		fields["unchecked_guards"] = joinGuards(up.unchecked)
		fields["credit_guard"], fields["credit_reservation_id"] = entryValue(up.entries, api.GuardSTLCredit), entryValue(up.entries, api.EvidenceCreditReservation)
		fields["activated_at"] = kernel.FormatTimestamp(c.At)
		return h.save(ctx, exec, string(h.o.Status), h.event(api.EventOrderActivated, fields))
	}
	res, err := s.run(ctx, action.Command{Name: api.CommandDecideOpeningOrder, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.OrderID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), h)
	if err != nil {
		return api.OrderReceipt{}, err
	}
	return s.orderReceipt(ctx, res, cmd.ReviewID)
}

// readOrder reads order id and its root without a lock; both are nil for an unknown order.
func (s Service) readOrder(ctx context.Context, exec bentopg.Executor, id string) (*orderCommand, error) {
	x := &orderCommand{s: s, orderID: id}
	root, err := postgres.OrderQuote(ctx, exec, scope(ctx), id)
	if err != nil || root == "" {
		return x, err
	}
	if x.q, err = postgres.LoadOrderRoot(ctx, exec, scope(ctx), root, postgres.NoLock); err != nil {
		return x, err
	}
	x.o, err = postgres.LoadOrder(ctx, exec, scope(ctx), id, postgres.NoLock)
	return x, err
}

// checkOpening answers CheckOrder for opening order h.o: Risks are what an approval has to acknowledge
// now, and Activatable says that, with them acknowledged, nothing else stands in its way. reviewID is the
// open review an approval would name; without it the order is not activatable, as with order.activate.
func (s Service) checkOpening(ctx context.Context, exec bentopg.Executor, h *orderCommand, reviewID string, contact *order.Risk, now time.Time,
	v *api.OrderCheck) error {
	err := h.o.CheckDraft()
	if r := h.o.Review(reviewID); err == nil && reviewID != "" && (r == nil || r.Status != order.ReviewOpen) {
		err = api.Reject(api.CodeOrderReviewImmutable, "/args/review_id")
	}
	if err == nil {
		_, err = h.o.Verify(scope(ctx), "/args/order_id")
	}
	if err == nil {
		var found upstreamFound
		if found, err = s.openingUpstream(ctx, exec, h, contact, now); err == nil {
			v.Risks, v.Unchecked, err = apiRisks(found.risks), found.unchecked, found.refusal
			v.Unacknowledged = v.Risks // the review of an opening order acknowledges them with its decision
		}
	}
	if rej, ok := kernel.AsRejection(err); ok {
		v.Code, v.Path = rej.Code, rej.Fields[0].Path
		return nil
	}
	v.Activatable = err == nil && reviewID != ""
	return err
}

// openingContact asks PTY, before the transaction, about the contact of opening order id: a risk when it
// is no longer the confirmed contact the order binds. No guard of PTY holds a contact.
func (s Service) openingContact(ctx context.Context, id string) (*order.Risk, error) {
	o, _, err := s.orderOf(ctx, id)
	if err != nil || o == nil || o.Old == nil {
		return nil, err
	}
	r, err := o.Revision()
	if err != nil {
		return nil, nil //nolint:nilerr // the transaction refuses a snapshot that is not intact
	}
	var f quote.Facts
	if err = s.parties(ctx, quote.Data{Contact: &r.Contact}, &f); err != nil {
		return nil, err
	}
	if rej, stale := kernel.AsRejection(f.CheckContact(r.Contact, r.Customer, "/contact_ref")); stale {
		return &order.Risk{Path: "/contact_ref", Code: rej.Code}, nil
	}
	return nil, nil
}

// openingUpstream runs the upstream guards of an opening order's activation on its revision, in context
// code order, each locking its rows until the order commits. A lapse since the recording is a risk,
// at the member of the order's document; a missing sample approval, trade compliance that is not clear, a
// party not screened clear and a credit portion no reservation covers are refusals (found.refusal, the
// first).
func (s Service) openingUpstream(ctx context.Context, exec bentopg.Executor, h *orderCommand, contact *order.Risk, now time.Time) (upstreamFound, error) {
	const path = "/args/order_id"
	var found upstreamFound
	r, err := h.o.Revision()
	if err != nil {
		return found, err
	}
	need, err := orderrev.NeedOf(r.Amounts.Payments)
	if err != nil {
		return found, err
	}
	lapsed := func(refusal error, detail string) error {
		if rej, ok := kernel.AsRejection(refusal); ok {
			found.risks = append(found.risks, order.Risk{Path: rej.Fields[0].Path, Code: rej.Code, Detail: detail})
			return nil
		}
		return refusal
	}
	if h.o.DocumentProfile == string(plugin.ProfileApparel) {
		lines, err := orderSampleLines(h.o)
		if err != nil {
			return found, err
		}
		samples, err := s.guardOrderSamples(ctx, exec, nil, lines, path)
		if err != nil {
			return found, err
		}
		found.refusal = samples.refusal
	}
	skus := make([]quote.SkuRef, len(r.Lines))
	for i, l := range r.Lines {
		skus[i] = l.Sku
	}
	if err = guardSpecs(ctx, exec, skus, "", lapsed); err != nil {
		return found, err
	}
	o := OrderRevisionRef{OrderID: h.o.ID, OrderRevision: h.o.OrderRevision, OrderHash: h.o.OrderHash}
	if err = found.record(s.compliance(ctx, exec, o, now, path)); err != nil {
		return found, err
	}
	paths := map[quote.Ref]string{}
	for _, x := range r.References() {
		if _, ok := paths[x.Ref]; !ok {
			paths[x.Ref] = x.Path
		}
	}
	configs := make([]quote.Dependency, 0, len(paths))
	for ref := range paths {
		configs = append(configs, quote.Dependency{Kind: ref.Kind, ID: ref.ID, Version: ref.Revision})
	}
	slices.SortFunc(configs, func(a, b quote.Dependency) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID), cmp.Compare(a.Version, b.Version))
	})
	if err = guardConfigs(ctx, exec, configs, func(ref quote.Ref) string { return paths[ref] }, now, lapsed); err != nil {
		return found, err
	}
	addresses := map[ptyapi.AddressRoleRef]string{}
	parties := quote.Data{Customer: &r.Customer}
	for i, a := range r.Parties.Customer.Addresses {
		x := quote.AddressRef{PartyID: r.Customer.PartyID, PartyRevision: r.Customer.Revision, AddressID: a.AddressID}
		addresses[ptyRef(x)] = index("/parties/customer/addresses", i)
		parties.Addresses = append(parties.Addresses, x)
	}
	if n := r.Terms.NotifyParty; n != nil {
		if _, ok := addresses[ptyRef(*n)]; !ok {
			addresses[ptyRef(*n)] = "/terms/notify_party_ref"
		}
	}
	if err = guardAddresses(ctx, exec, addresses, lapsed); err != nil {
		return found, err
	}
	if contact != nil {
		found.risks = append(found.risks, *contact)
	}
	if err = s.screen(ctx, exec, parties, "", now, &found); err != nil {
		return found, err
	}
	if err = found.record(s.credit(ctx, exec, o, need, nil, r.Currency.ID, now, path)); err != nil {
		return found, err
	}
	found.entries = append([]quote.Entry{{Name: "upstream_checked_at", Value: kernel.FormatTimestamp(now)}}, found.entries...)
	return found, nil
}

// openingView is what order o, an opening order whose first revision is r, was in the old system.
func openingView(r *orderrev.Revision) *api.OpeningView {
	x := r.Opening
	cutoff, _ := kernel.ParseTimestamp(x.CutoffAt) // written by the domain
	v := &api.OpeningView{OldNumber: x.Number, ContractDate: x.ContractDate, CutoffAt: cutoff, Evidence: apiEvidence(x.Evidence), PaymentPlan: x.PaymentPlan}
	for _, l := range x.Lines {
		v.Lines = append(v.Lines, api.OpeningLineView{LineID: l.LineID, ContractQuantity: l.ContractQuantity, ShippedQuantity: l.ShippedQuantity})
	}
	if a := x.Analysis; a != nil {
		v.Analysis = &api.OpeningAnalysisView{ComparisonCurrencyRef: apiRef(a.ComparisonCurrency), FXRateRef: optAPIRef(a.FXRate), Rate: a.Rate}
	}
	return v
}

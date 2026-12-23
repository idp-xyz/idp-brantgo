package orderrev

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/calc"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The opening order (F11, baseline 11.2; TRD-INV-027): an order signed and partly performed in the
// system a company comes from, brought in for what was still open at the cutoff. Its revision 1 has the
// form of every order revision, brant.opening-order-snapshot/0.1.0, with an opening member in the
// place of the source quote: it is about the remainder — the quantities, the amounts and the payment
// plan are what is left of the contract — and the opening member says what it is the remainder of. An
// amendment, a cancellation or a close works on it as on any revision.

// How the payment plan of an opening order was formed.
const (
	// PlanTerms: the remainder's payable by the percentages of the payment terms.
	PlanTerms = "terms"
	// PlanStated: the amounts the person who recorded the order stated, stage by stage.
	PlanStated = "stated"
)

// Opening is what an opening order says of the order it is the remainder of: its number in the old
// system, the day the contract was signed, the cutoff its shipped quantities are of, the evidence (the
// signed contract), how much of each line was contracted and shipped before the cutoff, how the payment
// plan was formed and, when a person stated one, the analysis rate. No amendment changes it, but for the
// payment plan: new payment terms are applied by their percentages.
type Opening struct {
	Number       string           `json:"number"`
	ContractDate string           `json:"contract_date"`
	CutoffAt     string           `json:"cutoff_at"`
	Evidence     []quote.Evidence `json:"evidence"`
	Lines        []OpeningLine    `json:"lines"`
	PaymentPlan  string           `json:"payment_plan"`
	Analysis     *OpeningAnalysis `json:"analysis,omitempty"`
}

// OpeningLine is what a line's quantity is the remainder of, in the line's unit.
type OpeningLine struct {
	LineID           string `json:"line_id"`
	ContractQuantity string `json:"contract_quantity"`
	ShippedQuantity  string `json:"shipped_quantity"`
}

// OpeningAnalysis is the analysis rate a person states for an opening order: the comparison currency
// and, when the order's currency is another, the POL fx_rate revision from the one into the other with
// its rate. No calculation sealed one, so an opening order without it has none: it is never 1 and never
// today's.
type OpeningAnalysis struct {
	ComparisonCurrency quote.Ref  `json:"comparison_currency_ref"`
	FXRate             *quote.Ref `json:"fx_rate_ref,omitempty"`
	Rate               string     `json:"rate,omitempty"`
}

func (o *Opening) byTerms() *Opening {
	next := *o
	next.PaymentPlan = PlanTerms
	return &next
}

// OpeningOrder is what a person states of an opening order, with the parties and the legal terms as PTY
// and POL gave them (Settle). Quantity of a line is not stated: it is ContractQuantity less
// ShippedQuantity. Payments are the stated payment plan; none is the plan by the payment terms'
// percentages.
type OpeningOrder struct {
	Scope         Scope
	OrderID       string
	Number        string
	ContractDate  string
	Cutoff        time.Time
	Evidence      []quote.Evidence
	Issuer        quote.Ref
	Customer      quote.PartyRef
	Contact       quote.ContactRef
	Addresses     []quote.AddressRef
	Parties       quote.PartySnapshots
	Currency      quote.Ref
	Terms         Terms
	LegalTermsRef *quote.Ref
	LegalTerms    *quote.LegalTerms
	Lines         []OpenLine
	Charges       []OpenCharge
	Payments      []OpenPayment
	Analysis      *OpeningAnalysis // its rate is OpeningFacts.FX's
}

// OpenLine is one line of the old order that is still open.
type OpenLine struct {
	ProposedLine
	ContractQuantity string
	ShippedQuantity  string
}

// OpenCharge is a sales charge of the old order that was not charged before the cutoff.
type OpenCharge struct {
	ChargeID       string
	FeeCategory    quote.Ref
	ObligationKey  string
	Amount         string
	Inclusion      string
	IncludedLineID string
	TaxApplication quote.Ref
}

// OpenPayment is what is still to be paid of one stage of the payment terms: zero for a stage that is
// settled.
type OpenPayment struct {
	StageID     string
	AmountMinor string
}

// OpeningFacts are what an opening order's references say, as Facts are a proposal's: every reference
// of it is new. Fees are its charges' fee categories, and FX the rate its analysis names.
type OpeningFacts struct {
	Facts
	Fees map[quote.Ref]*calc.FeeCategory
	FX   *StatedRate
	At   time.Time
}

// StatedRate is a POL exchange rate as its revision states it: one unit of currency From in currency To.
type StatedRate struct {
	From, To string
	Purpose  string
	Rate     kernel.Decimal
}

// Fields are the POL references of o that must be in force, with the kind each takes and its path under
// path, in the request's order. The analysis names a rate of the contract's day, which no longer is.
func (o OpeningOrder) Fields(path string) []quote.Field {
	var out []quote.Field
	add := func(r *quote.Ref, kind, at string) {
		if r != nil {
			out = append(out, quote.Field{Ref: *r, Kind: kind, Path: path + at})
		}
	}
	add(&o.Issuer, quote.KindCompanyProfile, "/issuer_ref")
	add(&o.Currency, quote.KindCurrency, "/currency_ref")
	add(&o.Terms.TradeTerms, quote.KindTradeTerms, "/terms/trade_terms_ref")
	add(&o.Terms.PaymentTerms, quote.KindPaymentTerms, "/terms/payment_terms_ref")
	add(o.Terms.Delivery.Calendar, quote.KindCalendar, "/terms/delivery/calendar_ref")
	add(o.LegalTermsRef, quote.KindLegalTerms, "/legal_terms_ref")
	for i, l := range o.Lines {
		at := "/lines/" + strconv.Itoa(i)
		add(&l.Unit, quote.KindUnit, at+"/unit_ref")
		add(l.Conversion, quote.KindUnitConversion, at+"/conversion_ref")
		add(&l.TaxApplication, quote.KindTaxApplication, at+"/tax_application_ref")
	}
	for i, c := range o.Charges {
		at := "/charges/" + strconv.Itoa(i)
		add(&c.FeeCategory, quote.KindFeeCategory, at+"/fee_category_ref")
		add(&c.TaxApplication, quote.KindTaxApplication, at+"/tax_application_ref")
	}
	return out
}

// Settle judges every reference of o as its owner answered now, by the rules of a freeze, and completes o
// with the parties and the legal terms they give. It returns every reference that does not hold, at its
// path under path.
func (o *OpeningOrder) Settle(f quote.Facts, path string) []error {
	var problems []error
	keep := func(err error, what string) {
		if rej, ok := kernel.AsRejection(err); ok && rej.Fields[0].Reason == rej.Code {
			err = kernel.RejectAs(rej.Code, rej.Category, rej.Fields[0].Path, what)
		}
		if err != nil {
			problems = append(problems, err)
		}
	}
	for i, e := range o.Evidence {
		if _, ok := f.Sources[e.SourceID]; !ok {
			keep(kernel.Reject(kernel.CodeReferenceInvalid, path+"/evidence/"+strconv.Itoa(i)+"/source_id", ""), "No source with this ID that you may read")
		}
	}
	if o.Issuer.ID != f.Company {
		keep(kernel.Reject(kernel.CodeReferenceInvalid, path+"/issuer_ref/id", "The issuer is the company of the scope"), "")
	}
	keep(f.CheckCustomer(o.Customer, path+"/customer_ref"), "No customer with this ID that you may see; confirm the party and give it the role customer")
	keep(f.CheckContact(o.Contact, o.Customer, path+"/contact_ref"), "No contact of the customer with this ID")
	for _, err := range f.CheckAddresses(o.Addresses, o.Customer, path+"/customer_address_refs") {
		keep(err, "The customer has no such address at this revision")
	}
	for i, l := range o.Lines {
		at := path + "/lines/" + strconv.Itoa(i) + "/sku_ref"
		check, ok := f.Specs[l.Sku]
		if !ok {
			keep(kernel.Reject(kernel.CodeReferenceInvalid, at, ""), "No SKU with this ID and specification revision")
			continue
		}
		keep(check(at), "The SKU's specification revision is not its confirmed one")
	}
	for _, x := range o.Fields(path) {
		if x.Ref.Kind != x.Kind {
			keep(kernel.Reject(kernel.CodeReferenceInvalid, x.Path+"/kind", ""), "A "+x.Kind+" is named here")
			continue
		}
		keep(f.CheckConfig(x.Ref, x.Path, "No "+x.Kind+" with this ID and revision"), "The "+x.Kind+" revision is not in force")
	}
	if company := f.Configs[o.Issuer].Company; company != nil {
		o.Parties.Issuer = *company
		o.Parties.Issuer.CompanyID = o.Issuer.ID
	}
	o.Parties.Customer = quote.CustomerSnapshot{PartyID: o.Customer.PartyID, PartyRevision: o.Customer.Revision, Addresses: []quote.AddressSnapshot{}}
	for _, a := range o.Addresses {
		x := f.Addresses[a]
		o.Parties.Customer.Addresses = append(o.Parties.Customer.Addresses, quote.AddressSnapshot{AddressID: a.AddressID, Role: x.Role, Address: x.Address})
	}
	slices.SortFunc(o.Parties.Customer.Addresses, func(a, b quote.AddressSnapshot) int { return strings.Compare(a.AddressID, b.AddressID) })
	if r := o.LegalTermsRef; r != nil {
		if l := f.Configs[*r].Legal; l != nil {
			formation, err := quote.FormationUnder(*l, path+"/legal_terms_ref")
			keep(err, "")
			o.LegalTerms = &quote.LegalTerms{Source: quote.LegalSourceOpeningOrder, GoverningLaw: l.GoverningLaw, CISG: l.CISG,
				DisputeResolution: l.DisputeResolution, Formation: formation}
		}
	}
	return problems
}

// Problems joins what the references say (settled) with what Open said (found): once a reference of a
// line, a charge or a term does not hold, what follows from it is not said again.
func Problems(settled, found []error) []error {
	out := slices.Clone(settled)
	said := map[string]bool{}
	for _, err := range settled {
		if rej, ok := kernel.AsRejection(err); ok {
			said[elementOf(rej.Fields[0].Path)] = true
		}
	}
	for _, err := range found {
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeReferenceInvalid && said[elementOf(rej.Fields[0].Path)] {
			continue
		}
		out = append(out, err)
	}
	return out
}

// elementOf is the line, the charge or the member of the request path points into: /args/lines/3 for
// /args/lines/3/unit_ref, /args/terms/trade_terms_ref for itself.
func elementOf(path string) string {
	parts := strings.Split(path, "/")
	return strings.Join(parts[:min(len(parts), 4)], "/")
}

// Open forms revision 1 of an opening order (order.opening.record). It returns every problem it
// finds, each a rejection at the member it is of under path (such as
// "/args/lines/3/contract_quantity"), and the revision only when there is none:
//
//   - the contract is not dated after the cutoff, and the cutoff is not after now (INVALID_KNOWN_VALUE):
//     what was shipped before a day to come is not known;
//   - a line's open quantity is what was contracted less what was shipped before the cutoff, in the
//     precision of its unit. A line with nothing open is refused (INVALID_KNOWN_VALUE): it is left out;
//   - lines and charges are priced and taxed by the rules an amendment prices an added line by and a
//     quote its charges by, on the open quantity;
//   - a stated payment plan names every stage of the payment terms once and adds up to the payable of
//     the open lines and charges (PAYMENT_TOTAL_MISMATCH). A stage is stated at zero when it is settled;
//   - the analysis names no rate for its own currency, and else a quotation rate from the order's
//     currency into it (FX_SCOPE_MISMATCH). Its age is not judged: it is the rate of the contract's day.
func Open(o OpeningOrder, facts OpeningFacts, path string) (*Revision, []error) {
	var problems []error
	keep := func(err error) bool {
		if err != nil {
			problems = append(problems, err)
		}
		return err == nil
	}
	opening := &Opening{Number: o.Number, ContractDate: o.ContractDate, CutoffAt: kernel.FormatTimestamp(kernel.Instant(o.Cutoff)),
		Evidence: slices.Clone(o.Evidence), Lines: []OpeningLine{}, PaymentPlan: PlanTerms}
	r := &Revision{Contract: OpeningContract, Scope: o.Scope, OrderID: o.OrderID, Number: 1, Opening: opening, Parties: o.Parties,
		Customer: o.Customer, Contact: o.Contact, Currency: o.Currency, Terms: o.Terms, LegalTermsRef: o.LegalTermsRef, LegalTerms: o.LegalTerms,
		Lines: []Line{}, Charges: []Charge{},
		Amounts: Amounts{Lines: []quote.AmountLine{}, Charges: []quote.AmountLine{}, Payments: []quote.Payment{}}}
	keep(openingDates(o, facts.At, path))
	if keep(checkTerms(o.Terms, path+"/terms")) && facts.Seal != nil {
		seal, err := NewSeal(o.Terms, o.Parties.Customer.Addresses, *facts.Seal, path+"/terms/trade_terms_ref", path+"/terms/notify_party_ref")
		if keep(err) {
			r.Seal = seal
		}
	}
	stages, err := stagesOf(&Revision{}, o.Terms, facts.Stages, path+"/terms/payment_terms_ref")
	keep(err)
	if facts.Currency.IsZero() || facts.Currency.Code() != o.Currency.ID {
		keep(kernel.Reject(kernel.CodeReferenceInvalid, path+"/currency_ref", "The order currency's minor units are needed"))
		return nil, problems
	}
	opening.Analysis, err = analysisOf(o, facts, path+"/analysis")
	keep(err)

	lines, bound, found := openLines(o, facts, path+"/lines", r)
	problems = append(problems, found...)
	var charges []calc.ChargeAmounts
	if len(found) == 0 {
		charges, err = openCharges(o, facts, bound, path, r)
		if !keep(err) {
			return nil, problems
		}
		totals, err := calc.Total(facts.Currency, path, lines, charges)
		if keep(err) && len(stages) > 0 {
			r.Amounts.state(lines, charges, totals)
			keep(r.planOpening(o.Payments, stages, totals.Payable, path))
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	sortRevision(r)
	slices.SortFunc(opening.Lines, func(a, b OpeningLine) int { return strings.Compare(a.LineID, b.LineID) })
	doc, hash, err := encode(r)
	if err != nil {
		return nil, []error{err}
	}
	r.Document, r.Hash = doc, hash
	return r, nil
}

// openingDates checks the contract date against the cutoff and the cutoff against now. A day has begun
// somewhere on earth 14 hours before it does at UTC.
func openingDates(o OpeningOrder, now time.Time, path string) error {
	day, err := time.Parse(time.DateOnly, o.ContractDate)
	switch {
	case err != nil:
		return kernel.Reject(kernel.CodeSchemaInvalid, path+"/contract_date", "A calendar date, such as 2026-03-31")
	case o.Cutoff.After(now):
		return kernel.Reject(kernel.CodeInvalidKnownValue, path+"/cutoff_at", "The cutoff is not in the future: what was shipped before it is a known fact")
	case day.Add(-14 * time.Hour).After(o.Cutoff):
		return kernel.Reject(kernel.CodeInvalidKnownValue, path+"/contract_date", "The contract is dated after the cutoff: it is not an open order of the "+
			"old system; prepare it from a quote")
	}
	return nil
}

// openLines derives the open lines into r, with their amounts and what the charges are bound to.
func openLines(o OpeningOrder, facts OpeningFacts, path string, r *Revision) ([]calc.Amounts, []calc.Line, []error) {
	if len(o.Lines) == 0 {
		return nil, nil, []error{kernel.Reject(kernel.CodeInvalidKnownValue, path, "An opening order has at least one line that is still open")}
	}
	if len(o.Lines) > calc.MaxLines {
		return nil, nil, []error{fail(calc.CodeCalculationLimitExceeded, path, fmt.Sprintf("An order has at most %d lines", calc.MaxLines))}
	}
	var problems []error
	var amounts []calc.Amounts
	var bound []calc.Line
	seen := map[string]bool{}
	for i, l := range o.Lines {
		at := path + "/" + strconv.Itoa(i)
		if seen[l.LineID] {
			problems = append(problems, kernel.Reject(kernel.CodeDuplicateLineID, at+"/line_id", "Line "+l.LineID+" is stated twice"))
			continue
		}
		seen[l.LineID] = true
		line, a, b, err := openLine(o, l, facts, at)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		r.Lines = append(r.Lines, line)
		r.Opening.Lines = append(r.Opening.Lines, b.OpeningLine)
		amounts, bound = append(amounts, a), append(bound, b.Line)
	}
	return amounts, bound, problems
}

type boundLine struct {
	calc.Line
	OpeningLine
}

func openLine(o OpeningOrder, l OpenLine, facts OpeningFacts, at string) (Line, calc.Amounts, boundLine, error) {
	none := func(err error) (Line, calc.Amounts, boundLine, error) {
		return Line{}, calc.Amounts{}, boundLine{}, err
	}
	contract, err := contractDecimal(l.ContractQuantity, kernel.QuantityFormat, at+"/contract_quantity")
	if err != nil {
		return none(err)
	}
	shipped, err := contractDecimal(l.ShippedQuantity, kernel.QuantityFormat, at+"/shipped_quantity")
	if err != nil {
		return none(err)
	}
	open := contract.Sub(shipped)
	unit, known := facts.Units[l.Unit.ID]
	switch {
	case !kernel.ValidIdentifier(l.LineID):
		return none(kernel.Reject(kernel.CodeSchemaInvalid, at+"/line_id", ""))
	case contract.Sign() <= 0:
		return none(kernel.Reject(kernel.CodeInvalidKnownValue, at+"/contract_quantity", "A contracted quantity is positive"))
	case open.Sign() == 0:
		return none(kernel.Reject(kernel.CodeInvalidKnownValue, at+"/shipped_quantity", "Nothing is open on line "+l.LineID+"; leave it out"))
	case open.Sign() < 0:
		return none(kernel.Reject(kernel.CodeInvalidKnownValue, at+"/shipped_quantity", "More was shipped before the cutoff than line "+l.LineID+
			" contracts, so nothing is open on it; leave it out"))
	case known && !fits(contract, unit.Precision):
		return none(kernel.Reject(kernel.CodeInvalidKnownValue, at+"/contract_quantity", "The quantity has more fractional digits than its unit allows"))
	case known && !fits(shipped, unit.Precision):
		return none(kernel.Reject(kernel.CodeInvalidKnownValue, at+"/shipped_quantity", "The quantity has more fractional digits than its unit allows"))
	}
	pl := l.ProposedLine
	pl.Quantity = exact(open)
	line, amounts, err := nextLine(&Revision{Customer: o.Customer}, pl, Fulfilment{}, facts.Facts, at)
	if err != nil {
		if rej, ok := kernel.AsRejection(err); ok && len(rej.Fields) == 1 && rej.Fields[0].Path == at+"/quantity" {
			err = kernel.RejectAs(rej.Code, rej.Category, at+"/contract_quantity", rej.Fields[0].Reason)
		}
		return none(err)
	}
	b := boundLine{OpeningLine: OpeningLine{LineID: l.LineID, ContractQuantity: exact(contract), ShippedQuantity: exact(shipped)},
		Line: calc.Line{Path: at, LineID: l.LineID, SkuID: l.Sku.SkuID, Quantity: open, Tax: facts.Taxes[l.TaxApplication]}}
	// nextLine parsed the three in the same format.
	b.UnitPrice, _ = kernel.ParseDecimal(l.UnitPrice, kernel.PriceFormat)
	b.PriceBasisQuantity, _ = kernel.ParseDecimal(l.PriceBasisQuantity, kernel.PriceFormat)
	b.Discount, _ = kernel.ParseDecimal(l.DiscountRatio, kernel.PriceFormat)
	return line, amounts, b, nil
}

// openCharges binds the open charges to the lines by the quote's rules (calc.BindTerms) and prices
// them into r. What the amounts rest on is the order's evidence.
func openCharges(o OpeningOrder, facts OpeningFacts, lines []calc.Line, path string, r *Revision) ([]calc.ChargeAmounts, error) {
	if len(o.Charges) == 0 {
		return nil, nil
	}
	q := calc.Quote{Path: path, Customer: o.Customer.PartyID, Lines: lines}
	for i, c := range o.Charges {
		at := path + "/charges/" + strconv.Itoa(i)
		amount, err := contractDecimal(c.Amount, kernel.PriceFormat, at+"/amount")
		if err != nil {
			return nil, err
		}
		ch := calc.Charge{Path: at, ChargeID: c.ChargeID, ObligationKey: c.ObligationKey, Fee: facts.Fees[c.FeeCategory], Amount: amount,
			Inclusion: c.Inclusion, IncludedLineID: c.IncludedLineID, Tax: facts.Taxes[c.TaxApplication]}
		for _, e := range o.Evidence {
			ch.Evidence = append(ch.Evidence, calc.Evidence{SourceID: e.SourceID, Locator: e.Locator})
		}
		q.Charges = append(q.Charges, ch)
	}
	if _, err := calc.BindTerms(q); err != nil {
		return nil, err
	}
	out := make([]calc.ChargeAmounts, len(q.Charges))
	for i, ch := range q.Charges {
		var err error
		if out[i], err = calc.PriceCharge(facts.Currency, ch); err != nil {
			return nil, err
		}
		c := o.Charges[i]
		r.Charges = append(r.Charges, Charge{ChargeID: c.ChargeID, FeeCategory: c.FeeCategory, ObligationKey: c.ObligationKey, Amount: exact(ch.Amount),
			Inclusion: c.Inclusion, IncludedLineID: c.IncludedLineID, Tax: Tax{Application: c.TaxApplication,
				Profile:    quote.Ref{Kind: ch.Tax.Profile.Ref.Kind, ID: ch.Tax.Profile.Ref.ID, Revision: ch.Tax.Profile.Ref.Revision},
				PriceBasis: string(ch.Tax.Profile.PriceBasis), Rate: exact(ch.Tax.Profile.Rate)}})
	}
	return out, nil
}

// planOpening sets the payment plan of the payable: by the terms' percentages, or as stated.
func (r *Revision) planOpening(stated []OpenPayment, stages []Stage, payable kernel.Money, path string) error {
	if len(stated) == 0 {
		plan, err := allocate(stages, payable, path+"/terms")
		if err != nil {
			return err
		}
		r.Amounts.Payments = payments(stages, plan)
		return nil
	}
	at := path + "/payment_plan"
	amounts := map[string]kernel.Money{}
	for i, s := range stated {
		money, err := kernel.ParseMinor(payable.Currency(), s.AmountMinor)
		if err != nil || money.Sign() < 0 {
			return kernel.Reject(kernel.CodeSchemaInvalid, at+"/"+strconv.Itoa(i)+"/amount_minor", "An amount in minor units, zero for a settled stage")
		}
		if _, dup := amounts[s.StageID]; dup {
			return kernel.Reject(kernel.CodeDuplicateLineID, at+"/"+strconv.Itoa(i)+"/stage_id", "Stage "+s.StageID+" is stated twice")
		}
		if !slices.ContainsFunc(stages, func(x Stage) bool { return x.StageID == s.StageID }) {
			return kernel.Reject(kernel.CodeReferenceInvalid, at+"/"+strconv.Itoa(i)+"/stage_id", "The payment terms have no stage "+s.StageID)
		}
		amounts[s.StageID] = money
	}
	plan := make([]calc.Payment, len(stages))
	parts := make([]kernel.Money, len(stages))
	for i, s := range stages {
		money, ok := amounts[s.StageID]
		if !ok {
			return kernel.Reject(kernel.CodeReferenceInvalid, at, "The payment plan leaves out stage "+s.StageID+" of the payment terms; state it, "+
				"at 0 when it is settled")
		}
		pct, err := kernel.ParseDecimal(s.Percent, wide)
		if err != nil {
			return kernel.Reject(kernel.CodeReferenceInvalid, path+"/terms/payment_terms_ref", "A stage percentage is a decimal")
		}
		plan[i], parts[i] = calc.Payment{StageID: s.StageID, Percent: pct, Amount: money}, money
	}
	sum, err := kernel.Sum(payable.Currency(), parts...)
	if err != nil || !sum.Equal(payable) {
		return fail(calc.CodePaymentTotalMismatch, at, "The payment plan does not add up to "+payable.MinorString()+
			" minor units, the payable of the open lines and charges")
	}
	r.Opening.PaymentPlan, r.Amounts.Payments = PlanStated, payments(stages, plan)
	return nil
}

// proportional splits payable over base's stages as base's stated plan splits its own: a stage that is
// settled stays at zero, and what an amendment adds or takes is spread over the open ones. The terms'
// percentages are of the whole contract, and would ask for a settled stage again.
func proportional(base *Revision, payable kernel.Money, path string) ([]calc.Payment, error) {
	mismatch := func(reason string) error { return fail(calc.CodePaymentTotalMismatch, path, reason) }
	shares := make([]kernel.Share, len(base.Amounts.Payments))
	out := make([]calc.Payment, len(shares))
	for i, p := range base.Amounts.Payments {
		amount, err1 := kernel.ParseDecimal(p.AmountMinor, wide)
		percent, err2 := kernel.ParseDecimal(p.Percent, wide)
		if err1 != nil || err2 != nil {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/revision/amounts/payments", "The current payment plan is not readable")
		}
		shares[i], out[i] = kernel.Share{ID: p.StageID, Weight: amount}, calc.Payment{StageID: p.StageID, Percent: percent}
	}
	parts, err := payable.Allocate(shares)
	if err != nil {
		return nil, mismatch(err.Error())
	}
	for i, part := range parts {
		if part.IsZero() && shares[i].Weight.Sign() > 0 {
			return nil, mismatch(fmt.Sprintf("The payable %s leaves stage %s at 0; a stage is never forced positive", payable, shares[i].ID))
		}
		out[i].Amount = part
	}
	return out, nil
}

// analysisOf checks the analysis a person states and completes it with its rate.
func analysisOf(o OpeningOrder, facts OpeningFacts, path string) (*OpeningAnalysis, error) {
	a := o.Analysis
	if a == nil {
		return nil, nil
	}
	at, fx := path+"/fx_rate_ref", facts.FX
	switch same := a.ComparisonCurrency.ID == o.Currency.ID; {
	case same && a.FXRate != nil:
		return nil, fail(calc.CodeFXScopeMismatch, at, "The order's own currency names no exchange rate; its factor is exactly 1")
	case same:
		return &OpeningAnalysis{ComparisonCurrency: a.ComparisonCurrency}, nil
	case a.FXRate == nil:
		return nil, fail(calc.CodeFXScopeMismatch, at, fmt.Sprintf("The analysis of a %s order in %s names an exchange rate; leave the analysis out when "+
			"none is known", o.Currency.ID, a.ComparisonCurrency.ID))
	case fx == nil:
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, at, "")
	case fx.Purpose != calc.PurposeQuotation || fx.From != o.Currency.ID || fx.To != a.ComparisonCurrency.ID:
		return nil, fail(calc.CodeFXScopeMismatch, at, fmt.Sprintf("The rate is a quotation rate from %s into %s; it is never inverted", o.Currency.ID,
			a.ComparisonCurrency.ID))
	case fx.Rate.Sign() <= 0:
		return nil, kernel.Reject(kernel.CodeInvalidKnownValue, at, "An exchange rate is positive")
	}
	ref := *a.FXRate
	return &OpeningAnalysis{ComparisonCurrency: a.ComparisonCurrency, FXRate: &ref, Rate: exact(fx.Rate)}, nil
}

// ParseOpening reads revision 1 of an opening order from its stored snapshot and order hash: the
// document must hash to hash and be the canonical brant.opening-order-snapshot/0.1.0 document
// (REFERENCE_INVALID at /snapshot otherwise).
func ParseOpening(doc []byte, hash string) (*Revision, error) {
	unfit := func(reason string) (*Revision, error) {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/snapshot", "The opening order's snapshot "+reason)
	}
	if quote.Hash(doc) != hash {
		return unfit("does not hash to its order hash")
	}
	var r Revision
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return unfit("is not readable")
	}
	if r.Contract != OpeningContract || r.Number != 1 || r.Previous != nil || r.Amendment != nil || r.Opening == nil || r.Source != (Source{}) ||
		len(r.Lines) == 0 {
		return unfit("is not one of an opening order")
	}
	if why := checkSeal(&r); why != "" {
		return unfit(why)
	}
	canonical, _, err := encode(&r)
	if err != nil || !bytes.Equal(canonical, doc) {
		return unfit("is not in its canonical form")
	}
	r.Hash, r.Document = hash, slices.Clone(doc)
	return &r, nil
}

// References are the POL references revision r stands on, with their paths in its document: what an
// opening order's activation asks POL about again.
func (r *Revision) References() []quote.Field {
	var out []quote.Field
	add := func(ref *quote.Ref, at string) {
		if ref != nil {
			out = append(out, quote.Field{Ref: *ref, Kind: ref.Kind, Path: at})
		}
	}
	add(&r.Currency, "/currency_ref")
	add(r.LegalTermsRef, "/legal_terms_ref")
	add(&r.Terms.TradeTerms, "/terms/trade_terms_ref")
	add(&r.Terms.PaymentTerms, "/terms/payment_terms_ref")
	add(r.Terms.Delivery.Calendar, "/terms/delivery/calendar_ref")
	for i := range r.Lines {
		l, at := &r.Lines[i], "/lines/"+strconv.Itoa(i)
		add(&l.Unit, at+"/unit_ref")
		add(l.Conversion, at+"/conversion_ref")
		add(&l.Tax.Application, at+"/tax/tax_application_ref")
		add(&l.Tax.Profile, at+"/tax/tax_profile_ref")
	}
	for i := range r.Charges {
		c, at := &r.Charges[i], "/charges/"+strconv.Itoa(i)
		add(&c.FeeCategory, at+"/fee_category_ref")
		add(&c.Tax.Application, at+"/tax/tax_application_ref")
		add(&c.Tax.Profile, at+"/tax/tax_profile_ref")
	}
	for i := range r.Amounts.Payments {
		add(r.Amounts.Payments[i].Calendar, "/amounts/payments/"+strconv.Itoa(i)+"/calendar_ref")
	}
	return out
}

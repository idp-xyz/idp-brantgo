package document

import (
	"slices"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/kernel/paper"
)

// The words TRD's papers are printed in from quote-text/0.5.0 and order-text/0.3.0 on (package orderdoc),
// so a quotation and the contract made of it say the same thing in the same way. They are the en layout of
// both; package paper has the goods, the totals and the words FUL's documents share.

// Sums are the amounts a as a paper prints them.
func Sums(a quote.AmountLine) paper.Sums {
	return paper.Sums{Net: a.NetMinor, Tax: a.TaxMinor, Payable: a.PayableMinor}
}

// PaymentWords prints the payment stages: the share, the amount and when it is due and by what it is paid.
//
//	Payment terms:
//	30% | USD 9,780.00 | on confirmation of the order
//	70% | USD 22,820.00 | within 60 calendar days after shipment
//
// original says that the shares are those of an original order and the amounts what is still open of each
// (an opening order whose plan was stated stage by stage): "30% of the original order", and a stage of which
// nothing is open is "settled".
func PaymentWords(c kernel.Currency, stages []quote.Payment, original bool) ([]string, error) {
	out := []string{"Payment terms:"}
	for _, p := range stages {
		m, err := kernel.ParseMinor(c, p.AmountMinor)
		if err != nil {
			return nil, err
		}
		share, when := p.Percent+"%", StageWords(p)
		if original {
			share += " of the original order"
			if m.IsZero() {
				when = "settled"
			}
		}
		out = append(out, paper.Row(share, paper.Money(m), when))
	}
	return out, nil
}

// StageWords says when stage p is due and by what it is paid.
func StageWords(p quote.Payment) string {
	return paper.Stage{Trigger: p.Trigger, Days: p.Days, DayBasis: p.DayBasis, Instrument: p.Instrument}.When(paper.En)
}

var (
	milestones = map[string]string{"goods_ready": "goods ready", "handover": "goods handed over", "arrival": "goods arrived"}
	// anchors are the events a lead time starts at, by the first word of the anchor's ID ("order:o.1",
	// "deposit_received"): POL's delivery events and the forms people give them.
	anchors = map[string]string{"order": "confirmation of the order", "deposit": "receipt of the deposit", "technical": "approval of the technical documents",
		"contract": "signature of the contract", "sample": "approval of the sample"}
)

// DeliveryWords prints delivery d, which deliveryParts admits: "2027-02-15 (Asia/Shanghai), goods ready", or
// "45 calendar days after confirmation of the order (Asia/Shanghai), goods handed over". An event whose ID
// says nothing a customer knows is "the agreed event"; the place of delivery is an ID nothing names, and
// is not printed (the trade terms name the place).
func DeliveryWords(d quote.Delivery) string {
	when := d.Date
	if d.Kind == deliveryLeadTime {
		basis := " calendar day"
		if d.DayBasis == "working" {
			basis = " working day"
		}
		if d.Days != 1 {
			basis += "s"
		}
		event := "the agreed event"
		if d.Anchor != nil {
			word, _, _ := strings.Cut(strings.NewReplacer("_", ":", ".", ":", "-", ":").Replace(strings.ToLower(d.Anchor.ID)), ":")
			if known, ok := anchors[word]; ok {
				event = known
			}
		}
		when = strconv.Itoa(d.Days) + basis + " after " + event
	}
	what, ok := milestones[d.Milestone]
	if !ok {
		what = strings.ReplaceAll(d.Milestone, "_", " ")
	}
	return "Delivery: " + when + " (" + d.TimeZone + "), " + what
}

// LegalWords prints sealed legal terms l, refused at p as LegalLines refuses them:
//
//	Governing law: China
//	CISG: applies
//	Contract formation: acceptance effective on arrival (CISG Art. 18(2), 23)
//	Disputes: arbitration by <institution>, seat <seat>, language English
//	(or) Disputes: litigation before <court>
func LegalWords(l quote.LegalTerms, p string) ([]string, error) {
	if _, err := LegalLines(quote.Ref{}, l, p); err != nil {
		return nil, err
	}
	d := l.DisputeResolution
	disputes := "litigation before " + d.Court
	if d.Method == quote.DisputeArbitration {
		language, _, _ := strings.Cut(d.Language, "-")
		if known, ok := languages[language]; ok {
			language = known
		} else {
			language = d.Language
		}
		disputes = "arbitration by " + d.Institution + ", seat " + d.Seat + ", language " + language
	}
	return []string{"Governing law: " + paper.Country(paper.En, l.GoverningLaw), "CISG: " + l.CISG,
		"Contract formation: " + formationRules[l.Formation.Rule] + " (" + formationBases[l.Formation.Basis] + ")", "Disputes: " + disputes}, nil
}

var languages = map[string]string{"ar": "Arabic", "de": "German", "en": "English", "es": "Spanish", "fr": "French", "it": "Italian",
	"ja": "Japanese", "ko": "Korean", "nl": "Dutch", "pl": "Polish", "pt": "Portuguese", "ru": "Russian", "tr": "Turkish", "vi": "Vietnamese",
	"zh": "Chinese"}

// words prints document c in the sections of quote-text/0.5.0 and 0.6.0 (doc.go), without the number.
func words(c quote.Commercial, t Template, f Facts, s sheet) (map[string][]string, error) {
	d, calc := c.Data, c.Calculation
	cur, err := kernel.NewCurrency(d.Currency.ID, f.Currency.MinorUnits)
	if err != nil {
		return nil, fail(refInvalid, "/data/currency_ref", "The currency's code is three capital letters")
	}
	if f.Sequence.Ref != d.Sequence {
		return nil, fail(refInvalid, "/data/sequence_ref", "The number sequence fact is for another revision")
	}
	if err = pinned(c, f.Sequence.Ref, f.Sequence.ContentHash, "/data/sequence_ref"); err != nil {
		return nil, err
	}
	issued, err := kernel.ParseTimestamp(c.IssuedAt)
	if err != nil {
		return nil, fail(refInvalid, "/", "The document's instants are UTC timestamps")
	}
	expires, err := kernel.ParseTimestamp(d.ExpiresAt)
	if err != nil {
		return nil, fail(refInvalid, "/", "The document's instants are UTC timestamps")
	}
	day, err := paper.Day(issued, f.Sequence.TimeZone)
	if err != nil {
		return nil, fail(refInvalid, "/data/sequence_ref", "The number sequence counts its days in a named time zone")
	}
	until, err := paper.Until(expires, f.Sequence.TimeZone)
	if err != nil {
		return nil, fail(refInvalid, "/data/sequence_ref", "The number sequence counts its days in a named time zone")
	}

	out := map[string][]string{
		"issuer":    {"Seller: " + s.issuerName, s.issuerAddress},
		"recipient": {"Customer: " + s.customerName, s.customerAddress, "Contact: " + s.contact},
		"terms":     {"Terms: " + paper.Terms(s.incoterm, s.namedPlace, s.edition)},
		"delivery":  {DeliveryWords(d.Delivery)},
		"validity":  {"Valid until: " + until},
	}
	if c.BusinessRevision > 1 {
		out["identity"] = append(out["identity"], "Version: "+strconv.FormatInt(c.BusinessRevision, 10))
	}
	out["identity"] = append(out["identity"], "Date: "+day)
	if !blank(s.responsibility) {
		out["terms"] = append(out["terms"], s.responsibility)
	}
	for _, note := range []string{s.customerNotes, t.FooterNote} {
		if !blank(note) {
			out["notes"] = append(out["notes"], note)
		}
	}

	lineAmounts, chargeAmounts := amounts(calc.Lines), amounts(calc.Charges)
	lines := make([]paper.Line, len(d.Lines))
	for i, l := range d.Lines {
		lines[i] = paper.Line{ID: l.LineID, Code: l.Sku.SkuID, Name: f.Items[l.Sku].Name, Quantity: l.Quantity, Unit: l.Unit.ID, UnitPrice: l.UnitPrice,
			PriceBasis: l.PriceBasisQuantity, Discount: l.DiscountRatio, Sums: Sums(lineAmounts[l.LineID])}
	}
	slices.SortStableFunc(lines, func(a, b paper.Line) int { return strings.Compare(a.ID, b.ID) })
	charges := make([]paper.Charge, len(d.Charges))
	for i, x := range d.Charges {
		at := "/data/charges/" + strconv.Itoa(i) + "/fee_category_ref"
		fee, ok := f.Fees[x.FeeCategory]
		if !ok || blank(fee.Name) {
			return nil, fail(refInvalid, at, "The fee category's name is needed")
		}
		if err = pinned(c, x.FeeCategory, fee.ContentHash, at); err != nil {
			return nil, err
		}
		charges[i] = paper.Charge{Name: fee.Name, Included: x.Inclusion == quote.InclusionIncludedInLine, LineID: x.IncludedLineID,
			Sums: Sums(chargeAmounts[x.ChargeID])}
	}
	notMinor := fail(refInvalid, "/calculation", "An amount is an integer of minor units")
	if out["lines"], err = paper.Goods(paper.En, cur, lines, charges); err != nil {
		return nil, notMinor
	}
	if out["totals"], err = paper.Totals(paper.En, cur, paper.Sums{Net: calc.NetMinor, Tax: calc.TaxMinor, Payable: calc.PayableMinor}); err != nil {
		return nil, notMinor
	}
	if out["payments"], err = PaymentWords(cur, calc.Payments, false); err != nil {
		return nil, notMinor
	}
	if c.LegalTerms != nil {
		if out[SectionLegalTerms], err = LegalWords(*c.LegalTerms, "/legal_terms"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

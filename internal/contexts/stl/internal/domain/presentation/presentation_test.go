package presentation

import (
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/lettercredit"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func by(id string) Act {
	return Act{By: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id}, Epoch: 1, At: time.Date(2027, 2, 27, 8, 0, 0, 0, time.UTC), Reason: "why"}
}

func usd(minor string) kernel.Money { return lettercredit.Money("USD", 2, minor) }

func code(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code
	}
	return ""
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// terms is a letter of credit for 672.00 with 5 % more, three original invoices, a full set of bills of lading and a packing
// list in one original and two copies.
func terms() *lettercredit.Terms {
	return &lettercredit.Terms{Currency: "USD", MinorUnits: 2, AmountMinor: "67200", TolerancePlus: 5, AvailableBy: lettercredit.SightPayment,
		IssuedOn: "2027-01-04", LatestShipment: "2027-02-28", ExpiresOn: "2027-03-21", PresentationDays: 21, PartialShipments: lettercredit.Allowed,
		Transhipment: lettercredit.Allowed, PortOfLoading: "CNNGB", PortOfDischarge: "DEHAM", Goods: "120 PCS GARMENTS",
		Documents: []lettercredit.RequiredDocument{{Kind: "commercial_invoice", Originals: 3, Wording: "SIGNED"}, {Kind: "bill_of_lading", Originals: 3},
			{Kind: "packing_list", Originals: 1, Copies: 2}}}
}

// draft is the presentation of a shipment that fits terms: invoiced at 960.00, of which 672.00 are drawn.
func draft() Presentation {
	return Presentation{ID: "pr.1", Instrument: "letter_of_credit", LetterID: "lc.1", LetterRevision: 1, ShipmentID: "ship.1", OrderID: "order.1",
		OrderRevision: 1, Amount: usd("67200"), Documents: []Document{
			{Kind: "commercial_invoice", Version: 1, Originals: 3, States: States{Currency: "USD", MinorUnits: 2, PayableMinor: "96000"}},
			{Kind: "bill_of_lading", Version: 1, Originals: 3, States: States{OnBoard: "2027-02-05", PortOfLoading: "CNNGB", PortOfDischarge: "DEHAM"}},
			{Kind: "packing_list", Version: 1, Originals: 3}}}
}

func basis() Basis {
	return Basis{Terms: terms(), Drawn: usd("0"), Elsewhere: usd("28800"), Today: "2027-02-10"}
}

func prepare(t *testing.T, edit func(p *Presentation, b *Basis)) (*Presentation, Basis) {
	t.Helper()
	d, b := draft(), basis()
	if edit != nil {
		edit(&d, &b)
	}
	p, err := Prepare(d, b, nil, by("doc.1"), "docs")
	must(t, err)
	return p, b
}

func raised(p *Presentation) string {
	var out []string
	for _, d := range p.Discrepancies {
		if d.Status == DiscrepancyOpen {
			out = append(out, d.Code)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestPrepareOpensWhatDataProve(t *testing.T) {
	for _, tc := range []struct {
		name, want, lastDay string
		edit                func(p *Presentation, b *Basis)
	}{
		{"it complies", "", "2027-02-26", nil},
		{"the expiry comes before the period ends", "", "2027-02-20", func(_ *Presentation, b *Basis) { b.Terms.ExpiresOn = "2027-02-20" }},
		{"the last day has passed", "presented_late", "2027-02-26", func(_ *Presentation, b *Basis) { b.Today = "2027-02-27" }},
		{"on the last day", "", "2027-02-26", func(_ *Presentation, b *Basis) { b.Today = "2027-02-26" }},
		{"no bill of lading", "document_missing", "2027-03-21", func(p *Presentation, _ *Basis) { p.Documents = slices.Delete(p.Documents, 1, 2) }},
		{"an original short", "originals_short", "2027-02-26", func(p *Presentation, _ *Basis) { p.Documents[0].Originals, p.Documents[0].Copies = 2, 1 }},
		{"a copy short", "copies_short", "2027-02-26", func(p *Presentation, _ *Basis) { p.Documents[2].Originals, p.Documents[2].Copies = 1, 1 }},
		{"an invoice in another currency", "currency", "2027-02-26", func(p *Presentation, _ *Basis) { p.Documents[0].States.Currency = "EUR" }},
		{"an invoice beyond the letter of credit", "invoice_amount", "2027-02-26", func(p *Presentation, _ *Basis) { p.Documents[0].States.PayableMinor = "99361" }},
		{"an invoice up to its tolerance", "", "2027-02-26", func(p *Presentation, _ *Basis) { p.Documents[0].States.PayableMinor = "99360" }},
		{"more than the invoice", "drawing_exceeds_invoice", "2027-02-26", func(p *Presentation, _ *Basis) { p.Documents[0].States.PayableMinor = "67199" }},
		{"more than is left", "drawing_exceeds_credit", "2027-02-26", func(_ *Presentation, b *Basis) { b.Drawn, b.Drawings = usd("3361"), 1 }},
		{"all that is left", "", "2027-02-26", func(_ *Presentation, b *Basis) { b.Drawn, b.Drawings = usd("3360"), 1 }},
		{"a second drawing where none is allowed", "partial_shipment", "2027-02-26", func(_ *Presentation, b *Basis) {
			b.Terms.PartialShipments, b.Drawings = lettercredit.Prohibited, 1
		}},
		{"shipped late", "shipped_late", "2027-03-21", func(p *Presentation, _ *Basis) { p.Documents[1].States.OnBoard = "2027-03-01" }},
		{"other ports", "port_of_discharge port_of_loading", "2027-02-26", func(p *Presentation, _ *Basis) {
			p.Documents[1].States.PortOfLoading, p.Documents[1].States.PortOfDischarge = "CNSHA", "NLRTM"
		}},
		{"a port in words is a person's", "", "2027-02-26", func(_ *Presentation, b *Basis) { b.Terms.PortOfLoading = "ANY CHINESE PORT" }},
		{"a collection", "", "", func(p *Presentation, b *Basis) {
			p.Instrument, p.LetterID, p.Collection, b.Terms = "documents_against_payment", "", &Collection{}, nil
			p.Documents = p.Documents[:1]
		}},
		{"a collection beyond its invoice", "drawing_exceeds_invoice", "", func(p *Presentation, b *Basis) {
			p.Instrument, p.LetterID, p.Collection, b.Terms = "documents_against_acceptance", "", &Collection{}, nil
			p.Documents[0].States.PayableMinor = "67199"
		}},
	} {
		if p, _ := prepare(t, tc.edit); raised(p) != tc.want || p.LastDay != tc.lastDay || p.Status != StatusPrepared {
			t.Errorf("%s: %q until %q, want %q until %q", tc.name, raised(p), p.LastDay, tc.want, tc.lastDay)
		}
	}
}

func TestWhatDataDoNotProveIsForAPerson(t *testing.T) {
	p, b := prepare(t, func(p *Presentation, b *Basis) {
		b.Terms.Conditions = []string{"ALL DOCUMENTS IN ENGLISH"}
		b.Terms.Transhipment, b.Terms.PartialShipments = lettercredit.Prohibited, lettercredit.Prohibited
		b.Terms.PortOfDischarge = "ANY GERMAN PORT"
		b.Terms.ToleranceMinus = 5
		p.Amount = usd("63839")
	})
	codes := func(checks []Check) string {
		var out []string
		for _, c := range checks {
			out = append(out, c.Code)
		}
		return strings.Join(out, " ")
	}
	if got, want := codes(p.Checks(b.Terms, Stages{Elsewhere: b.Elsewhere, Left: usd("67200")})),
		"drawing_below_invoice document_wording goods condition transhipment port_of_discharge drawing_short"; got != want {
		t.Errorf("checks %q, want %q", got, want)
	}
	p, b = prepare(t, func(p *Presentation, b *Basis) {
		b.Terms.PartialShipments, b.Terms.ToleranceMinus, p.Amount = lettercredit.Prohibited, 5, usd("63840")
		p.Documents = slices.Delete(p.Documents, 1, 2)
	})
	if got, want := codes(p.Checks(b.Terms, Stages{Elsewhere: b.Elsewhere, Left: usd("67200")})),
		"drawing_below_invoice document_wording goods on_board_date port_of_loading port_of_discharge"; got != want {
		t.Errorf("checks without a bill of lading %q, want %q", got, want)
	}

	// 960.00 is invoiced and 288.00 is paid otherwise: a drawing below 672.00 asks too little, and no bank says so. A part of
	// the goods is not said to be short when it draws more than its invoice leaves beyond the order's other stages.
	for _, tc := range []struct{ drawn, invoiced, want string }{
		{"67200", "96000", ""},
		{"67199", "96000", "The invoice asks 672.00 USD beyond the order's other payment stages: 671.99 USD is drawn"},
		{"6720", "96000", "The invoice asks 672.00 USD beyond the order's other payment stages: 67.20 USD is drawn"},
		{"33600", "48000", ""},
		{"67200", "", ""},
	} {
		p, _ := prepare(t, func(p *Presentation, b *Basis) {
			p.Instrument, p.LetterID, p.Collection, b.Terms = "documents_against_payment", "", &Collection{}, nil
			p.Amount, p.Documents[0].States.PayableMinor = usd(tc.drawn), tc.invoiced
		})
		got := p.Checks(nil, Stages{Elsewhere: usd("28800"), Left: usd("67200")})
		if (tc.want == "") != (len(got) == 0) || len(got) > 0 && got[0] != (Check{CheckBelowInvoice, tc.want}) {
			t.Errorf("%s drawn of an invoice for %q: %v", tc.drawn, tc.invoiced, got)
		}
	}

	// The letter of credit has room for 705.60, the order's stage it pays is 672.00. Beyond that a person is asked, unless the
	// invoice itself asks more (5 % more goods left), and no matter how the advance is spread over several shipments.
	for name, tc := range map[string]struct{ drawn, invoiced, left, want string }{
		"all the stage asks":                 {"67200", "96000", "67200", ""},
		"the tolerance as well":              {"70560", "96000", "67200", "The order's payment stages by letter of credit leave 672.00 USD: 705.60 USD is drawn"},
		"the tolerance, for more goods":      {"70560", "99360", "67200", ""},
		"more goods, and more than for them": {"70561", "99360", "67200", "The order's payment stages by letter of credit leave 672.00 USD: 705.61 USD is drawn"},
		"half the goods, the advance spread": {"33600", "48000", "67200", ""},
		"half the goods, twice":              {"33601", "48000", "33600", "The order's payment stages by letter of credit leave 336.00 USD: 336.01 USD is drawn"},
		"no invoice":                         {"67201", "", "67200", "The order's payment stages by letter of credit leave 672.00 USD: 672.01 USD is drawn"},
		"the stages are paid already":        {"1", "96000", "0", ""},
	} {
		p, b := prepare(t, func(p *Presentation, _ *Basis) {
			p.Amount, p.Documents[0].States.PayableMinor = usd(tc.drawn), tc.invoiced
		})
		var got []string
		for _, c := range p.Checks(b.Terms, Stages{Elsewhere: usd("28800"), Left: usd(tc.left)}) {
			if c.Code == CheckBeyondStages {
				got = append(got, c.Text)
			}
		}
		if strings.Join(got, "|") != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	// An account in another currency than the letter of credit says nothing of the drawing.
	p, b = prepare(t, nil)
	if got := codes(p.Checks(b.Terms, Stages{Elsewhere: lettercredit.Money("EUR", 2, "0"), Left: lettercredit.Money("EUR", 2, "1")})); strings.Contains(got, "drawing") {
		t.Errorf("stages in another currency: %q", got)
	}
}

// STL-INV-022: an open discrepancy keeps the documents with us; who settles it depends on who raised it.
func TestADiscrepancyKeepsTheDocumentsUntilItIsSettled(t *testing.T) {
	p, b := prepare(t, func(p *Presentation, _ *Basis) { p.Documents[0].Originals = 2 })
	hand := Handover{On: "2027-02-12", Reference: "BP-1", Evidence: []string{"receipt"}}
	if err := p.Present(hand, by("doc.1")); code(err) != CodeDiscrepancyOpen {
		t.Fatalf("presented with a discrepancy open: %v", err)
	}
	same := &Correction{Document: p.Documents[0], On: "2027-02-11"}
	if err := p.Resolve(1, ResolutionCorrected, same, b, nil, by("doc.1")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("corrected by the document presented: %v", err)
	}
	p, b = prepare(t, func(p *Presentation, _ *Basis) { p.Documents[0].Originals = 2 })
	other := draft().Documents[2]
	other.Copies = 9
	if err := p.Resolve(1, ResolutionCorrected, &Correction{Document: other, On: "2027-02-11"}, b, nil, by("doc.1")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("corrected by a packing list: %v", err)
	}

	p, b = prepare(t, func(p *Presentation, _ *Basis) { p.Documents[0].Originals = 2 })
	if err := p.Resolve(1, ResolutionNotADiscrepancy, nil, b, nil, by("doc.1")); code(err) != CodeIndependentReviewRequired {
		t.Fatalf("judged by who prepared it: %v", err)
	}
	three := draft().Documents[0]
	three.Version = 2
	if err := p.Resolve(1, ResolutionCorrected, &Correction{Document: three, On: "2027-02-27"}, b, nil, by("doc.1")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("corrected after the last day: %v", err)
	}
	p, b = prepare(t, func(p *Presentation, _ *Basis) { p.Documents[0].Originals = 2 })
	must(t, p.Resolve(1, ResolutionCorrected, &Correction{Document: three, On: "2027-02-11"}, b, nil, by("doc.1")))
	if d := p.Discrepancies[0]; d.Resolution != ResolutionCorrected || d.CorrectedOn != "2027-02-11" || !p.Documents[0].Replaced || p.Presented("commercial_invoice").Version != 2 {
		t.Fatalf("corrected %+v, documents %+v", d, p.Documents)
	}
	must(t, p.Present(hand, by("doc.1")))

	must(t, p.Respond(Discrepant, "2027-02-15", []string{"CONSIGNEE MISSPELT", "B/L NOT CLEAN"}, []string{"mt734"}, by("treasury.1")))
	if raised(p) != "bank bank" {
		t.Fatalf("the bank's discrepancies: %q", raised(p))
	}
	if err := p.Resolve(2, ResolutionNotADiscrepancy, nil, b, nil, by("credit.1")); code(err) != kernel.CodeInvalidKnownValue {
		t.Fatalf("the bank's judged by us: %v", err)
	}
	paid := Undertaking{Outcome: StatusHonoured, AnsweredOn: "2027-02-18", Evidence: []string{"mt756"}}
	if err := p.Undertake(paid, b.Terms, by("treasury.1")); code(err) != CodeDiscrepancyOpen {
		t.Fatalf("honoured with a discrepancy open: %v", err)
	}
	must(t, p.Resolve(2, ResolutionAcceptedByApplicant, nil, b, []string{"waiver"}, by("doc.1")))
	must(t, p.Respond(Complying, "2027-02-17", nil, []string{"mt752"}, by("treasury.1")))
	if d := p.Discrepancies[2]; d.Resolution != ResolutionAcceptedByBank || !slices.Equal(d.Evidence, []string{"mt752"}) || p.Open() != 0 {
		t.Fatalf("the bank accepts: %+v", d)
	}
	must(t, p.Undertake(paid, b.Terms, by("treasury.1")))
	if p.Status != StatusHonoured || p.Version != 7 {
		t.Fatalf("honoured: %+v", p)
	}
	if err := p.Cancel(by("doc.1")); code(err) != kernel.CodeInvalidState {
		t.Fatalf("cancelled after the undertaking: %v", err)
	}
}

// What a person judged not to be a discrepancy, or the applicant accepted, is not raised again when a document is corrected.
func TestACorrectionJudgesTheDocumentsAgain(t *testing.T) {
	p, b := prepare(t, func(p *Presentation, _ *Basis) {
		p.Documents[0].Originals = 2
		p.Documents[1].States.PortOfDischarge = "DEBRE"
	})
	if raised(p) != "originals_short port_of_discharge" {
		t.Fatalf("raised %q", raised(p))
	}
	must(t, p.Resolve(2, ResolutionNotADiscrepancy, nil, b, nil, by("credit.1")))
	three := draft().Documents[0]
	three.Version, three.States.PayableMinor = 2, "99999"
	must(t, p.Resolve(1, ResolutionCorrected, &Correction{Document: three, On: "2027-02-11"}, b, nil, by("doc.1")))
	if raised(p) != "invoice_amount" || len(p.Discrepancies) != 3 {
		t.Fatalf("after the correction %q: %+v", raised(p), p.Discrepancies)
	}
	// A later bill of lading moves the last day.
	lading := draft().Documents[1]
	lading.Version, lading.States.OnBoard = 2, "2027-02-08"
	three.Version, three.States.PayableMinor = 3, "96000"
	must(t, p.Resolve(3, ResolutionCorrected, &Correction{Document: three, On: "2027-02-11"}, b, nil, by("doc.1")))
	p.raise(Discrepancy{Code: DiscrepancyOther, Source: SourcePerson, Text: "The vessel is misspelt"}, by("doc.1"))
	must(t, p.Resolve(4, ResolutionCorrected, &Correction{Document: lading, On: "2027-02-12"}, b, nil, by("doc.1")))
	if p.LastDay != "2027-03-01" || p.ShippedOn != "2027-02-08" || p.Open() != 0 {
		t.Fatalf("last day %s, shipped %s, open %q", p.LastDay, p.ShippedOn, raised(p))
	}
}

// Two documents missing in the same number are two discrepancies: the one that comes settles its own.
func TestACorrectionSettlesTheDiscrepancyOfItsOwnDocument(t *testing.T) {
	p, b := prepare(t, func(p *Presentation, b *Basis) {
		b.Terms.Documents = append(b.Terms.Documents, lettercredit.RequiredDocument{Kind: "inspection_certificate", Originals: 1, Copies: 2})
		p.Documents = slices.Delete(p.Documents, 2, 3)
	})
	if raised(p) != "document_missing document_missing" {
		t.Fatalf("raised %q", raised(p))
	}
	must(t, p.Resolve(1, ResolutionCorrected, &Correction{Document: draft().Documents[2], On: "2027-02-11"}, b, nil, by("doc.1")))
	if p.Discrepancies[0].Resolution != ResolutionCorrected || p.Discrepancies[1].Status != DiscrepancyOpen {
		t.Fatalf("the packing list came: %+v", p.Discrepancies)
	}
}

func TestPresentedLateIsADiscrepancyUnlessAccepted(t *testing.T) {
	late := Handover{On: "2027-02-27", Reference: "BP-1"}
	p, _ := prepare(t, nil)
	must(t, p.Present(late, by("doc.1")))
	if raised(p) != "presented_late" || p.Status != StatusPresented {
		t.Fatalf("presented late: %q", raised(p))
	}
	// A document that came before the bank took the others corrects nothing: what was presented late stays late.
	list := draft().Documents[2]
	list.Version = 2
	for _, on := range []string{"2027-02-26", "2027-02-27"} {
		q, b := prepare(t, nil)
		must(t, q.Present(late, by("doc.1")))
		if err := q.Resolve(1, ResolutionCorrected, &Correction{Document: list, On: on}, b, nil, by("doc.1")); code(err) != kernel.CodeInvalidKnownValue {
			t.Errorf("presented late and corrected on %s: %v, open %q", on, err, raised(q))
		}
	}
	p, b := prepare(t, func(_ *Presentation, b *Basis) { b.Today = "2027-02-27" })
	must(t, p.Resolve(1, ResolutionAcceptedByApplicant, nil, b, []string{"waiver"}, by("doc.1")))
	must(t, p.Present(late, by("doc.1")))
	if p.Open() != 0 {
		t.Fatalf("accepted before: %q", raised(p))
	}
}

func TestTheUndertakingIsTheOneItWasPresentedFor(t *testing.T) {
	for _, tc := range []struct{ instrument, available, can string }{
		{"letter_of_credit", lettercredit.SightPayment, "honoured refused"},
		{"letter_of_credit", lettercredit.Negotiation, "honoured accepted refused"},
		{"letter_of_credit", lettercredit.Acceptance, "accepted refused"},
		{"letter_of_credit", lettercredit.DeferredPayment, "deferred refused"},
		{"documents_against_payment", "", "honoured refused"},
		{"documents_against_acceptance", "", "accepted refused"},
	} {
		var can []string
		for _, outcome := range []string{StatusHonoured, StatusAccepted, StatusDeferred, StatusRefused} {
			p, b := prepare(t, func(p *Presentation, b *Basis) {
				p.Instrument, b.Terms.AvailableBy = tc.instrument, tc.available
				if tc.available == "" {
					b.Terms = nil
				}
			})
			must(t, p.Present(Handover{On: "2027-02-12"}, by("doc.1")))
			u := Undertaking{Outcome: outcome, AnsweredOn: "2027-02-12"}
			if outcome == StatusAccepted || outcome == StatusDeferred {
				u.MaturesOn = "2027-04-12"
			}
			if err := p.Undertake(u, b.Terms, by("treasury.1")); err == nil {
				can = append(can, outcome)
			} else if code(err) != kernel.CodeInvalidKnownValue {
				t.Errorf("%s %s: %v", tc.instrument, outcome, err)
			}
		}
		if got := strings.Join(can, " "); got != tc.can {
			t.Errorf("%s available by %q can be %q, want %q", tc.instrument, tc.available, got, tc.can)
		}
	}
	// A refusal needs no discrepancy settled; what was drawn is free again.
	p, b := prepare(t, nil)
	must(t, p.Present(Handover{On: "2027-02-12"}, by("doc.1")))
	must(t, p.Respond(Discrepant, "2027-02-14", []string{"STALE"}, nil, by("treasury.1")))
	must(t, p.Undertake(Undertaking{Outcome: StatusRefused, AnsweredOn: "2027-02-15"}, b.Terms, by("treasury.1")))
	if Standing(p.Status) || !Settled(p.Status) {
		t.Errorf("a refused presentation still draws")
	}
}

func TestOrderOfDatesAndStates(t *testing.T) {
	p, b := prepare(t, nil)
	for name, err := range map[string]error{"answered": p.Respond(Complying, "2027-02-12", nil, nil, by("treasury.1")),
		"honoured": p.Undertake(Undertaking{Outcome: StatusHonoured, AnsweredOn: "2027-02-12"}, b.Terms, by("treasury.1"))} {
		if code(err) != kernel.CodeInvalidState {
			t.Errorf("%s before it was presented: %v", name, err)
		}
	}
	if err := p.Present(Handover{On: "2027-02-28"}, by("doc.1")); code(err) != kernel.CodeInvalidKnownValue {
		t.Errorf("presented tomorrow: %v", err)
	}
	must(t, p.Present(Handover{On: "2027-02-12"}, by("doc.1")))
	for name, err := range map[string]error{"answered": p.Respond(Complying, "2027-02-11", nil, nil, by("treasury.1")),
		"answered tomorrow": p.Respond(Complying, "2027-02-28", nil, nil, by("treasury.1")),
		"honoured tomorrow": p.Undertake(Undertaking{Outcome: StatusHonoured, AnsweredOn: "2027-02-28"}, b.Terms, by("treasury.1")),
		"honoured":          p.Undertake(Undertaking{Outcome: StatusHonoured, AnsweredOn: "2027-02-11"}, b.Terms, by("treasury.1")),
		"no discrepancy":    p.Resolve(1, ResolutionAcceptedByBank, nil, b, nil, by("doc.1"))} {
		if code(err) != kernel.CodeInvalidKnownValue {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := p.Present(Handover{On: "2027-02-12"}, by("doc.1")); code(err) != kernel.CodeInvalidState {
		t.Errorf("presented twice: %v", err)
	}
	must(t, p.Cancel(by("doc.1")))
	if Standing(p.Status) || p.Cancelled.Reason != "why" {
		t.Errorf("cancelled %+v", p)
	}
	ai := Act{By: kernel.ActorRef{Kind: kernel.ActorAI, ID: "ai.1"}}
	_, prepared := Prepare(draft(), basis(), nil, ai, "")
	for name, err := range map[string]error{"prepare": prepared, "present": p.Present(Handover{}, ai), "respond": p.Respond(Complying, "", nil, nil, ai),
		"resolve": p.Resolve(1, "", nil, b, nil, ai), "undertake": p.Undertake(Undertaking{}, nil, ai), "cancel": p.Cancel(ai)} {
		if code(err) != kernel.CodePermissionDenied {
			t.Errorf("%s by AI: %v", name, err)
		}
	}
}

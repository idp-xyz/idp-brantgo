package orderdoc

import (
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/document"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/kernel/paper"
)

// words prints order revision r, which compose read into s, in the sections of order-text/0.3.0 (doc.go),
// without the number, and returns the day the document prints.
func words(r *orderrev.Revision, t Template, f Facts, s sheet, at time.Time) (string, map[string][]string, error) {
	refused := func(path, reason string) (string, map[string][]string, error) {
		return "", nil, fail(kernel.CodeReferenceInvalid, path, reason)
	}
	c, err := kernel.NewCurrency(r.Currency.ID, f.Currency.MinorUnits)
	if err != nil {
		return refused("/facts/currency", err.Error())
	}
	zone := f.Sequence.TimeZone
	day, err := paper.Day(at, zone)
	if err != nil {
		return refused("/facts/sequence", "The number sequence counts its days in a named time zone")
	}
	out := map[string][]string{
		SectionSeller:   {"Seller: " + s.sellerName, s.sellerAddress, "Registration: " + s.sellerReg + " | Country: " + paper.Country(paper.En, s.sellerCountry)},
		SectionBuyer:    {"Buyer: " + s.buyerName, s.buyerAddress, "Contact: " + s.contact},
		SectionTerms:    {"Terms: " + paper.Terms(s.incoterm, s.namedPlace, s.edition)},
		SectionDelivery: {document.DeliveryWords(r.Terms.Delivery)}, SectionSignatures: {"Signatures:", "Seller: " + s.sellerName, "Buyer: " + s.buyerName},
		SectionBank: s.bank,
	}
	if out[SectionIdentity], err = identity(r, t, f, day); err != nil {
		return "", nil, err
	}
	if !blank(s.responsibility) {
		out[SectionTerms] = append(out[SectionTerms], s.responsibility)
	}
	if !blank(s.note) {
		out[SectionNotes] = []string{s.note}
	}
	if len(s.clauses) > 0 {
		out[SectionClauses] = strings.Split(block(s, SectionClauses), "\n") // as every version numbers them
	}
	if s.legal != nil {
		if out[SectionLaw], err = document.LegalWords(*r.LegalTerms, "/revision/legal_terms"); err != nil {
			return "", nil, err
		}
	}

	lines := make([]paper.Line, len(r.Lines))
	for i, l := range r.Lines {
		a, _ := r.LineAmounts(l.LineID)
		lines[i] = paper.Line{ID: l.LineID, Code: l.Sku.SkuID, Name: f.Items[l.Sku].Name, Quantity: l.Quantity, Unit: l.Unit.ID,
			UnitPrice: l.UnitPrice, PriceBasis: l.PriceBasisQuantity, Discount: l.DiscountRatio, Sums: document.Sums(a)}
	}
	charges := make([]paper.Charge, len(r.Charges))
	for i, x := range r.Charges {
		name := f.Fees[x.FeeCategory]
		if blank(name) {
			return refused("/facts/fees/"+x.FeeCategory.ID, "The fee category's name is needed")
		}
		a, _ := r.ChargeAmounts(x.ChargeID)
		charges[i] = paper.Charge{Name: name, Included: x.Inclusion == quote.InclusionIncludedInLine, LineID: x.IncludedLineID, Sums: document.Sums(a)}
	}
	const notMinor = "An amount is an integer of minor units"
	if out[SectionLines], err = paper.Goods(paper.En, c, lines, charges); err != nil {
		return refused("/revision/amounts", notMinor)
	}
	if out[SectionTotals], err = paper.Totals(paper.En, c, paper.Sums{Net: r.Amounts.Net, Tax: r.Amounts.Tax, Payable: r.Amounts.Payable}); err != nil {
		return refused("/revision/amounts", notMinor)
	}
	if out[SectionPayments], err = document.PaymentWords(c, r.Amounts.Payments, statedPlan(r)); err != nil {
		return refused("/revision/amounts/payments", notMinor)
	}
	return day, out, nil
}

// identity prints the section identity below the number: the version, the day, and the papers a customer
// knows the order by. A reference nothing gives a number for has no line.
func identity(r *orderrev.Revision, t Template, f Facts, day string) ([]string, error) {
	var out []string
	add := func(label, value string) {
		if !blank(value) {
			out = append(out, label+value)
		}
	}
	if r.Number > 1 {
		add("Version: ", strconv.FormatInt(r.Number, 10))
	}
	add("Date: ", day)
	if t.DocumentKind == KindProformaInvoice {
		add("Sales contract: ", paper.Dated(paper.En, f.Contract.Number, f.Contract.Day))
	}
	add("Quotation: ", r.Source.Number) // an opening order has none
	add("Buyer's order number: ", f.CustomerOrder)
	if o := r.Opening; o != nil {
		cutoff, err := kernel.ParseTimestamp(o.CutoffAt)
		if err != nil {
			return nil, fail(kernel.CodeReferenceInvalid, "/revision/opening/cutoff_at", "The cutoff is a UTC timestamp")
		}
		until, err := paper.Until(cutoff, f.Sequence.TimeZone)
		if err != nil {
			return nil, fail(kernel.CodeReferenceInvalid, "/facts/sequence", "The number sequence counts its days in a named time zone")
		}
		add("Original order: ", paper.Dated(paper.En, o.Number, o.ContractDate))
		add("Quantities and amounts: ", "what was still open of it at "+until+", or as amended since")
	}
	if r.Amendment != nil {
		if f.Amendment.At.IsZero() {
			return nil, fail(kernel.CodeReferenceInvalid, "/facts/amendment", "The day the amendment was applied is needed")
		}
		number := f.Amendment.Number
		if number == "" {
			number = strconv.FormatInt(r.Number-1, 10)
		}
		applied, err := paper.Day(f.Amendment.At, f.Sequence.TimeZone)
		if err != nil {
			return nil, fail(kernel.CodeReferenceInvalid, "/facts/sequence", "The number sequence counts its days in a named time zone")
		}
		add("Amendment: ", paper.Dated(paper.En, number, applied))
	}
	if t.DocumentKind == KindProformaInvoice {
		out = append(out, "Not a commercial invoice or a tax invoice.")
	}
	return out, nil
}

// BankAccountOf returns the POL bank_account revision that entries, a document's commit evidence, say was in
// force when the document was sealed, nil when the document prints no account. Every version that prints one
// is sealed under POL's guard of that revision, so the record says it whether or not the paper does.
func BankAccountOf(entries []quote.Entry) *quote.Ref {
	for _, e := range entries {
		ref, ok := strings.CutPrefix(e.Name, "pol:"+KindBankAccount+":")
		i := strings.LastIndexByte(ref, '@')
		if !ok || i < 1 {
			continue
		}
		if revision, err := strconv.ParseInt(ref[i+1:], 10, 64); err == nil && revision > 0 {
			return &quote.Ref{Kind: KindBankAccount, ID: ref[:i], Revision: revision}
		}
	}
	return nil
}

package purchaseorderdoc

import (
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/kernel/paper"
)

// Facts are what a document prints that the sealed document names by reference only, each read by the command
// before its transaction. Compose refuses a fact of another reference (REFERENCE_INVALID at /facts/<member>). A
// SKU's, a unit's and a currency's ID is its code, so they need none.
type Facts struct {
	// Buyer is the company as its profile in force names it (POL company_profile, whose ID is the company's).
	Buyer Buyer
	// Supplier is the supplier at its latest confirmed revision (PTY), with the address the paper goes to.
	Supplier Supplier
	// Names name each specification revision the lines buy (CAT).
	Names map[draft.DocSku]string
	// SupplierCodes are the supplier's own codes of our SKUs as CAT's item code mappings hold them, for the lines
	// whose supply condition states none.
	SupplierCodes map[string]string
	// PaymentTerms and TradeTerms are the revisions the sealed document binds (POL).
	PaymentTerms PaymentTerms
	TradeTerms   TradeTerms
	// Before is the revision the document takes the place of; needed from revision 2.
	Before Before
}

// Buyer is a POL company_profile revision and what a document prints of it.
type Buyer struct {
	Ref            draft.DocRef
	LegalName      string
	RegistrationNo string
	Country        string
	Address        string
}

// Supplier is a PTY party at a confirmed revision and what a document prints of it. Address and Country are ""
// when PTY holds no address of it.
type Supplier struct {
	PartyID  string
	Revision int64
	Name     string
	Address  string
	Country  string
}

// PaymentTerms is a POL payment_terms revision: its stages in order.
type PaymentTerms struct {
	Ref      draft.DocRef
	DayBasis string
	Stages   []Stage
}

// Stage is a payment stage: its share in percent, its trigger, the days after it and the instrument it is paid by.
type Stage struct {
	Percent    string
	Trigger    string
	Days       int
	Instrument string
}

// TradeTerms is a POL trade_terms revision and what a document prints of it.
type TradeTerms struct {
	Ref                draft.DocRef
	Incoterm           string
	Edition            string
	NamedPlace         string
	ResponsibilityNote string
}

// Before is the revision a document takes the place of: the day its own paper prints (Day), or, when it had
// none, the instant it came into force (At: when the order was sent, or the change applied).
type Before struct {
	Day string
	At  time.Time
}

// labels are the words of one language besides those of package paper.
type labels struct {
	buyer, supplier, registration, country, sep string
	number, revision, date                      string
	terms, payments, clauses, signatures        string
	delivery, deliveryOf, deliveryOfEnd         string
	eachDay, zoneOpen, zoneClose, at            string
	milestones                                  map[string]string
}

var layouts = map[string]labels{
	LanguageEn: {buyer: "Buyer: ", supplier: "Supplier: ", registration: "Registration: ", country: "Country: ", sep: " | ", number: "Number: ",
		revision: "Revision: ", date: "Date: ", terms: "Terms: ", payments: "Payment terms:", clauses: "Clauses:", signatures: "Signatures:",
		delivery: "Delivery: ", deliveryOf: "Delivery, ", deliveryOfEnd: ": ", eachDay: "on the day stated for each line", zoneOpen: " (", zoneClose: "), ",
		at: " at ", milestones: map[string]string{"goods_ready": "goods ready", "handover": "goods handed over", "arrival": "goods arrived"}},
	LanguageZhCN: {buyer: "买方：", supplier: "供应商：", registration: "注册号：", country: "国家：", sep: " | ", number: "编号：", revision: "版次：",
		date: "日期：", terms: "贸易术语：", payments: "付款条件：", clauses: "条款：", signatures: "签署：", delivery: "交货：", deliveryOf: "交货（",
		deliveryOfEnd: "）：", eachDay: "按各行所列日期", zoneOpen: "（", zoneClose: "），", at: "，地点 ",
		milestones: map[string]string{"goods_ready": "货物备妥", "handover": "货物交付", "arrival": "货物到达"}},
}

// compose prints sealed document doc and facts f in the sections of template t, but for the section identity,
// which has the number and the days.
func compose(doc draft.Document, t Template, f Facts) (map[string][]string, error) {
	w := layouts[t.Language]
	invalid := func(path, reason string) (map[string][]string, error) {
		return nil, fail(kernel.CodeReferenceInvalid, path, reason)
	}
	c, err := kernel.NewCurrency(doc.Currency, doc.MinorUnits)
	if err != nil {
		return invalid("/document/currency", err.Error())
	}
	switch {
	case f.Buyer.Ref.Kind != KindCompanyProfile || f.Buyer.Ref.ID != doc.Scope.Company || f.Buyer.Ref.Revision < 1 || blank(f.Buyer.LegalName) ||
		blank(f.Buyer.Address):
		return invalid("/facts/buyer", "The profile of the company that buys is needed whole")
	case f.Supplier.PartyID != doc.Supplier.PartyID || f.Supplier.Revision < 1 || blank(f.Supplier.Name):
		return invalid("/facts/supplier", "The supplier's confirmed name is needed")
	case f.PaymentTerms.Ref != doc.PaymentTermsRef || len(f.PaymentTerms.Stages) == 0:
		return invalid("/facts/payment_terms", "The terms of payment the order binds are needed")
	case f.TradeTerms.Ref != doc.TradeTermsRef || blank(f.TradeTerms.Incoterm):
		return invalid("/facts/trade_terms", "The trade terms the order binds are needed")
	}
	out := map[string][]string{
		SectionBuyer:      {w.buyer + f.Buyer.LegalName, f.Buyer.Address, w.registration + f.Buyer.RegistrationNo + w.sep + w.country + paper.Country(t.Language, f.Buyer.Country)},
		SectionSupplier:   {w.supplier + f.Supplier.Name},
		SectionTerms:      {w.terms + paper.Terms(f.TradeTerms.Incoterm, f.TradeTerms.NamedPlace, f.TradeTerms.Edition)},
		SectionPayments:   {w.payments},
		SectionSignatures: {w.signatures, w.buyer + f.Buyer.LegalName, w.supplier + f.Supplier.Name},
	}
	if !blank(f.Supplier.Address) {
		out[SectionSupplier] = append(out[SectionSupplier], f.Supplier.Address)
	}
	if !blank(f.Supplier.Country) {
		out[SectionSupplier] = append(out[SectionSupplier], w.country+paper.Country(t.Language, f.Supplier.Country))
	}
	if !blank(f.TradeTerms.ResponsibilityNote) {
		out[SectionTerms] = append(out[SectionTerms], f.TradeTerms.ResponsibilityNote)
	}
	for _, s := range f.PaymentTerms.Stages {
		out[SectionPayments] = append(out[SectionPayments], s.Percent+"% "+paper.Stage{Trigger: s.Trigger, Days: s.Days, DayBasis: f.PaymentTerms.DayBasis,
			Instrument: s.Instrument}.When(t.Language))
	}
	if len(t.Clauses) > 0 {
		out[SectionClauses] = []string{w.clauses}
		for i, x := range t.Clauses {
			out[SectionClauses] = append(out[SectionClauses], strconv.Itoa(i+1)+". "+x)
		}
	}
	if !blank(t.FooterNote) {
		out[SectionNotes] = []string{t.FooterNote}
	}
	if out[SectionLines], err = goods(doc, t.Language, c, f); err != nil {
		return nil, err
	}
	if out[SectionTotals], err = paper.Totals(t.Language, c, paper.Sums{Net: doc.Totals.NetMinor, Tax: doc.Totals.TaxMinor, Payable: doc.Totals.GrossMinor}); err != nil {
		return invalid("/document/totals", "An amount is an integer of minor units")
	}
	out[SectionDelivery], err = delivery(doc, w, t.Language)
	return out, err
}

// goods prints the lines and, for those priced by steps of their quantity, the prices. The lines' amounts are
// the totals, or the document is refused: no figure stands on it that does not add up.
func goods(doc draft.Document, language string, c kernel.Currency, f Facts) ([]string, error) {
	groups := map[string]draft.DocGroup{}
	for _, g := range doc.PriceGroups {
		groups[g.GroupID] = g
	}
	var steps []paper.PurchasePrices
	stepped := map[string]int{}
	lines := make([]paper.PurchaseLine, len(doc.Lines))
	var net, tax, gross big.Int
	for i, l := range doc.Lines {
		at := "/document/lines/" + strconv.Itoa(i)
		g, ok := groups[l.PriceGroupID]
		if !ok || len(g.AppliedTiers) == 0 || g.UnitRef != l.UnitRef {
			return nil, fail(kernel.CodeReferenceInvalid, at+"/price_group_id", "The price of the line is not in the document")
		}
		name := f.Names[l.Sku]
		if blank(name) {
			return nil, fail(kernel.CodeReferenceInvalid, "/facts/names/"+l.Sku.SkuID, "The name of the goods is needed")
		}
		code := l.SupplierItemCode
		if blank(code) {
			code = f.SupplierCodes[l.Sku.SkuID]
		}
		x := paper.PurchaseLine{ID: l.OrderLineID, Code: l.Sku.SkuID, SupplierCode: code, Name: name, Quantity: l.PurchaseQuantity, Unit: l.UnitRef.ID,
			PriceBasis: g.PriceBasisQuantity, TaxBasis: g.TaxPriceBasis, TaxRate: g.TaxRate, Day: l.Delivery.SupplierDate,
			Sums: paper.Sums{Net: l.NetMinor, Tax: l.TaxMinor, Payable: l.GrossMinor}}
		if len(g.AppliedTiers) == 1 {
			x.UnitPrice = g.AppliedTiers[0].UnitPrice
		} else {
			j, seen := stepped[g.GroupID]
			if !seen {
				j = len(steps)
				stepped[g.GroupID] = j
				p := paper.PurchasePrices{Quantity: g.Quantity, Unit: g.UnitRef.ID, PriceBasis: g.PriceBasisQuantity}
				for _, tier := range g.AppliedTiers {
					p.Steps = append(p.Steps, paper.PriceStep{Quantity: tier.Quantity, UnitPrice: tier.UnitPrice})
				}
				steps = append(steps, p)
			}
			steps[j].LineIDs = append(steps[j].LineIDs, l.OrderLineID)
		}
		lines[i] = x
		if !add(&net, l.NetMinor) || !add(&tax, l.TaxMinor) || !add(&gross, l.GrossMinor) {
			return nil, fail(kernel.CodeReferenceInvalid, at, "An amount is an integer of minor units")
		}
	}
	if net.String() != doc.Totals.NetMinor || tax.String() != doc.Totals.TaxMinor || gross.String() != doc.Totals.GrossMinor ||
		net.Add(&net, &tax).Cmp(&gross) != 0 {
		return nil, fail(kernel.CodeReferenceInvalid, "/document/totals", "The totals are not the sums of the lines")
	}
	out, err := paper.Purchase(language, c, lines, steps)
	if err != nil {
		return nil, fail(kernel.CodeReferenceInvalid, "/document/lines", err.Error())
	}
	return out, nil
}

func add(sum *big.Int, minor string) bool {
	n, ok := new(big.Int).SetString(minor, 10)
	if ok {
		sum.Add(sum, n)
	}
	return ok
}

// delivery says what the day of each line is the day of and where: once when the lines agree, else for the lines
// that do.
func delivery(doc draft.Document, w labels, language string) ([]string, error) {
	ids := make([]string, len(doc.Lines))
	for i, l := range doc.Lines {
		ids[i] = l.OrderLineID
	}
	number := paper.LineNumbers(ids)
	type term struct{ milestone, place, zone string }
	var terms []term
	of := map[term][]int{}
	for _, l := range slices.SortedFunc(slices.Values(doc.Lines), func(a, b draft.DocLine) int { return number[a.OrderLineID] - number[b.OrderLineID] }) {
		d := l.Delivery
		if blank(d.SupplierDate) || blank(d.TimeZone) || blank(d.Place) {
			return nil, fail(kernel.CodeReferenceInvalid, "/document/lines", "A line is delivered on a day at a place")
		}
		t := term{d.Milestone, d.Place, d.TimeZone}
		if of[t] == nil {
			terms = append(terms, t)
		}
		of[t] = append(of[t], number[l.OrderLineID])
	}
	var out []string
	for _, t := range terms {
		what, ok := w.milestones[t.milestone]
		if !ok {
			what = strings.ReplaceAll(t.milestone, "_", " ")
		}
		head := w.delivery
		if len(terms) > 1 {
			head = w.deliveryOf + paper.NumberedLines(language, of[t]...) + w.deliveryOfEnd
		}
		out = append(out, head+w.eachDay+w.zoneOpen+t.zone+w.zoneClose+what+w.at+t.place)
	}
	return out, nil
}

// text renders the sections in t's order.
func text(t Template, sections map[string][]string) []byte {
	var b strings.Builder
	b.WriteString(t.Title)
	b.WriteString("\n")
	for _, name := range t.Sections {
		if lines := sections[name]; len(lines) > 0 {
			b.WriteString("\n" + strings.Join(lines, "\n") + "\n")
		}
	}
	return []byte(b.String())
}

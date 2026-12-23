package purchaseorderdoc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var (
	pcs, set  = ref("unit", "PCS"), ref("unit", "SET")
	issuedAt  = time.Date(2026, 12, 23, 18, 30, 0, 0, time.UTC) // the 24th in Shanghai
	hash      = strings.Repeat("a", 64)
	poNumber  = Issued{Number: "PO-2026-000123", Sequence: ref(KindNumberSequence, "po"), TimeZone: "Asia/Shanghai"}
	templates = map[string]Template{
		LanguageZhCN: {Ref: ref(KindTemplate, "po.zh"), ContentHash: hash, Language: LanguageZhCN, RendererVersion: RendererVersion, Title: "采购订单",
			Sections: []string{"identity", "buyer", "supplier", "lines", "totals", "delivery", "terms", "payments", "clauses", "signatures", "notes"},
			Clauses:  []string{"每行实际交货数量与订购数量的差异不得超过 1%。", "包装：每件独立包装，外箱注明货号与数量。"}, FooterNote: "请于三个工作日内签字回传。合成数据，非真实交易。"},
		LanguageEn: {Ref: ref(KindTemplate, "po.en"), ContentHash: hash, Language: LanguageEn, RendererVersion: RendererVersion, Title: "PURCHASE ORDER",
			Sections: []string{"identity", "buyer", "supplier", "lines", "totals", "delivery", "terms", "payments", "clauses", "signatures", "notes"},
			Clauses: []string{"The quantity delivered of a line differs from the quantity ordered by no more than 1%.",
				"Packing: each piece on its own, the item and quantity on the outer carton."},
			FooterNote: "Please sign and return within three working days. Synthetic data, no actual trade."},
	}
)

func ref(kind, id string) draft.DocRef { return draft.DocRef{Kind: kind, ID: id, Revision: 1} }

func sku(id string) draft.DocSku { return draft.DocSku{SkuID: id, SpecRevision: 1} }

// flat is a price group of one price.
func flat(id, unit, basis, price, taxBasis, rate string) draft.DocGroup {
	return draft.DocGroup{GroupID: id, UnitRef: ref("unit", unit), PricingMode: draft.ModeFlat, PriceBasisQuantity: basis, TaxPriceBasis: taxBasis, TaxRate: rate,
		AppliedTiers: []draft.DocTier{{LowerInclusive: "0", UnitPrice: price, Quantity: "1"}}}
}

func line(id, item, code string, unit draft.DocRef, quantity, group, net, tax, gross, day string) draft.DocLine {
	return draft.DocLine{OrderLineID: id, RfqLineID: "secret-rfq-line", Sku: sku(item), UnitRef: unit, SupplierItemCode: code, OrderQuantity: "777777",
		AllocatedQuantity: "666666", OverbuyQuantity: "555555", PurchaseQuantity: quantity, PriceGroupID: group, NetMinor: net, TaxMinor: tax, GrossMinor: gross,
		CostMinor: "444444", SoldCostMinor: "333333", OverbuyCostMinor: "222222", Overbuy: &draft.DocOverbuy{Quantity: "555555", Reason: "secret-overbuy-reason"},
		Delivery: draft.DocDelivery{Milestone: "goods_ready", Place: "CNSHA", TimeZone: "Asia/Shanghai", SupplierDate: day, RequiredDate: "2099-09-09", SlackDays: 98765}}
}

// document is a sealed purchase of currency c; everything of ours that is not the supplier's to know has a
// value no paper has.
func document(c string, minorUnits int, groups []draft.DocGroup, lines []draft.DocLine, net, tax, gross string) draft.Document {
	return draft.Document{Contract: draft.DocumentContract, Scope: draft.DocScope{Tenant: "secret-tenant", Company: "synth.cn"}, DraftID: "secret-draft",
		Order: draft.DocOrder{OrderID: "secret-order", OrderRevision: 1, OrderHash: "secret-order-hash", OldNumber: "SC-SECRET-1", QuoteID: "secret-quote",
			OrderReviewID: "secret-review", CustomerID: "secret-customer", RequiredDelivery: draft.DocRequired{Date: "2099-09-09"}},
		Supplier: draft.DocParty{PartyID: "supplier.1", RowVersion: 7}, CurrencyRef: ref("currency", c), PaymentTermsRef: ref(KindPaymentTerms, "secret-payment"),
		TradeTermsRef: ref(KindTradeTerms, "secret-trade"), Currency: c, MinorUnits: minorUnits, PriceGroups: groups, Lines: lines,
		Totals:          draft.DocTotals{NetMinor: net, TaxMinor: tax, GrossMinor: gross, CostMinor: "444444"},
		CostingSnapshot: draft.DocCosting{SnapshotID: "secret-snapshot", ResultHash: "secret-result"}, SelectionReason: "secret-selection-reason",
		PreparedBy: draft.DocActor{Kind: "human", ID: "secret-buyer"}}
}

func facts(language string) Facts {
	f := Facts{Buyer: Buyer{Ref: ref(KindCompanyProfile, "synth.cn"), LegalName: "合成进出口有限公司", RegistrationNo: "SYNTHETIC-0001", Country: "CN", Address: "上海市合成路 1 号"},
		Supplier:     Supplier{PartyID: "supplier.1", Revision: 3, Name: "合成照明厂", Address: "宁波市合成工业区 8 号", Country: "CN"},
		Names:        map[draft.DocSku]string{sku("LED-12W"): "LED 面板灯 12 W", sku("LED-18W"): "LED 面板灯 18 W", sku("DRV-5"): "驱动电源", sku("KIT"): "安装套件"},
		PaymentTerms: PaymentTerms{Ref: ref(KindPaymentTerms, "secret-payment"), DayBasis: "calendar", Stages: []Stage{{Percent: "30", Trigger: "order_confirmed"}, {Percent: "70", Trigger: "after_shipment", Days: 30}}},
		TradeTerms:   TradeTerms{Ref: ref(KindTradeTerms, "secret-trade"), Incoterm: "FOB", Edition: "2020", NamedPlace: "Shanghai, China", ResponsibilityNote: "The supplier clears the goods for export."}}
	if language == LanguageEn {
		f.Buyer.LegalName, f.Buyer.Address = "SYNTHETIC Trading Co., Ltd.", "1 Synthetic Road, Shanghai"
		f.Supplier.Name, f.Supplier.Address = "SYNTHETIC Lighting Factory", "8 Synthetic Industrial Park, Ningbo"
		f.Names = map[draft.DocSku]string{sku("LED-12W"): "LED panel light 12 W", sku("LED-18W"): "LED panel light 18 W", sku("DRV-5"): "Driver", sku("KIT"): "Mounting kit"}
		f.TradeTerms.ResponsibilityNote = ""
	}
	return f
}

// many are four lines of one yen order: a price of a hundred pieces, two lines priced together by steps, one
// that bears no tax, and days and places that differ.
func many() draft.Document {
	together := draft.DocGroup{GroupID: "g2", UnitRef: pcs, Quantity: "1200", PricingMode: draft.ModeGraduated, PriceBasisQuantity: "1", TaxPriceBasis: "exclusive",
		TaxRate: "0.1", AppliedTiers: []draft.DocTier{{LowerInclusive: "0", UpperExclusive: "500", UnitPrice: "1200", Quantity: "500"},
			{LowerInclusive: "500", UnitPrice: "1100", Quantity: "700"}}}
	lines := []draft.DocLine{
		line("L10", "KIT", "", set, "40", "g3", "80000", "8000", "88000", "2027-03-01"),
		line("L2", "LED-18W", "B-180", pcs, "700", "g2", "799167", "79917", "879084", "2027-02-20"),
		line("L1", "LED-12W", "B-120", pcs, "10000", "g1", "8600000", "860000", "9460000", "2027-02-10"),
		line("L3", "DRV-5", "", pcs, "500", "g2", "570833", "57083", "627916", "2027-02-20"),
	}
	lines[0].Delivery.Milestone, lines[0].Delivery.Place = "arrival", "JPOSA"
	return document("JPY", 0, []draft.DocGroup{flat("g1", "PCS", "100", "86000", "exclusive", "0.1"), together, flat("g3", "SET", "1", "2000", "exclusive", "0.1")},
		lines, "10050000", "1005000", "11055000")
}

func one() draft.Document {
	return document("KWD", 3, []draft.DocGroup{flat("g1", "PCS", "1", "0.4125", "inclusive", "0.05")},
		[]draft.DocLine{line("L1", "LED-12W", "", pcs, "10000", "g1", "3928571", "196429", "4125000", "2027-02-10")}, "3928571", "196429", "4125000")
}

func generate(t *testing.T, s Subject, tm Template, f Facts) *Generated {
	t.Helper()
	p, err := Prepare(s, tm, f, issuedAt)
	if err != nil {
		t.Fatal(err)
	}
	g, err := p.Generate(poNumber)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// golden compares content with testdata/<name>; BRANT_UPDATE_PAPERS=1 writes it, and a person reads what it wrote.
func golden(t *testing.T, name string, content []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv("BRANT_UPDATE_PAPERS") == "1" {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil || string(want) != string(content) {
		t.Errorf("%s: %v\n%s\nwant\n%s", name, err, content, want)
	}
}

func subject(revision int64, doc draft.Document) Subject {
	return Subject{CommitmentID: "secret-commitment", Revision: revision, Hash: hash, Document: doc}
}

// The papers, whole, in both languages: one line in dinars at revision 2, and many in yen.
func TestPapers(t *testing.T) {
	for _, language := range Languages() {
		f := facts(language)
		golden(t, "many-"+language+".txt", generate(t, subject(1, many()), templates[language], f).File.Content)
		f.Before = Before{Day: "2026-12-20"}
		g := generate(t, subject(2, one()), templates[language], f)
		golden(t, "revision2-"+language+".txt", g.File.Content)
		if b := g.Binding; g.File.Name != "PO-2026-000123-r2-"+language+".txt" || b.Day != "2026-12-24" || b.Revision != 2 || b.RevisionHash != hash ||
			b.ContentSHA256 != draft.Hash(g.File.Content) || b.SizeBytes != len(g.File.Content) || Verify(b, g.File.Content) != nil {
			t.Errorf("binding %+v", b)
		}
	}
}

// What is ours stays with us: nothing the sealed document says of the customer, their order, the costing, the
// split of a quantity or the reasons, and none of our IDs, revisions and hashes, is on the paper, in either
// language, one line or many.
func TestNothingOfOursIsOnThePaper(t *testing.T) {
	for _, language := range Languages() {
		for _, doc := range []draft.Document{one(), many()} {
			for _, revision := range []int64{1, 2} {
				f := facts(language)
				f.Before = Before{At: issuedAt}
				text := string(generate(t, subject(revision, doc), templates[language], f).File.Content)
				for _, ours := range []string{"secret", "SECRET", "synth.cn", "supplier.1", hash, "777777", "777,777", "666666", "666,666", "555555", "555,555",
					"444444", "444,444", "4,444.44", "333333", "222222", "2099", "98765", "@", "po.zh", "po.en", "goods_ready", "RFQ", "L10", "g1"} {
					if strings.Contains(text, ours) {
						t.Errorf("%s revision %d prints %q:\n%s", language, revision, ours, text)
					}
				}
			}
		}
	}
}

// The revision before is named by the day its own paper prints, else by the instant it came into force, in the
// zone the number's sequence counts its days in.
func TestTheDayBefore(t *testing.T) {
	f := facts(LanguageEn)
	f.Before = Before{At: time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC)}
	if text := string(generate(t, subject(3, one()), templates[LanguageEn], f).File.Content); !strings.Contains(text, "Revision: 3, replaces revision 2 of 2026-12-20\n") {
		t.Error(text)
	}
	record := func(revision int64, language, day string) Record {
		return Record{Binding: Binding{Number: "PO-1", Revision: revision, Language: language, Day: day}}
	}
	records := []Record{record(1, LanguageZhCN, "2026-12-20"), record(1, LanguageEn, "2026-12-22"), record(2, LanguageEn, "2026-12-28")}
	for _, c := range []struct {
		revision int64
		language string
		want     string
	}{{2, LanguageEn, "2026-12-22"}, {2, LanguageZhCN, "2026-12-20"}, {2, "fr", "2026-12-20"}, {3, LanguageZhCN, "2026-12-28"}, {1, LanguageEn, ""}} {
		if got := DayBefore(records, c.revision, c.language); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	if err := Free(records, 2, LanguageZhCN); err != nil {
		t.Error(err)
	}
	if rej, ok := kernel.AsRejection(Free(records, 1, LanguageEn)); !ok || rej.Code != CodeBusinessKeyConflict || rej.Category != kernel.CategoryConflict {
		t.Error(rej)
	}
}

// A supplier's code that no supply condition states is CAT's; a condition's own goes first. An address PTY does
// not hold is no line.
func TestWhatIsKnownOfTheSupplier(t *testing.T) {
	f := facts(LanguageEn)
	f.SupplierCodes = map[string]string{"KIT": "K-9", "LED-12W": "not-this-one"}
	f.Supplier.Address, f.Supplier.Country = "", ""
	text := string(generate(t, subject(1, many()), templates[LanguageEn], f).File.Content)
	if !strings.Contains(text, "4 | KIT | K-9 | ") || !strings.Contains(text, "1 | LED-12W | B-120 | ") || strings.Contains(text, "not-this-one") ||
		!strings.Contains(text, "\n\nSupplier: SYNTHETIC Lighting Factory\n\n") {
		t.Error(text)
	}
}

func TestPrepareRefuses(t *testing.T) {
	type input struct {
		s Subject
		t Template
		f Facts
	}
	for name, c := range map[string]struct {
		edit func(*input)
		want string
	}{
		"no revision":               {func(x *input) { x.s.Revision = 0 }, "REFERENCE_INVALID /document"},
		"no line":                   {func(x *input) { x.s.Document.Lines = nil }, "REFERENCE_INVALID /document"},
		"another kind of template":  {func(x *input) { x.t.Ref.Kind = "order_document_template" }, "REFERENCE_INVALID /template/ref"},
		"another renderer":          {func(x *input) { x.t.RendererVersion = "order-text/0.3.0" }, "DEPENDENCY_NOT_SUPPORTED /template/renderer_version"},
		"another language":          {func(x *input) { x.t.Language = "ar" }, "DEPENDENCY_NOT_SUPPORTED /template/language"},
		"no title":                  {func(x *input) { x.t.Title = " " }, "REFERENCE_INVALID /template/title"},
		"a section twice":           {func(x *input) { x.t.Sections = append(x.t.Sections, "lines") }, "REFERENCE_INVALID /template/sections/11"},
		"a section missing":         {func(x *input) { x.t.Sections = x.t.Sections[1:] }, "REFERENCE_INVALID /template/sections"},
		"clauses unlisted":          {func(x *input) { x.t.Clauses = nil }, "REFERENCE_INVALID /template/clauses"},
		"a blank clause":            {func(x *input) { x.t.Clauses = []string{" "} }, "REFERENCE_INVALID /template/clauses/0"},
		"revision 2 of no day":      {func(x *input) { x.s.Revision = 2 }, "REFERENCE_INVALID /facts/before"},
		"another company's profile": {func(x *input) { x.f.Buyer.Ref.ID = "synth.hk" }, "REFERENCE_INVALID /facts/buyer"},
		"another supplier":          {func(x *input) { x.f.Supplier.PartyID = "supplier.2" }, "REFERENCE_INVALID /facts/supplier"},
		"other payment terms":       {func(x *input) { x.f.PaymentTerms.Ref.Revision = 2 }, "REFERENCE_INVALID /facts/payment_terms"},
		"other trade terms":         {func(x *input) { x.f.TradeTerms.Ref.ID = "x" }, "REFERENCE_INVALID /facts/trade_terms"},
		"goods without a name":      {func(x *input) { x.f.Names = nil }, "REFERENCE_INVALID /facts/names/LED-12W"},
		"a line of no price":        {func(x *input) { x.s.Document.Lines[0].PriceGroupID = "g9" }, "REFERENCE_INVALID /document/lines/0/price_group_id"},
		"no day":                    {func(x *input) { x.s.Document.Lines[0].Delivery.SupplierDate = "" }, "REFERENCE_INVALID /document/lines"},
		"a net that does not add":   {func(x *input) { x.s.Document.Totals.NetMinor = "3928572" }, "REFERENCE_INVALID /document/totals"},
		"a total that does not add": {func(x *input) {
			x.s.Document.Lines[0].GrossMinor, x.s.Document.Totals.GrossMinor = "4125001", "4125001"
		}, "REFERENCE_INVALID /document/totals"},
		"no integer of minor units": {func(x *input) { x.s.Document.Lines[0].TaxMinor = "1.5" }, "REFERENCE_INVALID /document/lines/0"},
		"no UTF-8":                  {func(x *input) { x.t.FooterNote = "\xff" }, "REFERENCE_INVALID /"},
		"too long":                  {func(x *input) { x.t.FooterNote = strings.Repeat("x", MaxDocumentBytes) }, "CALCULATION_LIMIT_EXCEEDED /"},
	} {
		x := input{subject(1, one()), templates[LanguageEn], facts(LanguageEn)}
		x.t.Sections, x.t.Clauses = slices.Clone(x.t.Sections), slices.Clone(x.t.Clauses)
		c.edit(&x)
		_, err := Prepare(x.s, x.t, x.f, issuedAt)
		rej, ok := kernel.AsRejection(err)
		if !ok || rej.Code+" "+rej.Fields[0].Path != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
	}
}

// POL's answer is at fault when it names no number or no sequence: an error, no refusal of the request.
func TestGenerateNeedsPOLsAnswer(t *testing.T) {
	p, err := Prepare(subject(1, one()), templates[LanguageEn], facts(LanguageEn), issuedAt)
	if err != nil {
		t.Fatal(err)
	}
	for name, is := range map[string]Issued{
		"no number":   {Sequence: poNumber.Sequence, TimeZone: "UTC"},
		"no sequence": {Number: "PO-1", TimeZone: "UTC"},
		"no zone":     {Number: "PO-1", Sequence: poNumber.Sequence},
	} {
		if _, err := p.Generate(is); err == nil {
			t.Errorf("%s: generated", name)
		} else if _, refused := kernel.AsRejection(err); refused {
			t.Errorf("%s: %v is a refusal", name, err)
		}
	}
}

// The record says which command made the document, of what and by whom, in canonical JSON.
func TestSealAndVerify(t *testing.T) {
	g := generate(t, subject(1, one()), templates[LanguageEn], facts(LanguageEn))
	r := Seal(g, kernel.ActorRef{Kind: kernel.ActorHuman, ID: "buyer"}, 4, issuedAt, "purchase.commitment.document.generate", "key-1",
		[]Entry{{"pty:party:supplier.1@3", "confirmed"}})
	raw, err := r.EntriesJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`{"name":"revision_hash","value":"` + hash + `"}`, `{"name":"number","value":"PO-2026-000123"}`,
		`{"name":"sequence_ref","value":"number_sequence:po@1"}`, `{"name":"template_ref","value":"purchase_order_document_template:po.en@1"}`,
		`{"name":"document_date","value":"2026-12-24"}`, `{"name":"pty:party:supplier.1@3","value":"confirmed"}`, `{"name":"generated_by","value":"human:buyer"}`,
		`{"name":"content_sha256","value":"` + g.Binding.ContentSHA256 + `"}`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the entries lack %s:\n%s", want, raw)
		}
	}
	changed := slices.Clone(g.File.Content)
	changed[0]++
	for _, content := range [][]byte{nil, changed, g.File.Content[1:]} {
		if rej, ok := kernel.AsRejection(Verify(g.Binding, content)); !ok || rej.Code != CodeDocumentIntegrityFailure {
			t.Error("bytes that are not the bound ones pass")
		}
	}
}

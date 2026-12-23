package shipmentdocumentset

import (
	"math/big"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
)

// worded is the request of kind with templates of shipment-text/0.3.0, a commercial invoice's with the
// section bank after the terms, numbered in Asia/Shanghai.
func worded(kind string) Request {
	req := request(kind)
	if kind == KindCommercialInvoice {
		req = paid()
	}
	for i := range req.Templates {
		req.Templates[i].RendererVersion = RendererVersion030
	}
	req.Sequence.TimeZone = "Asia/Shanghai"
	return req
}

// ordered is the upstream of an order the customer knows by numbers: accepted from a quotation, with the
// customer's own order number.
func ordered(number string) Upstream {
	up := fixtureUpstream(number)
	up.Banks = receiving(worded(KindCommercialInvoice).Templates)
	up.Order.PlaceName = "Shanghai, China"
	up.Order.References = ReferencesContent{ContractNumber: "SC-2026-00017", ContractDate: "2026-11-02", QuotationNumber: "QT-2026-00009",
		CustomerOrderNumber: "PO-7781"}
	return up
}

// evening is an instant whose day is the next one in Shanghai.
func evening() Act {
	a := act()
	a.At = time.Date(2026, 12, 18, 16, 30, 0, 123456000, time.UTC)
	return a
}

func issuedAs(t *testing.T, req Request, f Facts, up Upstream) *Document {
	t.Helper()
	d, err := Prepare(NewSet("docs.1", f.Shipment, "", act()), req, f, up, evening())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The commercial invoice and packing list of shipment-text/0.3.0 as words.go lays them out, written by hand.
const (
	invoiceInWords = `COMMERCIAL INVOICE

Seller: SYNTHETIC Exporter Co., Ltd.
Synthetic Road 1
Shanghai
Registration: SYNTHETIC-NOT-REAL | Country: China

Buyer: Synthetic Buyer GmbH
Synthetic buyer address
Hamburg

Consignee: Synthetic Logistics KG
Synthetic warehouse
Hamburg port

Notify: Synthetic Buyer GmbH
Synthetic buyer address
Hamburg

Number: CI-2026-00001
Date: 2026-12-19
Sales contract: SC-2026-00017 of 2026-11-02
Buyer's order number: PO-7781

Booking: SHA2611001 | Vessel: SYNTHETIC STAR | Voyage: 026E | ETD: 2026-12-20
Port of loading: CNSHA | Port of discharge: DEHAM

Goods (amounts in USD):
No. | Item | Description | Quantity | Unit price | Net | Tax | Total
1 | sku.1 | Cotton shirt, red | 50 PCS | 8.00 | 400.00 | 0.00 | 400.00
2 | sku.2 | Gift set | 24 SET | 12.50 | 300.00 | 39.00 | 339.00

Quantity: 50 PCS; 24 SET
Net: USD 700.00
Tax: USD 39.00
Total: USD 739.00

Terms: FCA Shanghai, China (Incoterms 2020)
Payment terms:
30% on confirmation of the order
70% within 30 calendar days after shipment

Bank details for payment by bank transfer:
Beneficiary: SYNTHETIC EXPORTER CO., LTD.
Bank: SYNTHETIC BANK, SHANGHAI BRANCH
Bank address: 1 Synthetic Road, Shanghai, China
SWIFT/BIC: SYNTCNSHXXX
Account number: TEST 1234 5678 90
Currency: USD
Intermediary bank: SYNTHETIC BANK, NEW YORK | SWIFT/BIC: SYNTUS33

Marks:
SYNTHETIC BUYER
HAMBURG
C/NO. 1-7

Clauses:
1. We certify the goods are of Chinese origin.

Signature:
Seller: SYNTHETIC Exporter Co., Ltd.

Synthetic data. Not an actual trade. 合成数据。
`
	packingInWords = `装箱单

卖方：SYNTHETIC Exporter Co., Ltd.
Synthetic Road 1
Shanghai
注册号：SYNTHETIC-NOT-REAL | 国家：中国

买方：Synthetic Buyer GmbH
Synthetic buyer address
Hamburg

收货人：Synthetic Logistics KG
Synthetic warehouse
Hamburg port

编号：PL-2026-00001
日期：2026-12-19
销售合同：SC-2026-00017（2026-11-02）
买方订单号：PO-7781

订舱号：SHA2611001 | 船名：SYNTHETIC STAR | 航次：026E | 预计开航：2026-12-20
装运港：CNSHA | 目的港：DEHAM

包装（每箱的重量和体积）：
箱号 | 箱数 | 每箱内容 | 净重（千克） | 毛重（千克） | 体积（立方米）
1-5 | 5 | sku.1 红色棉质衬衫，10 PCS | 9.5 | 10.5 | 0.06
6-7 | 2 | sku.2 礼品套装，12 SET | 7.25 | 8 | 0.05

箱数：7
数量：50 PCS; 24 SET
净重：62 kg | 毛重：68.5 kg | 体积：0.4 立方米

唛头：
SYNTHETIC BUYER
HAMBURG
C/NO. 1-7

签署：
卖方：SYNTHETIC Exporter Co., Ltd.

Synthetic data. Not an actual trade. 合成数据。
`
)

// ours finds what is ours in a paper: an ID with its revision, a hash, an instant, a code of ours.
var ours = regexp.MustCompile(`\br[0-9]+\b|[0-9a-f]{64}|T[0-9:.]+Z|order\.1|shipment\.1|docs\.1|bank\.usd|_|record`)

func TestShipmentDocumentsInWords(t *testing.T) {
	ci := issuedAs(t, worded(KindCommercialInvoice), fixtureFacts(), ordered("CI-2026-00001"))
	pl := issuedAs(t, worded(KindPackingList), fixtureFacts(), ordered("PL-2026-00001"))
	if got := string(ci.Rendition(LanguageEn).Content); got != invoiceInWords {
		t.Errorf("the invoice:\n%s", got)
	}
	if got := string(pl.Rendition(LanguageZhCN).Content); got != strings.Replace(packingInWords, "50 PCS; 24", "50 PCS；24", 1) {
		t.Errorf("the packing list:\n%s", got)
	}
	for name, r := range map[string]*Rendition{"words-ci-en.txt": ci.Rendition(LanguageEn), "words-ci-zh-CN.txt": ci.Rendition(LanguageZhCN),
		"words-pl-en.txt": pl.Rendition(LanguageEn), "words-pl-zh-CN.txt": pl.Rendition(LanguageZhCN)} {
		golden(t, name, r.Content)
		if found := ours.FindAllString(string(r.Content), -1); len(found) > 0 {
			t.Errorf("%s prints %q of ours", name, found)
		}
	}
	// CN-AT17: the two languages print the same numbers in the same order.
	figures := regexp.MustCompile(`[0-9][0-9.,-]*[0-9]|[0-9]+|USD|PCS|SET|FCA|CNSHA`)
	for _, d := range []*Document{ci, pl} {
		a := figures.FindAllString(string(d.Rendition(LanguageEn).Content), -1)
		b := figures.FindAllString(string(d.Rendition(LanguageZhCN).Content), -1)
		slices.Sort(a) // a line number follows its words in one language and precedes them in the other
		slices.Sort(b)
		if !slices.Equal(a, b) {
			t.Errorf("%s: the figures differ:\n%v\n%v", d.Kind, a, b)
		}
	}
	// What left the paper is in the version.
	c := ci.Content
	if c.Day != "2026-12-19" || c.Date != "2026-12-18T16:30:00.123456Z" || c.Order.OrderID != "order.1" || c.Bank.BankAccountRevision != 3 ||
		c.Terms.NamedPlace != "DEHAM" || c.Terms.PlaceName != "Shanghai, China" || c.References.QuotationNumber != "QT-2026-00009" ||
		c.Lines[0].LineID != "S1" || pl.Content.Bank != nil {
		t.Errorf("content %+v", c)
	}
	// The same figures as shipment-text/0.2.0.
	up := ordered("CI-2026-00001")
	if old := issuedAs(t, paid(), fixtureFacts(), up); old.Content.Totals.PayableMinor != c.Totals.PayableMinor || old.Content.Day != "" ||
		old.Content.References != nil || old.Content.Terms.PlaceName != "" {
		t.Errorf("0.2.0: %+v", old.Content)
	}
}

// opening is an order carried over from another system whose deposit is settled and whose balance is open.
func opening() Upstream {
	up := ordered("CI-2026-00002")
	up.Order.References = ReferencesContent{ContractNumber: "SO-2026-00003", OriginalNumber: "EX-SC-0912", OriginalDate: "2026-08-14"}
	up.Order.OriginalShares, up.Order.Stages[0].Settled = true, true
	return up
}

// Every branch of the words an invoice or a packing list chooses between.
func TestShipmentDocumentWords(t *testing.T) {
	letters := []string{"letter_of_credit", "documents_against_payment", "documents_against_acceptance"}
	for name, c := range map[string]struct {
		kind   string
		edit   func(*Request, *Facts, *Upstream)
		en, zh []string
		not    []string
	}{
		"an opening order": {edit: func(_ *Request, _ *Facts, u *Upstream) { *u = opening() },
			en: []string{"\nSales contract: SO-2026-00003\nOriginal order: EX-SC-0912 of 2026-08-14\n\n",
				"\nPayment terms:\n30% of the original order: settled\n70% of the original order within 30 calendar days after shipment\n\n",
				"SWIFT/BIC: SYNTUS33\n\nMarks:"},
			zh: []string{"\n销售合同：SO-2026-00003\n原订单：EX-SC-0912（2026-08-14）\n\n", "\n付款条件：\n30%（按原订单）：已结清\n70%（按原订单）"}},
		"an opening order with nothing left to transfer": {edit: func(_ *Request, _ *Facts, u *Upstream) {
			*u = opening()
			u.Order.Stages[1].Instrument, u.Banks = letters[0], nil
		}, en: []string{"\nBank details: this document asks for no bank transfer.\nPaid through the banks: 70% of the original order "},
			zh: []string{"\n收款账户：本单据不要求汇款。\n经银行办理：70%（按原订单）"}, not: []string{"SWIFT"}},
		"nothing left to pay": {edit: func(_ *Request, _ *Facts, u *Upstream) {
			*u = opening()
			u.Order.Stages[1].Settled, u.Banks = true, nil
		}, en: []string{"\nBank details: this document asks for no bank transfer.\n\nMarks:"}, zh: []string{"\n收款账户：本单据不要求汇款。\n\n唛头："},
			not: []string{"SWIFT", "Paid through", "经银行办理"}},
		"a deposit by transfer and a balance by letter of credit": {edit: func(_ *Request, _ *Facts, u *Upstream) { u.Order.Stages[1].Instrument = letters[0] },
			en: []string{"\nPaid to this account: 30% on confirmation of the order\nNot paid to this account: 70% within 30 calendar days after shipment, by irrevocable letter of credit\n\n"},
			zh: []string{"\n汇入本账户：30% ", "\n不汇入本账户：70% "}},
		"no contract paper yet": {edit: func(_ *Request, _ *Facts, u *Upstream) { u.Order.References.ContractDate = "" },
			en: []string{"\nSales contract: SC-2026-00017\n"}, zh: []string{"\n销售合同：SC-2026-00017\n"}, not: []string{"QT-2026-00009"}},
		"no order number": {edit: func(_ *Request, _ *Facts, u *Upstream) {
			u.Order.References = ReferencesContent{QuotationNumber: "QT-2026-00009"}
		}, en: []string{"\nDate: 2026-12-19\nQuotation: QT-2026-00009\n\n"}, zh: []string{"\n日期：2026-12-19\n报价单：QT-2026-00009\n\n"},
			not: []string{"Sales contract", "销售合同", "Buyer's order", "买方订单号"}},
		"no numbers at all": {edit: func(_ *Request, _ *Facts, u *Upstream) { u.Order.References = ReferencesContent{} },
			en: []string{"\nDate: 2026-12-19\n\n"}, zh: []string{"\n日期：2026-12-19\n\n"}},
		"no booking": {edit: func(_ *Request, f *Facts, _ *Upstream) { f.Booking = nil },
			en: []string{"PO-7781\n\nGoods ("}, zh: []string{"PO-7781\n\n货物（"}, not: []string{"Booking", "Port of", "订舱号", "装运港"}},
		"a port of loading without a booking": {edit: func(r *Request, f *Facts, _ *Upstream) {
			f.Booking, r.Particulars.PortOfLoading = nil, "CNNGB"
		}, en: []string{"\n\nPort of loading: CNNGB\n\n"}, zh: []string{"\n\n装运港：CNNGB\n\n"}, not: []string{"Port of discharge", "目的港"}},
		"a price per hundred with a discount": {edit: func(_ *Request, _ *Facts, u *Upstream) {
			u.Order.Lines["L1"] = LinePrice{UnitPrice: "800", PriceBasisQuantity: "100", DiscountRatio: "0.05", NetMinor: "91200", TaxMinor: "0", PayableMinor: "91200"}
		}, en: []string{" | Unit price | Discount | Net | ", "| 50 PCS | 800.00 per 100 PCS | 5% | 380.00 |", "| 24 SET | 12.50 | - | 300.00 |"},
			zh: []string{" | 单价 | 折扣 | 净额 | ", "| 50 PCS | 800.00 每 100 PCS | 5% | 380.00 |"}},
		"no clause and no note": {edit: func(r *Request, _ *Facts, _ *Upstream) {
			for i := range r.Templates {
				r.Templates[i].Clauses = nil
			}
		}, en: []string{"C/NO. 1-7\n\nSignature:\n"}, zh: []string{"C/NO. 1-7\n\n签署：\n"}, not: []string{"Clauses", "条款："}},
		"no notify party of its own": {edit: func(r *Request, _ *Facts, u *Upstream) { r.Particulars.Notify, u.Order.Notify = nil, nil },
			en: []string{"\n\nNotify: same as consignee\n\n"}, zh: []string{"\n\n通知方：同收货人\n\n"}},
		"a packing list of thousands": {kind: KindPackingList, edit: func(r *Request, f *Facts, _ *Upstream) {
			f.Shipment.Lines[0].Quantity, f.Shipment.Lines[0].OrderQuantity = dec("24000"), dec("24000")
			r.Packages = []shipment.Package{{Cartons: 1200, CartonFrom: 1, Contents: []shipment.Content{{LineID: "S1", PerCarton: dec("20")}},
				Gross: ptr("9.2"), Net: ptr("8.5"), Volume: ptr("0.045")}, {Cartons: 2, CartonFrom: 1201, Contents: []shipment.Content{{LineID: "S2",
				PerCarton: dec("12")}}, Gross: ptr("8"), Net: ptr("7.25"), Volume: ptr("0.05")}}
		}, en: []string{"\n1-1200 | 1,200 | sku.1 Cotton shirt, red, 20 PCS | 8.5 | 9.2 | 0.045\n1201-1202 | 2 | sku.2 Gift set, 12 SET | 7.25 | 8 | 0.05\n\n" +
			"Cartons: 1,202\nQuantity: 24,000 PCS; 24 SET\nN.W.: 10,214.5 kg | G.W.: 11,056 kg | Volume: 54.1 cbm\n"},
			zh:  []string{"\n箱数：1,202\n数量：24,000 PCS；24 SET\n净重：10,214.5 kg | 毛重：11,056 kg | 体积：54.1 立方米\n"},
			not: []string{"Bank details", "收款", "Payment", "Total:"}},
		"two items in a carton": {kind: KindPackingList, edit: func(r *Request, _ *Facts, _ *Upstream) {
			r.Packages = []shipment.Package{{Cartons: 2, CartonFrom: 1, Contents: []shipment.Content{{LineID: "S1", PerCarton: dec("25")},
				{LineID: "S2", PerCarton: dec("12")}}, Gross: ptr("8"), Net: ptr("7"), Volume: ptr("0.05")}}
		}, en: []string{" | sku.1 Cotton shirt, red, 25 PCS; sku.2 Gift set, 12 SET | "}, zh: []string{" | sku.1 红色棉质衬衫，25 PCS；sku.2 礼品套装，12 SET | "}},
	} {
		kind := c.kind
		if kind == "" {
			kind = KindCommercialInvoice
		}
		req, f, up := worded(kind), fixtureFacts(), ordered("CI-2026-00001")
		c.edit(&req, &f, &up)
		if PrintsAccount(req, up.Order) != (len(up.Banks) > 0 && kind == KindCommercialInvoice) {
			t.Errorf("%s: PrintsAccount", name)
		}
		d := issuedAs(t, req, f, up)
		for language, want := range map[string][]string{LanguageEn: c.en, LanguageZhCN: c.zh} {
			text := string(d.Rendition(language).Content)
			for _, w := range want {
				if !strings.Contains(text, w) {
					t.Errorf("%s, %s: no %q in\n%s", name, language, w, text)
				}
			}
			for _, w := range c.not {
				if strings.Contains(text, w) {
					t.Errorf("%s, %s: %q in\n%s", name, language, w, text)
				}
			}
			if found := ours.FindAllString(text, -1); len(found) > 0 {
				t.Errorf("%s, %s: prints %q of ours", name, language, found)
			}
		}
	}
}

// Amounts have the digits of their currency: none in yen, three in dinar.
func TestShipmentDocumentCurrencies(t *testing.T) {
	for code, want := range map[string][]string{
		"JPY": {"Goods (amounts in JPY):", "| 50 PCS | 1,234 | 25,000 | 0 | 25,000", "Total: JPY 58,900"},
		"KWD": {"Goods (amounts in KWD):", "| 50 PCS | 1,234.000 | 25.000 | 0.000 | 25.000", "Total: KWD 58.900"},
	} {
		digits := map[string]int{"JPY": 0, "KWD": 3}[code]
		req, f, up := worded(KindCommercialInvoice), fixtureFacts(), ordered("CI-2026-00001")
		up.Currency = &Currency{Code: code, Revision: 1, MinorUnits: digits}
		for i := range up.Banks {
			up.Banks[i].Currency = code
		}
		up.Order.Lines["L1"] = LinePrice{UnitPrice: "1234", PriceBasisQuantity: "1", DiscountRatio: "0", NetMinor: "60000", TaxMinor: "0", PayableMinor: "60000"}
		f.Prices["S1"] = shipment.Price{CurrencyID: code, CurrencyRevision: 1, UnitPrice: dec("1234"), Net: big.NewInt(60000), Tax: big.NewInt(0), Payable: big.NewInt(60000)}
		p := f.Prices["S2"]
		p.CurrencyID = code
		f.Prices["S2"] = p
		text := string(issuedAs(t, req, f, up).Rendition(LanguageEn).Content)
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("%s: no %q in\n%s", code, w, text)
			}
		}
	}
}

func TestShipmentDocumentsInWordsRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		kind string
		edit func(*Request)
		want string
	}{
		"a sequence without a time zone": {KindPackingList, func(r *Request) { r.Sequence.TimeZone = "" }, "REFERENCE_INVALID /args/sequence_ref"},
		"a time zone nobody knows":       {KindCommercialInvoice, func(r *Request) { r.Sequence.TimeZone = "Mars/North" }, "REFERENCE_INVALID /args/sequence_ref"},
		"an invoice that does not say where to pay": {KindCommercialInvoice, func(r *Request) { r.Templates[0].Sections = ciSections },
			"REFERENCE_INVALID /args/templates/0"},
		"a packing list that asks for money": {KindPackingList, func(r *Request) { r.Templates[0].Sections = append(slices.Clone(plSections), sectionBank) },
			"REFERENCE_INVALID /args/templates/0"},
		"one language in the words of 0.1.0": {KindPackingList, func(r *Request) { r.Templates[1].RendererVersion = RendererVersion },
			"REFERENCE_INVALID /args/templates/1"},
		"a packing list of 0.2.0": {KindPackingList, func(r *Request) { r.Templates[0].RendererVersion = RendererVersion020 },
			"DEPENDENCY_NOT_SUPPORTED /args/templates/0"},
	} {
		req := worded(c.kind)
		c.edit(&req)
		_, err := Prepare(NewSet("docs.1", fixtureShipment(), "", act()), req, fixtureFacts(), ordered("CI-1"), evening())
		if got := outcome(err); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

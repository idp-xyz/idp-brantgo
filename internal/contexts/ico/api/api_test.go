package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func outcome(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	if err != nil {
		return err.Error()
	}
	return "OK"
}

// refuses proves of a command's closed contract that ok passes and that each change of it is refused as named.
func refuses[C interface{ Validate() error }](t *testing.T, ok C, changes map[string]func(*C)) {
	t.Helper()
	name := reflect.TypeFor[C]().Name()
	if got := outcome(ok.Validate()); got != "OK" {
		t.Fatalf("%s: %s", name, got)
	}
	for want, change := range changes {
		c := ok
		change(&c)
		want, _, _ = strings.Cut(want, " (") // what tells two changes with one refusal apart
		if got := outcome(c.Validate()); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestCounterpartContracts(t *testing.T) {
	refuses(t, RegisterCounterpart{IdempotencyKey: "k1", CounterpartCompanyID: "company.B", PartyID: "supplier.A", Side: SideBuys, EvidenceIDs: []string{"e1"}},
		map[string]func(*RegisterCounterpart){
			"SCHEMA_INVALID /idempotency_key":             func(c *RegisterCounterpart) { c.IdempotencyKey = "" },
			"SCHEMA_INVALID /args/counterpart_company_id": func(c *RegisterCounterpart) { c.CounterpartCompanyID = "a b" },
			"SCHEMA_INVALID /args/expected_version":       func(c *RegisterCounterpart) { c.ExpectedVersion = -1 },
			"SCHEMA_INVALID /args/party_id":               func(c *RegisterCounterpart) { c.PartyID = "" },
			"SCHEMA_INVALID /args/side":                   func(c *RegisterCounterpart) { c.Side = "owns" },
			"SCHEMA_INVALID /args/evidence_ids":           func(c *RegisterCounterpart) { c.EvidenceIDs = nil },
			"SCHEMA_INVALID /args/evidence_ids/1":         func(c *RegisterCounterpart) { c.EvidenceIDs = []string{"e1", "e1"} },
		})
	refuses(t, CloseCounterpart{IdempotencyKey: "k1", CounterpartCompanyID: "company.B", Reason: "年度复核前暂停", ExpectedVersion: 1},
		map[string]func(*CloseCounterpart){
			"SCHEMA_INVALID /args/expected_version": func(c *CloseCounterpart) { c.ExpectedVersion = 0 },
			"SCHEMA_INVALID /args/reason":           func(c *CloseCounterpart) { c.Reason = " " },
			"SCHEMA_INVALID /args/reason (long)":    func(c *CloseCounterpart) { c.Reason = strings.Repeat("因", MaxReason+1) },
			"SCHEMA_INVALID /args/reason (control)": func(c *CloseCounterpart) { c.Reason = "a\x00b" },
		})
	refuses(t, ResendMessage{IdempotencyKey: "k1", MessageID: "icm-1", ExpectedVersion: 1}, map[string]func(*ResendMessage){
		"SCHEMA_INVALID /args/message_id":       func(c *ResendMessage) { c.MessageID = "" },
		"SCHEMA_INVALID /args/expected_version": func(c *ResendMessage) { c.ExpectedVersion = 0 }})
}

// An agreement's price rule takes what finds its price and nothing else: the external price is the order's, a stated price
// has no percentage and no more decimals than the rule rounds to, and no amount is taken as given or missing in silence.
func TestAgreementContracts(t *testing.T) {
	item := PriceItem{SkuID: "sku.1", UnitID: "PCS", Amount: "4.37"}
	plus := ProposeAgreement{IdempotencyKey: "k1", CounterpartCompanyID: "company.A", Side: SideSells, Number: "ICA-1", Currency: "USD", GroupCurrency: "CNY",
		Price: PriceRule{Rule: RuleCostPlus, Ratio: "0.11", Digits: 2, Items: []PriceItem{item}}, SkuIDs: []string{"sku.1"}, TradeTerms: "FCA", PaymentDays: 60,
		NoticeDays: 30, ValidFrom: "2026-12-01T00:00:00Z", ValidUntil: "2027-12-01T00:00:00Z", EvidenceIDs: []string{"e1"}}
	refuses(t, plus, map[string]func(*ProposeAgreement){
		"SCHEMA_INVALID /args/agreement_id":                       func(c *ProposeAgreement) { c.AgreementID = "a b" },
		"SCHEMA_INVALID /args/agreement_id (a version of none)":   func(c *ProposeAgreement) { c.ExpectedVersion = 1 },
		"SCHEMA_INVALID /args/expected_version":                   func(c *ProposeAgreement) { c.AgreementID = "ica-1" },
		"SCHEMA_INVALID /args/counterpart_company_id":             func(c *ProposeAgreement) { c.CounterpartCompanyID = "" },
		"SCHEMA_INVALID /args/side":                               func(c *ProposeAgreement) { c.Side = SideBoth },
		"SCHEMA_INVALID /args/number":                             func(c *ProposeAgreement) { c.Number = strings.Repeat("1", MaxNumber+1) },
		"SCHEMA_INVALID /args/currency":                           func(c *ProposeAgreement) { c.Currency = "usd" },
		"SCHEMA_INVALID /args/group_currency":                     func(c *ProposeAgreement) { c.GroupCurrency = "" },
		"SCHEMA_INVALID /args/trade_terms":                        func(c *ProposeAgreement) { c.TradeTerms = "" },
		"SCHEMA_INVALID /args/payment_days":                       func(c *ProposeAgreement) { c.PaymentDays = MaxDays + 1 },
		"SCHEMA_INVALID /args/notice_days":                        func(c *ProposeAgreement) { c.NoticeDays = -1 },
		"SCHEMA_INVALID /args/valid_from":                         func(c *ProposeAgreement) { c.ValidFrom = "2026-12-01" },
		"SCHEMA_INVALID /args/valid_until":                        func(c *ProposeAgreement) { c.ValidUntil = c.ValidFrom },
		"SCHEMA_INVALID /args/sku_ids/1":                          func(c *ProposeAgreement) { c.SkuIDs = []string{"sku.1", "sku.1"} },
		"SCHEMA_INVALID /args/evidence_ids":                       func(c *ProposeAgreement) { c.EvidenceIDs = nil },
		"SCHEMA_INVALID /args/price/rule":                         func(c *ProposeAgreement) { c.Price.Rule = "market" },
		"SCHEMA_INVALID /args/price/digits":                       func(c *ProposeAgreement) { c.Price.Digits = MaxPriceDigits + 1 },
		"SCHEMA_INVALID /args/price/ratio":                        func(c *ProposeAgreement) { c.Price.Ratio = "" },
		"SCHEMA_INVALID /args/price/ratio (above one)":            func(c *ProposeAgreement) { c.Price.Ratio = "1.01" },
		"SCHEMA_INVALID /args/price/items":                        func(c *ProposeAgreement) { c.Price.Items = nil },
		"SCHEMA_INVALID /args/price/items/0/amount":               func(c *ProposeAgreement) { c.Price.Items = []PriceItem{{"sku.1", "PCS", "0"}} },
		"SCHEMA_INVALID /args/price/items/0/unit_id":              func(c *ProposeAgreement) { c.Price.Items = []PriceItem{{"sku.1", "", "1"}} },
		"INVALID_KNOWN_VALUE /args/price/items/0/sku_id":          func(c *ProposeAgreement) { c.SkuIDs = []string{"sku.2"} },
		"INVALID_KNOWN_VALUE /args/price/items/1":                 func(c *ProposeAgreement) { c.Price.Items = []PriceItem{item, item} },
		"INVALID_KNOWN_VALUE /args/price/ratio (stated)":          func(c *ProposeAgreement) { c.Price.Rule = RuleStated },
		"INVALID_KNOWN_VALUE /args/price/ratio (nothing is left)": func(c *ProposeAgreement) { c.Price = PriceRule{Rule: RuleResaleMinus, Ratio: "1", Digits: 2} },
		"INVALID_KNOWN_VALUE /args/price/items":                   func(c *ProposeAgreement) { c.Price.Rule = RuleResaleMinus },
		"INVALID_KNOWN_VALUE /args/price/items/0/amount": func(c *ProposeAgreement) {
			c.Price = PriceRule{Rule: RuleStated, Digits: 1, Items: []PriceItem{item}}
		},
	})
	for _, p := range []PriceRule{{Rule: RuleResaleMinus, Ratio: "0", Digits: 0}, {Rule: RuleStated, Digits: 3, Items: []PriceItem{item}},
		{Rule: RuleCostPlus, Ratio: "1", Digits: 8, Items: []PriceItem{item}}} {
		c := plus
		c.Price = p
		if got := outcome(c.Validate()); got != "OK" {
			t.Errorf("%+v: %s", p, got)
		}
	}
	refuses(t, SignAgreement{IdempotencyKey: "k1", AgreementID: "ica-1", Version: 1, ContentSHA256: strings.Repeat("ab", 32), ExpectedVersion: 1},
		map[string]func(*SignAgreement){
			"SCHEMA_INVALID /args/version":        func(c *SignAgreement) { c.Version = 0 },
			"SCHEMA_INVALID /args/content_sha256": func(c *SignAgreement) { c.ContentSHA256 = strings.Repeat("AB", 32) },
		})
	refuses(t, DeclineAgreement{IdempotencyKey: "k1", AgreementID: "ica-1", Version: 1, Reason: "价格未经复核", ExpectedVersion: 1}, map[string]func(*DeclineAgreement){
		"SCHEMA_INVALID /args/version": func(c *DeclineAgreement) { c.Version = 0 },
		"SCHEMA_INVALID /args/reason":  func(c *DeclineAgreement) { c.Reason = "" }})
	refuses(t, EndAgreement{IdempotencyKey: "k1", AgreementID: "ica-1", EndsAt: "2027-02-01T00:00:00Z", Reason: "调整", ExpectedVersion: 1}, map[string]func(*EndAgreement){
		"SCHEMA_INVALID /args/ends_at": func(c *EndAgreement) { c.EndsAt = "" },
		"SCHEMA_INVALID /args/reason":  func(c *EndAgreement) { c.Reason = "" }})
}

func TestInternalOrderContracts(t *testing.T) {
	refuses(t, PlaceOrder{IdempotencyKey: "k1", AgreementID: "ica-1", OrderID: "order.1", Lines: []PlacedLine{{"L1", "10"}, {"L2", "0.5"}}}, map[string]func(*PlaceOrder){
		"SCHEMA_INVALID /args/internal_order_id":        func(c *PlaceOrder) { c.ExpectedVersion = 1 },
		"SCHEMA_INVALID /args/expected_version":         func(c *PlaceOrder) { c.InternalOrderID = "ico-1" },
		"SCHEMA_INVALID /args/agreement_id":             func(c *PlaceOrder) { c.AgreementID = "" },
		"SCHEMA_INVALID /args/order_id":                 func(c *PlaceOrder) { c.OrderID = "" },
		"SCHEMA_INVALID /args/lines":                    func(c *PlaceOrder) { c.Lines = nil },
		"SCHEMA_INVALID /args/lines/0/order_line_id":    func(c *PlaceOrder) { c.Lines = []PlacedLine{{"", "1"}} },
		"SCHEMA_INVALID /args/lines/0/quantity":         func(c *PlaceOrder) { c.Lines = []PlacedLine{{"L1", "0"}} },
		"SCHEMA_INVALID /args/lines/0/quantity (float)": func(c *PlaceOrder) { c.Lines = []PlacedLine{{"L1", "1e3"}} },
		"DUPLICATE_LINE_ID /args/lines/1/order_line_id": func(c *PlaceOrder) { c.Lines = []PlacedLine{{"L1", "1"}, {"L1", "2"}} },
	})
	refuses(t, AcceptOrder{IdempotencyKey: "k1", InternalOrderID: "ico-1", Version: 1, ExpectedVersion: 1}, map[string]func(*AcceptOrder){
		"SCHEMA_INVALID /args/version": func(c *AcceptOrder) { c.Version = 0 }})
	refuses(t, DeclineOrder{IdempotencyKey: "k1", InternalOrderID: "ico-1", Version: 1, Reason: "产能不足", ExpectedVersion: 1}, map[string]func(*DeclineOrder){
		"SCHEMA_INVALID /args/reason": func(c *DeclineOrder) { c.Reason = "" }})
	refuses(t, CancelOrder{IdempotencyKey: "k1", InternalOrderID: "ico-1", Reason: "客户取消", ExpectedVersion: 1}, map[string]func(*CancelOrder){
		"SCHEMA_INVALID /args/reason": func(c *CancelOrder) { c.Reason = "" }})
	refuses(t, BindOrder{IdempotencyKey: "k1", InternalOrderID: "ico-1", OrderID: "order.2", Lines: []BoundLine{{"L1", "M1"}}, ExpectedVersion: 1}, map[string]func(*BindOrder){
		"SCHEMA_INVALID /args/order_id":              func(c *BindOrder) { c.OrderID = "" },
		"SCHEMA_INVALID /args/lines":                 func(c *BindOrder) { c.Lines = nil },
		"SCHEMA_INVALID /args/lines/0/line_id":       func(c *BindOrder) { c.Lines = []BoundLine{{"", "M1"}} },
		"SCHEMA_INVALID /args/lines/0/order_line_id": func(c *BindOrder) { c.Lines = []BoundLine{{"L1", ""}} },
		"DUPLICATE_LINE_ID /args/lines/1":            func(c *BindOrder) { c.Lines = []BoundLine{{"L1", "M1"}, {"L2", "M1"}} }})
	refuses(t, BindCommitments{IdempotencyKey: "k1", InternalOrderID: "ico-1", CommitmentIDs: []string{"commitment.1"}, ExpectedVersion: 1}, map[string]func(*BindCommitments){
		"SCHEMA_INVALID /args/commitment_ids":   func(c *BindCommitments) { c.CommitmentIDs = nil },
		"SCHEMA_INVALID /args/commitment_ids/1": func(c *BindCommitments) { c.CommitmentIDs = []string{"c1", "c1"} }})
}

func TestSettlementContracts(t *testing.T) {
	rate := ConfigRef{Kind: KindFXRate, ConfigID: "fx.1", Revision: 1}
	refuses(t, StateSettlement{IdempotencyKey: "k1", InternalOrderID: "ico-1", ResultRate: &rate, AgreementRate: &rate, ExpectedVersion: 1}, map[string]func(*StateSettlement){
		"SCHEMA_INVALID /args/result_rate/kind":        func(c *StateSettlement) { c.ResultRate = &ConfigRef{"currency", "fx.1", 1} },
		"SCHEMA_INVALID /args/result_rate/id":          func(c *StateSettlement) { c.ResultRate = &ConfigRef{KindFXRate, "", 1} },
		"SCHEMA_INVALID /args/agreement_rate/revision": func(c *StateSettlement) { c.AgreementRate = &ConfigRef{KindFXRate, "fx.1", 0} }})
	if got := outcome(StateSettlement{IdempotencyKey: "k1", InternalOrderID: "ico-1", ExpectedVersion: 1}.Validate()); got != "OK" {
		t.Error(got)
	}
	goods := AcceptDifference{IdempotencyKey: "k1", InternalOrderID: "ico-1", Reason: "款项在途", Until: "2027-01-01T00:00:00Z", ExpectedVersion: 1,
		Difference: Difference{What: DifferenceGoods, Document: "SHP-1", LineID: "L1", SellerQuantity: "24", BuyerQuantity: "0", SellerMinor: "16423", BuyerMinor: "0"}}
	refuses(t, goods, map[string]func(*AcceptDifference){
		"SCHEMA_INVALID /args/difference/what":                          func(c *AcceptDifference) { c.Difference.What = "price" },
		"SCHEMA_INVALID /args/difference/document":                      func(c *AcceptDifference) { c.Difference.Document = "" },
		"SCHEMA_INVALID /args/difference/line_id":                       func(c *AcceptDifference) { c.Difference.LineID = "" },
		"SCHEMA_INVALID /args/difference/line_id (of a payment)":        func(c *AcceptDifference) { c.Difference.What = DifferencePaid },
		"SCHEMA_INVALID /args/difference/seller_quantity":               func(c *AcceptDifference) { c.Difference.SellerQuantity = "" },
		"SCHEMA_INVALID /args/difference/seller_minor":                  func(c *AcceptDifference) { c.Difference.SellerMinor = "164.23" },
		"SCHEMA_INVALID /args/difference/buyer_minor":                   func(c *AcceptDifference) { c.Difference.BuyerMinor = "007" },
		"SCHEMA_INVALID /args/difference/buyer_quantity (of a payment)": func(c *AcceptDifference) { c.Difference = Difference{DifferencePaid, "SHP-1", "", "", "1", "0", "1"} },
		"SCHEMA_INVALID /args/reason":                                   func(c *AcceptDifference) { c.Reason = "" },
		"SCHEMA_INVALID /args/until":                                    func(c *AcceptDifference) { c.Until = "tomorrow" },
	})
	paid := goods
	paid.Difference = Difference{What: DifferencePaid, Document: "SHP-1", SellerMinor: "0", BuyerMinor: "-5"}
	if got := outcome(paid.Validate()); got != "OK" {
		t.Error(got)
	}
}

func TestListFiltersAreClosedSets(t *testing.T) {
	const day = "2026-12-01"
	for want, q := range map[string]interface{ Validate() error }{
		"SCHEMA_INVALID /state":                                        CounterpartListQuery{State: "proposed"},
		"SCHEMA_INVALID /after":                                        CounterpartListQuery{After: "x"},
		"SCHEMA_INVALID /limit":                                        CounterpartListQuery{Limit: kernel.MaxListPage + 1},
		"SCHEMA_INVALID /state (agreement)":                            AgreementListQuery{State: "open"},
		"SCHEMA_INVALID /side":                                         AgreementListQuery{Side: SideBoth},
		"SCHEMA_INVALID /q":                                            AgreementListQuery{Search: "\x00"},
		"SCHEMA_INVALID /state (internal order)":                       InternalOrderListQuery{State: "signed"},
		"SCHEMA_INVALID /order_id":                                     InternalOrderListQuery{OrderID: "a b"},
		"SCHEMA_INVALID /state (settlement)":                           SettlementListQuery{State: "open"},
		"SCHEMA_INVALID /counterpart_company_id":                       SettlementListQuery{CounterpartCompanyID: "a b"},
		"SCHEMA_INVALID /kind":                                         MessageListQuery{Kind: "internal_order.accepted"},
		"SCHEMA_INVALID /direction":                                    MessageListQuery{Direction: "both"},
		"SCHEMA_INVALID /object_id":                                    MessageListQuery{ObjectID: "a b"},
		"SCHEMA_INVALID /state (message)":                              MessageListQuery{State: "lost"},
		"SCHEMA_INVALID /from":                                         GroupMarginListQuery{From: day},
		"SCHEMA_INVALID /counterpart_company_id (of the group margin)": GroupMarginListQuery{CounterpartCompanyID: "a b"},
	} {
		want, _, _ = strings.Cut(want, " (")
		if got := outcome(q.Validate()); got != want {
			t.Errorf("%T: %s, want %s", q, got, want)
		}
	}
	for _, q := range []interface{ Validate() error }{CounterpartListQuery{State: "closed"}, AgreementListQuery{State: "ended", Side: SideSells, Search: "ICA"},
		InternalOrderListQuery{State: "cancelled", OrderID: "order.1", Deviating: true}, SettlementListQuery{State: "matched"},
		MessageListQuery{State: "refused", Direction: "out", Kind: "counterpart.closed"}, GroupMarginListQuery{From: day + "T00:00:00Z", Until: "2027-01-01T00:00:00Z"}} {
		if got := outcome(q.Validate()); got != "OK" {
			t.Errorf("%+v: %s", q, got)
		}
	}
}

// The closed sets the views and commands state for the OpenAPI document are the contract's.
func TestTheDocumentStatesTheContractsSets(t *testing.T) {
	sided := []string{SideSells, SideBuys}
	of := func(view any, member string, want []string) {
		t.Helper()
		f, _ := reflect.TypeOf(view).FieldByName(member)
		if got := strings.Split(f.Tag.Get("enum"), ","); !slices.Equal(got, want) {
			t.Errorf("%T.%s: %v, want %v", view, member, got, want)
		}
	}
	of(RegisterCounterpart{}, "Side", Sides)
	of(ProposeAgreement{}, "Side", sided)
	of(PriceRule{}, "Rule", PriceRules)
	of(Difference{}, "What", DifferenceKinds)
	of(CounterpartSummary{}, "State", RegistrationStates)
	of(CounterpartSummary{}, "Side", Sides)
	of(CounterpartSummary{}, "TheirState", RegistrationStates)
	of(CounterpartSummary{}, "TheirSide", Sides)
	of(RegistrationView{}, "State", RegistrationStates)
	of(RegistrationView{}, "Side", Sides)
	of(AgreementSummary{}, "State", AgreementStates)
	of(AgreementSummary{}, "Side", sided)
	of(AgreementSummary{}, "PriceRule", PriceRules)
	of(AgreementView{}, "State", AgreementStates)
	of(AgreementView{}, "Side", sided)
	of(PriceDerivationView{}, "Rule", PriceRules)
	of(InternalOrderSummary{}, "State", OrderStates)
	of(InternalOrderSummary{}, "Side", sided)
	of(InternalOrderSummary{}, "SettlementState", SettlementStates)
	of(InternalOrderView{}, "State", OrderStates)
	of(InternalOrderView{}, "Side", sided)
	of(InternalOrderView{}, "SettlementState", SettlementStates)
	of(SettlementSummary{}, "State", SettlementStates)
	of(SettlementSummary{}, "Side", sided)
	of(SettlementView{}, "State", SettlementStates)
	of(SettlementView{}, "Side", sided)
	of(MessageView{}, "Direction", MessageDirections)
	of(MessageView{}, "State", MessageStates)
	of(MessageView{}, "Kind", MessageKinds)
	of(GroupMarginSummary{}, "Side", sided)
}

// Every code ICO declares is in the error catalog, with ICO among its contexts and the status of its category.
func TestCodesAreInTheCatalog(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs", "00_START_HERE", "tools", "data", "error_catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Codes [][]any `json:"codes"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	status := map[kernel.Category]float64{kernel.CategoryConflict: 409, kernel.CategoryInvalid: 422}
	for code, category := range Codes() {
		i := slices.IndexFunc(doc.Codes, func(r []any) bool { return r[0] == code })
		if i < 0 {
			t.Errorf("%s is not in the catalog", code)
			continue
		}
		if r := doc.Codes[i]; r[2] != status[category] || r[4] != "ALL" && !strings.Contains(r[4].(string), "ICO") {
			t.Errorf("%s: catalog row %v", code, r)
		}
	}
}

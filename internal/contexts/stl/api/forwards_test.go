package api

import (
	"strings"
	"testing"
)

// The closed contract of the forward contracts' commands and list, and of the conversion that delivers under one: each
// member is refused at its own path. A list of orders is stated, [] for none: leaving it out is not taken for none.
func TestFXForwardContract(t *testing.T) {
	account := &ConfigRef{Kind: KindBankAccount, ConfigID: "bank.usd", Revision: 1}
	forward := RecordFXForward{IdempotencyKey: "k", ForwardID: "forward.1", ContractNumber: "FWD-2026-001", Bank: ForwardBank{BankAccount: account},
		SoldCurrency: ConfigRef{Kind: KindCurrency, ConfigID: "USD", Revision: 1}, SoldAmount: "1000.01",
		BoughtCurrency: ConfigRef{Kind: KindCurrency, ConfigID: "CNY", Revision: 1}, Rate: "7.1234567891", TradeDate: "2026-11-02",
		DeliverFrom: "2026-12-01", DeliverUntil: "2026-12-31", Orders: []ForwardOrder{{OrderID: "order.1", Amount: "960"}},
		EvidenceIDs: []string{"src.contract"}}
	assign := AssignForwardOrders{IdempotencyKey: "k", ForwardID: "forward.1", ExpectedVersion: 1, Orders: []ForwardOrder{{OrderID: "order.2", Amount: "10"}},
		Reason: "The other order pays first"}
	closeOut := CloseOutFXForward{IdempotencyKey: "k", ForwardID: "forward.1", ExpectedVersion: 1, Amount: "400.01", GainLoss: "-120.50",
		Reason: "The order was cancelled", EvidenceIDs: []string{"src.settlement"}}
	conversion := RecordFund{IdempotencyKey: "k", FundRecordID: "fx.1", FundKind: FundFXConversion, SourceFundRecordID: "receipt.1",
		Currency: ConfigRef{Kind: KindCurrency, ConfigID: "CNY", Revision: 1}, BankAccount: ConfigRef{Kind: KindBankAccount, ConfigID: "bank.cny", Revision: 1},
		ReceivedAmount: "7123.46", ValueDate: "2026-12-10T01:00:00Z", BankReference: "FX-1", EvidenceIDs: []string{"src.advice"},
		FX: &FXSale{SoldAmount: "1000", BankRate: "7.1234567891", ForwardID: "forward.1"}}
	refusals(t, map[string]struct {
		contract validated
		path     string
	}{
		"record": {forward, ""},
		"record, a bank by name": {edited(forward, func(c *RecordFXForward) {
			c.Bank, c.Orders, c.DeliverUntil = ForwardBank{Name: "中国银行杭州分行"}, nil, c.DeliverFrom
		}), ""},
		"record key":         {edited(forward, func(c *RecordFXForward) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"record id":          {edited(forward, func(c *RecordFXForward) { c.ForwardID = "" }), "/args/forward_id"},
		"record number":      {edited(forward, func(c *RecordFXForward) { c.ContractNumber = "" }), "/args/contract_number"},
		"record no bank":     {edited(forward, func(c *RecordFXForward) { c.Bank = ForwardBank{} }), "/args/bank"},
		"record two banks":   {edited(forward, func(c *RecordFXForward) { c.Bank.Name = "BOC" }), "/args/bank"},
		"record bank name":   {edited(forward, func(c *RecordFXForward) { c.Bank = ForwardBank{Name: strings.Repeat("行", 201)} }), "/args/bank/name"},
		"record account":     {edited(forward, func(c *RecordFXForward) { c.Bank.BankAccount = &ConfigRef{Kind: KindCurrency} }), "/args/bank/bank_account/kind"},
		"record sold":        {edited(forward, func(c *RecordFXForward) { c.SoldCurrency.ConfigID = "" }), "/args/sold_currency/id"},
		"record sold amount": {edited(forward, func(c *RecordFXForward) { c.SoldAmount = "" }), "/args/sold_amount"},
		"record bought":      {edited(forward, func(c *RecordFXForward) { c.BoughtCurrency.Kind = KindFXRate }), "/args/bought_currency/kind"},
		"record rate":        {edited(forward, func(c *RecordFXForward) { c.Rate = "7.12345678912" }), "/args/rate"},
		"record traded":      {edited(forward, func(c *RecordFXForward) { c.TradeDate = "2026-11-02T00:00:00Z" }), "/args/trade_date"},
		"record from":        {edited(forward, func(c *RecordFXForward) { c.DeliverFrom = "" }), "/args/deliver_from"},
		"record until":       {edited(forward, func(c *RecordFXForward) { c.DeliverUntil = "2026-12-32" }), "/args/deliver_until"},
		"record order":       {edited(forward, func(c *RecordFXForward) { c.Orders = []ForwardOrder{{Amount: "1"}} }), "/args/orders/0/order_id"},
		"record order twice": {edited(forward, func(c *RecordFXForward) {
			c.Orders = []ForwardOrder{{OrderID: "order.1", Amount: "1"}, {OrderID: "order.1", Amount: "2"}}
		}), "/args/orders/1/order_id"},
		"record order amount": {edited(forward, func(c *RecordFXForward) { c.Orders = []ForwardOrder{{OrderID: "order.1"}} }), "/args/orders/0/amount"},
		"record many orders":  {edited(forward, func(c *RecordFXForward) { c.Orders = make([]ForwardOrder, MaxForwardOrders+1) }), "/args/orders"},
		"record evidence":     {edited(forward, func(c *RecordFXForward) { c.EvidenceIDs = nil }), "/args/evidence_ids"},

		"assign":            {assign, ""},
		"assign none":       {edited(assign, func(c *AssignForwardOrders) { c.Orders = []ForwardOrder{} }), ""},
		"assign not stated": {edited(assign, func(c *AssignForwardOrders) { c.Orders = nil }), "/args/orders"},
		"assign key":        {edited(assign, func(c *AssignForwardOrders) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"assign id":         {edited(assign, func(c *AssignForwardOrders) { c.ForwardID = "" }), "/args/forward_id"},
		"assign version":    {edited(assign, func(c *AssignForwardOrders) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"assign, why":       {edited(assign, func(c *AssignForwardOrders) { c.Reason = "" }), "/args/reason"},
		"assign order":      {edited(assign, func(c *AssignForwardOrders) { c.Orders = []ForwardOrder{{OrderID: "a b", Amount: "10"}} }), "/args/orders/0/order_id"},

		"close out":           {closeOut, ""},
		"close out, paid":     {edited(closeOut, func(c *CloseOutFXForward) { c.GainLoss = "0" }), ""},
		"close out key":       {edited(closeOut, func(c *CloseOutFXForward) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"close out id":        {edited(closeOut, func(c *CloseOutFXForward) { c.ForwardID = "" }), "/args/forward_id"},
		"close out version":   {edited(closeOut, func(c *CloseOutFXForward) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"close out amount":    {edited(closeOut, func(c *CloseOutFXForward) { c.Amount = "-1" }), "/args/amount"},
		"close out gain":      {edited(closeOut, func(c *CloseOutFXForward) { c.GainLoss = "" }), "/args/gain_loss"},
		"close out, why":      {edited(closeOut, func(c *CloseOutFXForward) { c.Reason = "" }), "/args/reason"},
		"close out evidence":  {edited(closeOut, func(c *CloseOutFXForward) { c.EvidenceIDs = nil }), "/args/evidence_ids"},
		"delivery":            {conversion, ""},
		"delivery of nothing": {edited(conversion, func(c *RecordFund) { c.FX = &FXSale{SoldAmount: "1", BankRate: "7", ForwardID: "a b"} }), "/args/fx/forward_id"},

		"list":             {FXForwardListQuery{State: ForwardLapsed, BankAccountID: "bank.usd", SoldCurrency: "USD", DeliverBefore: "2027-01-01"}, ""},
		"list state":       {FXForwardListQuery{State: "open"}, "/state"},
		"list bank":        {FXForwardListQuery{BankAccountID: "a b"}, "/bank_account_id"},
		"list currency":    {FXForwardListQuery{SoldCurrency: "usd"}, "/sold_currency"},
		"list before":      {FXForwardListQuery{DeliverBefore: "2027"}, "/deliver_before"},
		"list a long page": {FXForwardListQuery{Limit: 201}, "/limit"},
	})
}

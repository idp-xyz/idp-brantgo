package internalorder

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

const (
	hk = "company.hk"
	cn = "company.cn"
)

var (
	usd   = seal.Currency{Code: "USD", MinorUnits: 2}
	terms = agreement.Terms{AgreementID: "ag", Version: 1, Seller: cn, Buyer: hk, Currency: usd, Price: agreement.PriceRule{Rule: agreement.ResaleMinus, Ratio: "0.13", Digits: 4}}
	order = ExternalOrder{OrderID: "order.hk", Revision: 1, Hash: "h"}
	price = agreement.External{Currency: "USD", UnitPrice: "12.5", PriceBasisQuantity: "3", DiscountRatio: "0.02"}
)

// content is a version of 100 and qty2 pieces at 3.5525: 355.25 and, for 33, 117.2325 → 117.23.
func content(t *testing.T, version int64, qty ...string) Content {
	t.Helper()
	c := Content{InternalOrderID: "io", Version: version, AgreementID: "ag", AgreementVersion: 1, Seller: cn, Buyer: hk, External: order, Currency: usd}
	for i, q := range qty {
		id := string(rune('1' + i))
		c.Lines = append(c.Lines, Line{LineID: "L" + id, SkuID: "sku." + id, SpecRevision: 1, UnitID: "PCS", Quantity: q})
	}
	if err := c.Price(terms, func(string) agreement.External { return price }); err != nil {
		t.Fatal(err)
	}
	return c
}

func msg(t *testing.T, company, actor, kind string, body any) seal.Message {
	t.Helper()
	m, _, _, err := seal.New(seal.Message{ID: "m", From: company, Kind: kind, ObjectID: "io", By: seal.Actor{Kind: "human", ID: actor}, At: time.Unix(1, 0)}, body)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func answer(t *testing.T, c Content, accepted bool) seal.Message {
	t.Helper()
	sha, err := seal.HashOf(c)
	if err != nil {
		t.Fatal(err)
	}
	return msg(t, cn, "seller", KindAnswered, Answer{Version: c.Version, ContentSHA256: sha, Accepted: accepted})
}

func placed(t *testing.T, c Content) seal.Message {
	t.Helper()
	return msg(t, hk, "buyer", KindPlaced, c)
}

func fold(t *testing.T, ms ...seal.Message) *Order {
	t.Helper()
	o := &Order{}
	for _, m := range ms {
		if err := o.Apply(m); err != nil {
			t.Fatalf("%s of %s: %v", m.Kind, m.From, err)
		}
	}
	return o
}

func held(t *testing.T, o *Order) string {
	t.Helper()
	h, err := o.Held()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range []string{"L1", "L2"} {
		if q, ok := h[l]; ok {
			out = append(out, l+"="+q.String())
		}
	}
	return strings.Join(out, " ")
}

func refused(t *testing.T, err error, code, path string) {
	t.Helper()
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != code || rej.Fields[0].Path != path {
		t.Fatalf("got %v, want %s at %s", err, code, path)
	}
}

func human(id string) kernel.ActorRef { return kernel.ActorRef{Kind: kernel.ActorHuman, ID: id} }

func TestTheServerPricesTheLines(t *testing.T) {
	c := content(t, 1, "100", "33")
	if c.Lines[0].UnitPrice != "3.5525" || c.Lines[0].AmountMinor != "35525" || c.Lines[1].AmountMinor != "11723" || c.TotalMinor != "47248" {
		t.Fatalf("%+v", c)
	}
	if err := c.Check(terms); err != nil {
		t.Fatal(err)
	}
	for name, wrong := range map[string]func(c *Content){
		"one digit of the unit price": func(c *Content) { c.Lines[0].UnitPrice = "3.5526" },
		"one cent of a line":          func(c *Content) { c.Lines[1].AmountMinor = "11724" },
		"one cent of the total":       func(c *Content) { c.TotalMinor = "47247" },
		"one piece":                   func(c *Content) { c.Lines[0].Quantity = "101" },
	} {
		bad := c
		bad.Lines = slices.Clone(c.Lines)
		wrong(&bad)
		if err := bad.Check(terms); err == nil {
			t.Errorf("%s is wrong and passes", name)
		} else {
			refused(t, err, kernel.CodeInvalidState, "/args/version")
		}
	}
}

func TestAnInternalOrderFromItsPlacingToItsCancellation(t *testing.T) {
	v1, v2 := content(t, 1, "100"), content(t, 2, "80", "10")
	o := fold(t, placed(t, v1))
	if o.State() != Placed || o.Current() != nil || o.Waiting().Number != 1 || held(t, o) != "L1=100" {
		t.Fatalf("%s %s", o.State(), held(t, o))
	}
	_, err := o.MayAnswer(1, human("buyer"))
	refused(t, err, agreement.CodeIndependent, "/")
	if err = o.Apply(answer(t, v1, true)); err != nil {
		t.Fatal(err)
	}
	if o.State() != Accepted || o.Current().Number != 1 || o.Waiting() != nil || o.AcceptedAt().IsZero() {
		t.Fatal(o.State())
	}
	// A change holds what the more of both versions orders until the seller answers.
	if err = o.Apply(placed(t, v2)); err != nil {
		t.Fatal(err)
	}
	if o.State() != Accepted || o.Current().Number != 1 || o.Waiting().Number != 2 || held(t, o) != "L1=100 L2=10" {
		t.Fatalf("%s %s", o.State(), held(t, o))
	}
	if err = o.Apply(answer(t, v2, true)); err != nil {
		t.Fatal(err)
	}
	if o.Current().Number != 2 || held(t, o) != "L1=80 L2=10" {
		t.Fatal(held(t, o))
	}
	_, err = o.MayAnswer(1, human("seller"))
	refused(t, err, kernel.CodeInvalidState, "/args/version")
	// The buyer cancels with a version; the seller declines it, then accepts another.
	if err = o.MayCancel(hk, human("buyer")); err != nil {
		t.Fatal(err)
	}
	for n := int64(3); n <= 4; n++ {
		if err = o.Apply(msg(t, hk, "buyer", KindCancelPlaced, CancelVersion{Version: n, Reason: "customer left"})); err != nil {
			t.Fatal(err)
		}
		if o.State() != Accepted || o.Waiting().Number != n || held(t, o) != "L1=80 L2=10" {
			t.Fatal(o.State())
		}
		refused(t, o.MayCancel(hk, human("buyer")), kernel.CodeInvalidState, "/args/internal_order_id")
		refused(t, o.MayCancel(cn, human("seller")), kernel.CodeInvalidState, "/args/internal_order_id")
		if err = o.Apply(msg(t, cn, "seller", KindAnswered, Answer{Version: n, Accepted: n == 4, Reason: "r"})); err != nil {
			t.Fatal(err)
		}
	}
	if o.State() != Cancelled || held(t, o) != "" || o.Waiting() != nil {
		t.Fatal(o.State())
	}
	refused(t, o.MayPlace(), kernel.CodeInvalidState, "/args/internal_order_id")
	refused(t, o.MayCancel(cn, human("x")), kernel.CodeInvalidState, "/args/internal_order_id")
	_, err = o.MayAnswer(4, human("seller"))
	refused(t, err, kernel.CodeInvalidState, "/args/internal_order_id")
}

func TestTheSellerAsksToCancelAndTheBuyerDoes(t *testing.T) {
	v1, v2 := content(t, 1, "100"), content(t, 2, "90")
	ask := func(version int64, actor string) seal.Message {
		return msg(t, cn, actor, KindCancelRequested, CancelRequest{Version: version, Reason: "no capacity"})
	}
	cancel := func(version int64, actor string) seal.Message {
		return msg(t, hk, actor, KindCancelPlaced, CancelVersion{Version: version, Reason: "agreed"})
	}
	o := fold(t, placed(t, v1), answer(t, v1, true), ask(1, "seller"))
	if o.State() != Accepted || o.Asked() == nil {
		t.Fatal("the request is not seen")
	}
	refused(t, o.MayCancel(cn, human("other")), kernel.CodeInvalidState, "/args/internal_order_id")
	refused(t, o.MayCancel(hk, human("seller")), agreement.CodeIndependent, "/")
	if err := o.Apply(cancel(2, "buyer")); err != nil || o.State() != Cancelled || !o.AnswerOf(2).Accepted {
		t.Fatalf("%v %s", err, o.State())
	}
	// The buyer's cancellation and the seller's request crossed: the order is cancelled in both copies.
	if a, b := fold(t, placed(t, v1), answer(t, v1, true), ask(1, "seller"), cancel(2, "buyer")),
		fold(t, placed(t, v1), answer(t, v1, true), cancel(2, "buyer"), ask(1, "seller")); a.State() != Cancelled || !reflect.DeepEqual(a, b) {
		t.Fatalf("%s %s", a.State(), b.State())
	}
	// One person for both companies does not cancel it.
	if o = fold(t, placed(t, v1), answer(t, v1, true), cancel(2, "one"), ask(1, "one")); o.State() != Accepted || o.Waiting() == nil {
		t.Fatal(o.State())
	}
	// A change after the request answers it: the pair goes on.
	if o = fold(t, placed(t, v1), answer(t, v1, true), ask(1, "seller"), placed(t, v2)); o.Asked() != nil || o.State() != Accepted {
		t.Fatal(o.State())
	}
}

// The seller accepts the first version while the second is on its way to it: both copies hold the first and wait for
// the second, and the quantity both could take stays held.
func TestAnAcceptanceCrossesAChange(t *testing.T) {
	v1, v2 := content(t, 1, "100"), content(t, 2, "60")
	buyers := fold(t, placed(t, v1), placed(t, v2), answer(t, v1, true))
	sellers := fold(t, placed(t, v1), answer(t, v1, true), placed(t, v2))
	if !reflect.DeepEqual(buyers, sellers) || buyers.Current().Number != 1 || buyers.Waiting().Number != 2 || held(t, buyers) != "L1=100" {
		t.Fatalf("buyer %+v, seller %+v", buyers, sellers)
	}
}

func TestNobodyWritesForTheOtherCompany(t *testing.T) {
	v1, v2 := content(t, 1, "100"), content(t, 2, "60")
	o := fold(t, placed(t, v1))
	refused(t, (&Order{}).Apply(msg(t, cn, "x", KindPlaced, v1)), kernel.CodeInvalidState, "/args/internal_order_id")
	refused(t, (&Order{}).Apply(msg(t, hk, "x", KindCancelPlaced, CancelVersion{Version: 1})), kernel.CodeInvalidState, "/args/internal_order_id")
	refused(t, (&Order{}).Apply(answer(t, v1, true)), kernel.CodeInvalidState, "/args/internal_order_id")
	refused(t, o.Apply(msg(t, cn, "x", KindPlaced, v2)), kernel.CodeInvalidState, "/args/internal_order_id")
	refused(t, o.Apply(answer(t, content(t, 1, "101"), true)), kernel.CodeInvalidState, "/args/version")
	refused(t, o.Apply(msg(t, hk, "x", KindAnswered, Answer{Version: 1, ContentSHA256: o.Versions[0].SHA256, Accepted: true})), kernel.CodeInvalidState, "/args/version")
	refused(t, o.Apply(msg(t, hk, "x", KindCancelRequested, CancelRequest{Version: 1})), kernel.CodeInvalidState, "/args/internal_order_id")
	refused(t, o.Apply(msg(t, "company.x", "x", KindBound, Binding{})), kernel.CodeInvalidState, "/args/internal_order_id")
	other := content(t, 2, "60")
	other.External.OrderID = "order.other"
	refused(t, o.Apply(placed(t, other)), kernel.CodeInvalidState, "/args/internal_order_id")
}

// facts are the seller's order as the pair says: 100 of sku.1 and 33 of sku.2 at 10.6575 per 3.
func facts() *Facts {
	return &Facts{Documents: []DocumentFact{{DocumentRef: DocumentRef{Kind: DocumentOrder, ID: "order.cn"}, Version: 3, State: "active", Stands: true}},
		Counterparty: "party.hk", Currency: "USD", TotalMinor: "47248", Lines: []DocumentLine{
			{DocumentID: "order.cn", DocLineID: "10", LineID: "L1", SkuID: "sku.1", UnitID: "PCS", Quantity: "100", UnitPrice: "3.5525", AmountMinor: "35525"},
			{DocumentID: "order.cn", DocLineID: "20", LineID: "L2", SkuID: "sku.2", UnitID: "PCS", Quantity: "33", UnitPrice: "3.5525", AmountMinor: "11723"}}}
}

func TestADocumentIsWhatThePairSaysOrTheDifferenceNamesBothFigures(t *testing.T) {
	c := content(t, 1, "100", "33")
	if d, err := Judge(&c, terms, "party.hk", facts(), nil); err != nil || len(d) != 0 || StateOf(d) != StateBound {
		t.Fatalf("%+v %v", d, err)
	}
	for name, x := range map[string]struct {
		change func(f *Facts)
		want   []string
	}{
		"one piece": {func(f *Facts) { f.Lines[0].Quantity = "99" }, []string{"line L1, quantity: the internal order says 100, the document 99"}},
		"one cent": {func(f *Facts) { f.Lines[1].AmountMinor, f.TotalMinor = "11724", "47249" },
			[]string{"line L2, amount: the internal order says 117.23 USD, the document 117.24 USD", "total: the internal order says 472.48 USD, the document 472.49 USD"}},
		"one digit of the unit price": {func(f *Facts) { f.Lines[0].UnitPrice = "3.5526" }, []string{"line L1, unit_price: the internal order says 3.5525, the document 3.5526"}},
		"price tiers":                 {func(f *Facts) { f.Lines[0].UnitPrice = "" }, []string{"line L1, unit_price: the internal order says 3.5525, the document none"}},
		"another customer":            {func(f *Facts) { f.Counterparty = "party.de" }, []string{"counterparty: the internal order says party.hk, the document party.de"}},
		"another currency":            {func(f *Facts) { f.Currency = "HKD" }, []string{"currency: the internal order says USD, the document HKD"}},
		"another SKU":                 {func(f *Facts) { f.Lines[1].SkuID = "sku.3" }, []string{"line L2, sku: the internal order says sku.2, the document sku.3"}},
		"another unit":                {func(f *Facts) { f.Lines[1].UnitID = "SET" }, []string{"line L2, unit: the internal order says PCS, the document SET"}},
		"a line more": {func(f *Facts) {
			f.Lines = append(f.Lines, DocumentLine{DocumentID: "order.cn", DocLineID: "30", SkuID: "sku.9", Quantity: "1"})
		}, []string{"line: the internal order says none, the document order.cn 30 sku.9 1"}},
		"a line less":               {func(f *Facts) { f.Lines, f.TotalMinor = f.Lines[:1], "35525" }, []string{"line L2, line: the internal order says sku.2 33, the document none", "total: the internal order says 472.48 USD, the document 355.25 USD"}},
		"a cancelled document":      {func(f *Facts) { f.Documents[0].Stands, f.Documents[0].State = false, "cancelled" }, []string{"state: the internal order says none, the document order.cn cancelled"}},
		"a charge beside the lines": {func(f *Facts) { f.TotalMinor = "57248" }, []string{"total: the internal order says 472.48 USD, the document 572.48 USD"}},
	} {
		f := facts()
		x.change(f)
		d, err := Judge(&c, terms, "party.hk", f, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, one := range d {
			got = append(got, one.Text(c.Currency))
		}
		if !slices.Equal(got, x.want) || StateOf(d) != StateDeviating {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
	// A line of two documents: the quantities and amounts add up, and an order closed short has no amounts to compare.
	f := facts()
	f.Lines[0].Quantity, f.Lines[0].AmountMinor = "60", "21315"
	rest := f.Lines[0]
	rest.DocumentID, rest.Quantity, rest.AmountMinor = "order.cn2", "40", "14210"
	f.Lines = append(f.Lines, rest)
	if d, err := Judge(&c, terms, "party.hk", f, nil); err != nil || len(d) != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	f = facts()
	f.Lines[0].AmountMinor, f.Lines[1].AmountMinor, f.TotalMinor = "", "", ""
	if d, err := Judge(&c, terms, "party.hk", f, nil); err != nil || len(d) != 0 {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestThePairIsCoveredByTheExternalOrder(t *testing.T) {
	c := content(t, 1, "100", "33")
	source := func() *Source {
		return &Source{OrderID: "order.hk", Revision: 2, State: "active", Stands: true, Lines: []SourceLine{
			{LineID: "L1", SkuID: "sku.1", UnitID: "PCS", Quantity: "150", Price: price}, {LineID: "L2", SkuID: "sku.2", UnitID: "PCS", Quantity: "33", Price: price}}}
	}
	for name, x := range map[string]struct {
		change    func(s *Source)
		elsewhere map[string]kernel.Decimal
		want      []string
	}{
		"covered":                {func(*Source) {}, map[string]kernel.Decimal{"L1": kernel.MustDecimal("50")}, nil},
		"one piece held twice":   {func(*Source) {}, map[string]kernel.Decimal{"L1": kernel.MustDecimal("51")}, []string{"line L1, external_quantity: the internal order says 100, the document 99"}},
		"the customer took less": {func(s *Source) { s.Lines[1].Quantity = "32" }, nil, []string{"line L2, external_quantity: the internal order says 33, the document 32"}},
		"another external price": {func(s *Source) { s.Lines[0].Price.UnitPrice = "12.6" }, nil, []string{"line L1, external_price: the internal order says 3.5525, the document 3.5809"}},
		"another currency":       {func(s *Source) { s.Lines[0].Price.Currency = "EUR" }, nil, []string{"line L1, external_price: the internal order says 3.5525, the document EUR 12.5"}},
		"a line that went":       {func(s *Source) { s.Lines = s.Lines[:1] }, nil, []string{"line L2, external_quantity: the internal order says 33, the document none"}},
		"a cancelled order":      {func(s *Source) { s.Stands, s.State = false, "cancelled" }, nil, []string{"external_state: the internal order says none, the document order.hk cancelled"}},
	} {
		f := facts()
		f.Source = source()
		x.change(f.Source)
		d, err := Judge(&c, terms, "party.hk", f, x.elsewhere)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, one := range d {
			got = append(got, one.Text(c.Currency))
		}
		if !slices.Equal(got, x.want) {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

func TestWhatWasShippedIsNotOrderedLessOf(t *testing.T) {
	now, next := content(t, 1, "100", "33"), content(t, 2, "100", "33")
	shipped := map[string]kernel.Decimal{"L1": kernel.MustDecimal("100"), "L2": kernel.MustDecimal("20")}
	if err := CheckMoved(&next, &now, shipped); err != nil {
		t.Fatal(err)
	}
	next.Lines[0].Quantity = "99.5"
	err := CheckMoved(&next, &now, shipped)
	refused(t, err, CodeBelowShipped, "/args/internal_order_id")
	if rej, _ := kernel.AsRejection(err); rej.Fields[0].Reason != "Line L1: 100 was shipped or delivered, the version orders 99.5" {
		t.Errorf("reason %q", rej.Fields[0].Reason)
	}
	refused(t, CheckMoved(&Content{Lines: next.Lines[1:]}, &now, shipped), CodeBelowShipped, "/args/internal_order_id")
	refused(t, CheckMoved(nil, &now, shipped), CodeBelowShipped, "/args/internal_order_id")
	if err := CheckMoved(nil, &now, nil); err != nil {
		t.Errorf("nothing was shipped: %v", err)
	}
	// 105 of 100 ordered were shipped: 100 is no reduction, 99 is one.
	shipped["L1"], next.Lines[0].Quantity = kernel.MustDecimal("105"), "100"
	if err := CheckMoved(&next, &now, shipped); err != nil {
		t.Errorf("over shipped: %v", err)
	}
	next.Lines[0].Quantity = "99"
	refused(t, CheckMoved(&next, &now, shipped), CodeBelowShipped, "/args/internal_order_id")
}

func TestFactsReadBeforeOthersAreOlder(t *testing.T) {
	facts := func(document string, version, source int64) *Facts {
		return &Facts{Documents: []DocumentFact{{DocumentRef: DocumentRef{Kind: DocumentCommitment, ID: document}, Version: version}},
			Source: &Source{OrderID: "order.hk", Version: source}}
	}
	for name, c := range map[string]struct {
		read, kept *Facts
		older      bool
	}{
		"the same":               {facts("c.1", 3, 5), facts("c.1", 3, 5), false},
		"the document moved":     {facts("c.1", 2, 5), facts("c.1", 3, 5), true},
		"the order moved":        {facts("c.1", 3, 4), facts("c.1", 3, 5), true},
		"read later":             {facts("c.1", 4, 6), facts("c.1", 3, 5), false},
		"another document":       {facts("c.2", 1, 5), facts("c.1", 3, 5), false},
		"a seller has no source": {&Facts{Documents: facts("c.1", 3, 0).Documents}, facts("c.1", 3, 5), false},
	} {
		if c.read.Older(c.kept) != c.older {
			t.Errorf("%s: older %v", name, !c.older)
		}
	}
}

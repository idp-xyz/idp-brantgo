package agreement

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

const (
	hk = "company.hk"
	cn = "company.cn"
)

var day0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func day(n int) time.Time { return day0.AddDate(0, 0, n) }

func terms(id string, version int64, from, until int, skus ...string) Terms {
	usd := seal.Currency{Code: "USD", MinorUnits: 2}
	return Terms{AgreementID: id, Version: version, Number: "ICA-" + id, Seller: cn, Buyer: hk, Currency: usd, GroupCurrency: usd,
		Price: PriceRule{Rule: ResaleMinus, Ratio: "0.1", Digits: 4}, SkuIDs: skus, TradeTerms: "FOB Ningbo", PaymentDays: 60, NoticeDays: 30,
		ValidFrom: day(from), ValidUntil: day(until), Evidence: []Evidence{{SourceID: "src.1", ContentSHA256: "00"}}}
}

func msg(t *testing.T, company, actor, kind string, at int, body any) seal.Message {
	t.Helper()
	of := ""
	if v, ok := body.(Terms); ok {
		of = v.AgreementID
	}
	m, _, _, err := seal.New(seal.Message{ID: company + kind + actor, From: company, Kind: kind, ObjectID: of, By: seal.Actor{Kind: "human", ID: actor}, At: day(at)}, body)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func sign(t *testing.T, company, actor string, v Terms) seal.Message {
	t.Helper()
	sha, err := seal.HashOf(v)
	if err != nil {
		t.Fatal(err)
	}
	return msg(t, company, actor, KindSigned, 0, SignedTerms{Version: v.Version, TermsSHA256: sha})
}

func fold(t *testing.T, ms ...seal.Message) *Agreement {
	t.Helper()
	a := &Agreement{}
	for _, m := range ms {
		if err := a.Apply(m); err != nil {
			t.Fatalf("%s of %s: %v", m.Kind, m.From, err)
		}
	}
	return a
}

func refused(t *testing.T, err error, code, path string) {
	t.Helper()
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != code || rej.Fields[0].Path != path {
		t.Fatalf("got %v, want %s at %s", err, code, path)
	}
}

func human(id string) kernel.ActorRef { return kernel.ActorRef{Kind: kernel.ActorHuman, ID: id} }

func TestAVersionIsInForceOnlyOnceBothCompaniesSignedIt(t *testing.T) {
	v1 := terms("a", 1, 10, 100)
	a := fold(t, msg(t, hk, "p", KindProposed, 0, v1))
	if a.State() != Proposed || a.At(day(20)) != nil || a.Proposer() != hk {
		t.Fatalf("proposed: %s", a.State())
	}
	refused(t, a.MayPropose(), kernel.CodeInvalidState, "/args/agreement_id")
	_, err := a.MaySign(1, human("p"), hk)
	refused(t, err, CodeIndependent, "/")
	if _, err = a.MaySign(1, human("s1"), hk); err != nil {
		t.Fatal(err)
	}
	if err = a.Apply(sign(t, hk, "s1", v1)); err != nil {
		t.Fatal(err)
	}
	_, err = a.MaySign(1, human("s3"), hk)
	refused(t, err, kernel.CodeInvalidState, "/args/version")
	_, err = a.MaySign(1, human("s1"), cn) // the same person works for both companies
	refused(t, err, CodeIndependent, "/")
	_, err = a.MayDecline(1, hk)
	refused(t, err, kernel.CodeInvalidState, "/args/version")
	if _, err = a.MaySign(1, human("s2"), cn); err != nil || a.At(day(20)) != nil {
		t.Fatal(err)
	}
	if err = a.Apply(sign(t, cn, "s2", v1)); err != nil {
		t.Fatal(err)
	}
	if a.State() != Signed || a.At(day(9)) != nil || a.At(day(10)).Version != 1 || a.At(day(100)) != nil {
		t.Fatal("the version is in force from its beginning until its end")
	}
	_, err = a.MaySign(1, human("s4"), cn)
	refused(t, err, kernel.CodeInvalidState, "/args/version")
}

func TestOneHashIsSigned(t *testing.T) {
	v1 := terms("a", 1, 10, 100)
	a := fold(t, msg(t, hk, "p", KindProposed, 0, v1))
	other := v1
	other.Price.Ratio = "0.2"
	refused(t, a.Apply(sign(t, cn, "s", other)), kernel.CodeInvalidState, "/args/content_sha256")
	stranger := sign(t, "company.x", "s", v1)
	refused(t, a.Apply(stranger), kernel.CodeInvalidState, "/args/agreement_id")
	refused(t, a.Apply(msg(t, cn, "p", KindProposed, 0, terms("a", 2, 10, 100))), kernel.CodeInvalidState, "/args/agreement_id")
	refused(t, a.Apply(msg(t, hk, "p", KindProposed, 0, terms("a", 3, 10, 100))), kernel.CodeInvalidState, "/args/version")
	turned := terms("a", 2, 10, 100)
	turned.Seller, turned.Buyer = hk, cn
	refused(t, a.Apply(msg(t, hk, "p", KindProposed, 0, turned)), kernel.CodeInvalidState, "/args/side")
}

// The same person signing for both companies at once — neither copy knew of the other signature — puts nothing in force,
// and another person of either company can sign then.
func TestCrossedSignaturesOfOnePersonDoNotAgree(t *testing.T) {
	v1 := terms("a", 1, 10, 100)
	a := fold(t, msg(t, hk, "p", KindProposed, 0, v1), sign(t, hk, "s", v1), sign(t, cn, "s", v1))
	if a.State() != Proposed {
		t.Fatal("one person put the agreement in force")
	}
	if _, err := a.MaySign(1, human("s2"), cn); err != nil {
		t.Fatal(err)
	}
	if err := a.Apply(sign(t, cn, "s2", v1)); err != nil || a.State() != Signed {
		t.Fatalf("%v %s", err, a.State())
	}
}

// A version waits until both companies signed it or one declined it, for the signature of who did not sign yet; signed by
// one person for both companies, for another's of either. The next version of an agreement in force waits like the first.
func TestAVersionWaitsForWhoDidNotSignIt(t *testing.T) {
	v1, v2 := terms("a", 1, 0, 100), terms("a", 2, 10, 100)
	proposed := msg(t, hk, "p", KindProposed, 0, v1)
	agreed := []seal.Message{proposed, sign(t, hk, "s1", v1), sign(t, cn, "s2", v1)}
	next := append(slices.Clone(agreed), msg(t, hk, "p2", KindProposed, 1, v2))
	for name, x := range map[string]struct {
		said   []seal.Message
		waits  int64 // 0: none
		hk, cn bool  // whose signature it lacks
	}{
		"proposed":                         {[]seal.Message{proposed}, 1, true, true},
		"signed by hk":                     {agreed[:2], 1, false, true},
		"signed by both":                   {agreed, 0, false, false},
		"signed by one person for both":    {[]seal.Message{proposed, sign(t, hk, "x", v1), sign(t, cn, "x", v1)}, 1, true, true},
		"declined":                         {[]seal.Message{proposed, msg(t, cn, "d", KindDeclined, 0, DeclinedTerms{Version: 1, Reason: "no"})}, 0, false, false},
		"the next version":                 {next, 2, true, true},
		"the next version, signed by cn":   {append(slices.Clone(next), sign(t, cn, "s2", v2)), 2, true, false},
		"the next version, signed by both": {append(slices.Clone(next), sign(t, cn, "s2", v2), sign(t, hk, "s1", v2)), 0, false, false},
	} {
		w := fold(t, x.said...).Waiting()
		if w == nil {
			if x.waits != 0 {
				t.Errorf("%s: nothing waits, want version %d", name, x.waits)
			}
			continue
		}
		if w.Version != x.waits || w.LacksSignatureOf(hk) != x.hk || w.LacksSignatureOf(cn) != x.cn {
			t.Errorf("%s: version %d waits for hk %t, cn %t; want %+v", name, w.Version, w.LacksSignatureOf(hk), w.LacksSignatureOf(cn), x)
		}
	}
}

func TestANewVersionReplacesTheFormerFromItsDate(t *testing.T) {
	v1, v2 := terms("a", 1, 0, 100), terms("a", 2, 50, 200)
	a := fold(t, msg(t, hk, "p", KindProposed, 0, v1), sign(t, hk, "s1", v1), sign(t, cn, "s2", v1), msg(t, hk, "p", KindProposed, 1, v2))
	if a.At(day(60)).Version != 1 {
		t.Fatal("a version that is only proposed replaced the one in force")
	}
	if err := a.Apply(sign(t, hk, "s1", v2)); err != nil {
		t.Fatal(err)
	}
	if err := a.Apply(sign(t, cn, "s2", v2)); err != nil {
		t.Fatal(err)
	}
	if a.At(day(49)).Version != 1 || a.At(day(50)).Version != 2 || a.At(day(150)).Version != 2 || a.At(day(200)) != nil {
		t.Fatal("the second version is in force from its date")
	}
	// Notice: 30 days, by each company once; the earlier end holds.
	refused(t, a.MayEnd(hk, day(89), day(60)), kernel.CodeInvalidKnownValue, "/args/ends_at")
	if err := a.MayEnd(hk, day(90), day(60)); err != nil {
		t.Fatal(err)
	}
	for _, e := range []struct {
		company string
		end     int
	}{{hk, 120}, {cn, 110}} {
		if err := a.Apply(msg(t, e.company, "s", KindEnded, 60, EndNotice{EndsAt: day(e.end), Reason: "r"})); err != nil {
			t.Fatal(err)
		}
	}
	refused(t, a.MayEnd(hk, day(200), day(60)), kernel.CodeInvalidState, "/args/agreement_id")
	if a.State() != Ended || a.At(day(109)).Version != 2 || a.At(day(110)) != nil || a.Ending().Company != cn {
		t.Fatalf("the earlier end does not hold: %+v", a.Ending())
	}
	refused(t, a.MayPropose(), kernel.CodeInvalidState, "/args/agreement_id")
}

func TestADeclinedVersionIsNeverInForce(t *testing.T) {
	v1 := terms("a", 1, 0, 100)
	a := fold(t, msg(t, hk, "p", KindProposed, 0, v1), sign(t, hk, "s1", v1), msg(t, cn, "d", KindDeclined, 0, DeclinedTerms{Version: 1, Reason: "too high"}))
	if a.State() != Declined || a.Latest().Decline.Reason != "too high" {
		t.Fatal(a.State())
	}
	_, err := a.MaySign(1, human("s2"), cn)
	refused(t, err, kernel.CodeInvalidState, "/args/version")
	refused(t, a.MayEnd(cn, day(90), day(0)), kernel.CodeInvalidState, "/args/agreement_id")
	if err := a.MayPropose(); err != nil {
		t.Fatal(err)
	}
}

// Both companies reach the same agreement however the two streams of messages interleave: a declined and a signed
// version, a second version and both companies' notices.
func TestBothCopiesConverge(t *testing.T) {
	v1, v2 := terms("a", 1, 0, 100), terms("a", 2, 50, 200)
	// The two companies' messages that crossed; what a message rests on is in base.
	base := []seal.Message{msg(t, hk, "p", KindProposed, 0, v1), sign(t, hk, "s1", v1), sign(t, cn, "s2", v1), msg(t, hk, "p", KindProposed, 1, v2)}
	ours := []seal.Message{sign(t, hk, "s1", v2), msg(t, hk, "s1", KindEnded, 2, EndNotice{EndsAt: day(120), Reason: "r"})}
	theirs := []seal.Message{msg(t, cn, "d", KindDeclined, 2, DeclinedTerms{Version: 2, Reason: "no"}),
		msg(t, cn, "d", KindEnded, 3, EndNotice{EndsAt: day(110), Reason: "r"})}
	one := fold(t, append(append(append([]seal.Message{}, base...), ours...), theirs...)...)
	for _, order := range [][]seal.Message{{theirs[0], theirs[1], ours[0], ours[1]}, {ours[0], theirs[0], ours[1], theirs[1]}, {theirs[0], ours[0], theirs[1], ours[1]}} {
		two := fold(t, append(append([]seal.Message{}, base...), order...)...)
		if one.State() != two.State() || one.Ending().EndsAt != two.Ending().EndsAt || !reflect.DeepEqual(one.Versions, two.Versions) {
			t.Fatalf("the copies differ:\n%+v\n%+v", one, two)
		}
	}
}

func TestTwoAgreementsOfOneDirectionDoNotShareGoodsAndTime(t *testing.T) {
	x1 := terms("x", 1, 0, 100, "sku.1", "sku.2")
	x := fold(t, msg(t, hk, "p", KindProposed, 0, x1), sign(t, cn, "s", x1))
	propose := func(v Terms) *Agreement { return fold(t, msg(t, hk, "p", KindProposed, 0, v)) }
	clash := func(a *Agreement, company string) bool {
		return a.Clash(a.Latest(), []*Agreement{x, a}, company) != nil
	}
	if !clash(propose(terms("y", 1, 99, 200, "sku.2", "sku.3")), cn) || !clash(propose(terms("y", 1, 50, 60)), cn) {
		t.Error("an overlap is not seen")
	}
	if clash(propose(terms("y", 1, 100, 200, "sku.2")), cn) || clash(propose(terms("y", 1, 0, 100, "sku.3")), cn) {
		t.Error("other goods or another time overlap")
	}
	if clash(propose(terms("y", 1, 50, 60)), hk) {
		t.Error("an agreement the company did not sign holds it")
	}
	back := terms("y", 1, 0, 100)
	back.Seller, back.Buyer = hk, cn
	if clash(propose(back), cn) {
		t.Error("the other direction overlaps")
	}
	// The end of x, or its next version in force, frees the time after it.
	if err := x.Apply(sign(t, hk, "s1", x1)); err != nil {
		t.Fatal(err)
	}
	x2 := terms("x", 2, 40, 100, "sku.1")
	for _, m := range []seal.Message{msg(t, hk, "p", KindProposed, 1, x2), sign(t, cn, "s", x2), sign(t, hk, "s1", x2)} {
		if err := x.Apply(m); err != nil {
			t.Fatal(err)
		}
	}
	if clash(propose(terms("y", 1, 50, 60, "sku.2")), cn) || !clash(propose(terms("y", 1, 30, 60, "sku.2")), cn) {
		t.Error("a replaced version holds its goods until its replacement")
	}
	if err := x.Apply(msg(t, cn, "s", KindEnded, 1, EndNotice{EndsAt: day(50), Reason: "r"})); err != nil {
		t.Fatal(err)
	}
	if clash(propose(terms("y", 1, 50, 60, "sku.1")), cn) {
		t.Error("an ended agreement holds its goods")
	}
	// A version replaced before it began was never in force and holds nothing.
	z1, z2 := terms("z", 1, 40, 100, "sku.1"), terms("z", 2, 20, 100, "sku.2")
	x = fold(t, msg(t, hk, "p", KindProposed, 0, z1), sign(t, cn, "s", z1), sign(t, hk, "s1", z1),
		msg(t, hk, "p", KindProposed, 0, z2), sign(t, cn, "s", z2), sign(t, hk, "s1", z2))
	if clash(propose(terms("y", 1, 10, 200, "sku.1")), cn) || !clash(propose(terms("y", 1, 10, 200, "sku.2")), cn) {
		t.Error("a version that never began holds its goods")
	}
}

func TestTheInternalUnitPrice(t *testing.T) {
	ext := External{Currency: "USD", UnitPrice: "12.5", PriceBasisQuantity: "3", DiscountRatio: "0.02"}
	items := []Item{{SkuID: "sku.1", UnitID: "PCS", Amount: "7.3333"}}
	for _, c := range []struct {
		rule PriceRule
		want string
	}{
		// 12.5 ÷ 3 × 0.98 × 0.87 = 3.5525: the exact value is 3.55250; at 3 digits 3.5525 rounds up.
		{PriceRule{Rule: ResaleMinus, Ratio: "0.13", Digits: 4}, "3.5525"},
		{PriceRule{Rule: ResaleMinus, Ratio: "0.13", Digits: 3}, "3.553"},
		{PriceRule{Rule: ResaleMinus, Ratio: "0.125", Digits: 6}, "3.572917"}, // 3.57291666…
		{PriceRule{Rule: ResaleMinus, Ratio: "0", Digits: 2}, "4.08"},
		{PriceRule{Rule: CostPlus, Ratio: "0.085", Digits: 4, Items: items}, "7.9566"}, // 7.95663…
		{PriceRule{Rule: CostPlus, Ratio: "0.085", Digits: 2, Items: items}, "7.96"},
		{PriceRule{Rule: Stated, Digits: 4, Items: items}, "7.3333"},
	} {
		v := terms("a", 1, 0, 1)
		v.Price = c.rule
		p, d, err := v.PriceOf(Goods{SkuID: "sku.1", UnitID: "PCS", External: ext})
		if err != nil || !p.Equal(kernel.MustDecimal(c.want)) || d.Rule != c.rule.Rule || d.Digits != c.rule.Digits {
			t.Errorf("%+v: %s %+v %v, want %s", c.rule, p, d, err, c.want)
		}
		if (d.External != nil) != (c.rule.Rule == ResaleMinus) || (d.Amount != "") == (c.rule.Rule == ResaleMinus) {
			t.Errorf("%+v: derivation %+v", c.rule, d)
		}
	}
	v := terms("a", 1, 0, 1)
	eur := ext
	eur.Currency = "EUR"
	_, _, err := v.PriceOf(Goods{SkuID: "sku.1", UnitID: "PCS", External: eur})
	refused(t, err, kernel.CodeReferenceInvalid, "/args/order_id")
	v.Price = PriceRule{Rule: Stated, Digits: 4, Items: items}
	_, _, err = v.PriceOf(Goods{SkuID: "sku.1", UnitID: "SET", External: ext})
	refused(t, err, kernel.CodeReferenceInvalid, "/args/lines")
	v.Price = PriceRule{Rule: ResaleMinus, Ratio: "1", Digits: 4}
	_, _, err = v.PriceOf(Goods{SkuID: "sku.1", UnitID: "PCS", External: ext})
	refused(t, err, kernel.CodeReferenceInvalid, "/args/lines")
}

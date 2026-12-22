package application

import (
	"maps"
	"slices"
	"testing"
	"time"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/glexport"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// POL's posting profile maps exactly the roles STL's facts post to, and an account may take exactly the dimensions the
// facts state in its role: with every role mapped to an account of all of them, one fact of each kind posts to every
// role and misses none.
func TestThePostingProfileMapsWhatTheFactsPost(t *testing.T) {
	cny, usd := kernel.MustCurrency("CNY", 2), kernel.MustCurrency("USD", 2)
	m := func(c kernel.Currency, minor int64) kernel.Money {
		x, err := kernel.NewMoney(c, minor)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	gain := m(cny, 5)
	postings := []glexport.Posting{
		glexport.Sale{Customer: "c", Order: "o", Net: m(cny, 100), Tax: m(cny, 13)},
		glexport.Purchase{Supplier: "s", Parts: []glexport.OrderPart{{Order: "o", Net: m(cny, 100), Tax: m(cny, 13)}}},
		glexport.CreditNote{Customer: "c", Order: "o", Net: m(cny, 100), Tax: m(cny, 13)},
		glexport.Adjustment{Supplier: "s", Order: "o", Net: m(cny, 100), Tax: m(cny, 13)},
		glexport.Movement{Kind: glexport.MoveReceipt, Party: "c", BankAccount: "b", Amount: m(cny, 100)},
		glexport.Movement{Kind: glexport.MoveNonGoods, Party: "c", BankAccount: "b", NonGoods: true, Amount: m(cny, 100)},
		glexport.Movement{Kind: glexport.MovePayment, Party: "s", BankAccount: "b", Amount: m(cny, 100)},
		glexport.Conversion{SourceAccount: "b", Sold: m(usd, 100), BankAccount: "b", Received: m(cny, 700), Fee: m(cny, 3)},
		glexport.Difference{Customer: "c", Discount: true, Amount: m(cny, 1)},
		glexport.Application{Target: glexport.RoleReceivable, FundParty: "c", Customer: "c", Order: "o", Taken: m(usd, 100), Given: m(cny, 700), Difference: &gain},
		glexport.Application{Target: glexport.RoleReceivable, CreditNote: true, Customer: "c", Order: "o", Taken: m(cny, 100), Given: m(cny, 100)},
		glexport.Charge{Supplier: "s", Order: "o", FeeCategory: "fee", Amount: m(cny, 100)},
		glexport.Charge{Supplier: "s", Order: "o", FeeCategory: "fee", Recharged: true, Amount: m(cny, 100)},
	}
	facts := make([]glexport.Fact, len(postings))
	for i, p := range postings {
		facts[i] = glexport.Fact{Key: glexport.Key{Source: glexport.SourceStatement, ID: string(rune('a' + i)), Event: glexport.EventRecorded},
			At: time.Date(2026, 12, 1, 0, 0, i, 0, time.UTC), Posting: p}
	}
	accounts := glexport.Accounts{Roles: map[string]glexport.Account{}, Banks: map[string]string{"b": "1002"}}
	for _, r := range polapi.PostingRoles() {
		accounts.Roles[r.Role] = glexport.Account{Code: r.Role, Dimensions: r.Dimensions}
	}
	rate, err := kernel.ParseExchangeRate(usd, cny, "7.1")
	if err != nil {
		t.Fatal(err)
	}
	vouchers, err := glexport.Build("batch", glexport.Profile{Book: cny, Zone: time.UTC}, accounts, []glexport.Rate{{Value: rate}}, facts, nil)
	if err != nil {
		t.Fatal(err)
	}
	posted := map[string]bool{}
	for _, v := range vouchers {
		for _, l := range v.Lines {
			if posted[l.Role] = true; len(l.Missing) > 0 {
				t.Errorf("%s: a line of role %s does not state %v", v.Summary, l.Role, l.Missing)
			}
		}
	}
	mapped := append(slices.Collect(maps.Keys(accounts.Roles)), glexport.RoleBank)
	if got := slices.Sorted(maps.Keys(posted)); !slices.Equal(got, slices.Sorted(slices.Values(mapped))) {
		t.Errorf("the facts post to %v, the profile maps %v", got, mapped)
	}
}

// The constants the contract, the rules and POL each state are the same.
func TestTheExportSpeaksOneLanguage(t *testing.T) {
	for _, x := range []struct{ got, want []string }{
		{api.GLExportStatuses, []string{glexport.StatusPrepared, glexport.StatusReleased, glexport.StatusPosted, glexport.StatusDiscarded}},
		{api.GLFormats, []string{glexport.FormatJSON, glexport.FormatCSV, glexport.FormatKingdee, glexport.FormatYonyou}},
		{[]string{polapi.LedgerKingdee, polapi.LedgerYonyou}, []string{glexport.FormatKingdee, glexport.FormatYonyou}},
		{[]string{polapi.AuxiliaryCustomer, polapi.AuxiliarySupplier, polapi.AuxiliaryOrder}, []string{glexport.DimensionCustomer,
			glexport.DimensionSupplier, glexport.DimensionOrder}},
		{[]string{api.KindGLPostingProfile, api.KindFXRate}, []string{polapi.KindGLPostingProfile, polapi.KindFXRate}},
	} {
		if !slices.Equal(x.got, x.want) {
			t.Errorf("%v, not %v", x.got, x.want)
		}
	}
	if api.MaxGLVouchers != glexport.MaxVouchers {
		t.Errorf("a batch holds %d or %d vouchers", api.MaxGLVouchers, glexport.MaxVouchers)
	}
}

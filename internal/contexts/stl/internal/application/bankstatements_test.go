package application

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	bs "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/bankstatement"
)

// stated is the closed set of values field of view v states for a client's generated types.
func stated(t *testing.T, v any, field string) []string {
	f, ok := reflect.TypeOf(v).FieldByName(field)
	if !ok {
		t.Fatalf("%T has no field %s", v, field)
	}
	return strings.Split(f.Tag.Get("enum"), ",")
}

// The words the contract, the rules and POL each state are the same, and so are the bounds they share.
func TestBankStatementsSpeakOneLanguage(t *testing.T) {
	sides := []string{bs.SideAccount, bs.SideSold}
	for _, x := range []struct{ got, want []string }{
		{api.BankStatementFormats, []string{bs.FormatMT940, bs.FormatCamt053, bs.FormatTable}},
		{[]string{api.BankStatementImported, api.BankStatementDiscarded}, []string{bs.StatusImported, bs.StatusDiscarded}},
		{api.BankLineStates, []string{bs.LineOpen, bs.LineMatched, bs.LineSetAside, bs.LineDiscarded}},
		{api.BankLineCategories, []string{bs.CategoryBankCharge, bs.CategoryInterest, bs.CategoryOwnTransfer, bs.CategoryOther}},
		{stated(t, api.BankLineDecisionView{}, "Decision"), []string{bs.DecisionMatched, bs.DecisionSetAside, bs.DecisionReopened, bs.DecisionReleased}},
		{stated(t, api.BankProposalView{}, "Basis"), []string{bs.ProposedByReference, bs.ProposedByAmount}},
		{stated(t, api.BankRecordView{}, "Side"), sides},
		{stated(t, api.BankLineRecordView{}, "Side"), sides},
		{stated(t, api.FundStatementLineView{}, "Side"), sides},
		{stated(t, api.BankLineDecisionView{}, "Category"), api.BankLineCategories},
		{stated(t, api.BankLineSummary{}, "Category"), api.BankLineCategories},
		{stated(t, api.BankLineSummary{}, "State"), api.BankLineStates},
		{stated(t, api.BankStatementSummary{}, "State"), api.BankStatementStates},
		{stated(t, api.BankStatementSummary{}, "Format"), api.BankStatementFormats},
		{stated(t, api.ImportBankStatement{}, "Format"), api.BankStatementFormats},
		{stated(t, api.SetAsideBankLine{}, "Category"), api.BankLineCategories},
		{[]string{polapi.SignCreditPositive, polapi.SignDebitPositive, polapi.SignByColumn}, []string{bs.SignCreditPositive, bs.SignDebitPositive,
			bs.SignByColumn}},
		{[]string{api.KindBankStatementLayout, api.KindBankAccount}, []string{polapi.KindBankStatementLayout, polapi.KindBankAccount}},
	} {
		if !slices.Equal(x.got, x.want) {
			t.Errorf("%v, not %v", x.got, x.want)
		}
	}
	if api.MaxBankStatementLines != bs.MaxLines {
		t.Errorf("a statement holds %d or %d lines", api.MaxBankStatementLines, bs.MaxLines)
	}
	for _, mark := range []string{polapi.MarkNone, polapi.MarkComma, polapi.MarkPoint, polapi.MarkSpace, polapi.MarkApostrophe} {
		if _, ok := layoutMarks[mark]; !ok {
			t.Errorf("no character stands for the mark %s", mark)
		}
	}
	// A reference the reads propose for fund.record is one its contract takes, up to the longest.
	for _, reference := range []string{"NTRF/2026.11-03:7_a", strings.Repeat("9", 64), strings.Repeat("9", 65), "-1", "转账", "a b", ""} {
		c := api.RecordFund{IdempotencyKey: "k", FundRecordID: "f", FundKind: api.FundNonGoods, CounterpartyID: "c",
			Currency: api.ConfigRef{Kind: api.KindCurrency, ConfigID: "USD", Revision: 1}, BankAccount: api.ConfigRef{Kind: api.KindBankAccount,
				ConfigID: "b", Revision: 1}, ReceivedAmount: "1", ValueDate: "2026-11-03T00:00:00.000000Z", BankReference: reference,
			StatementLine: &api.StatementLineRef{StatementID: "s", Line: 1}}
		if err := c.Validate(); (err == nil) != bs.Recordable.MatchString(reference) || err != nil && !strings.HasSuffix(err.Error(), "/args/bank_reference") {
			t.Errorf("reference %q: %v", reference, err)
		}
	}
}

// A file in GB18030 reads as its text, and one in another encoding than its layout states is refused, not read wrong.
func TestDecoded(t *testing.T) {
	gb := []byte{0xC8, 0xD5, 0xC6, 0xDA} // 日期
	for _, c := range []struct {
		content  []byte
		encoding string
		want     string
		refused  bool
	}{
		{gb, polapi.EncodingGB18030, "日期", false},
		{[]byte("日期"), polapi.EncodingUTF8, "日期", false},
		{gb, polapi.EncodingUTF8, "", true},
		{[]byte{0xFF, 0xFF}, polapi.EncodingGB18030, "", true},
		{append(gb, 0xC8), polapi.EncodingGB18030, "", true},
	} {
		if got, err := decoded(c.content, c.encoding); got != c.want || (err != nil) != c.refused {
			t.Errorf("%x as %s: %q, %v", c.content, c.encoding, got, err)
		}
	}
}

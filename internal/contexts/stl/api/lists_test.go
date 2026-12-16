package api

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The closed contract of STL's list queries (lists.go): a query that names nothing is valid; every filter that is
// set is of its closed set or form, and is refused at the member it names; the paging is refused at after or limit.
func TestListQueriesRefuseWhatTheyDoNotAccept(t *testing.T) {
	const at, later = "2026-12-01T00:00:00Z", "2026-12-02T00:00:00.000001Z"
	for name, c := range map[string]struct {
		q    interface{ Validate() error }
		want string
	}{
		"no filter: statements":  {StatementListQuery{}, ""},
		"no filter: balances":    {BalanceListQuery{}, ""},
		"no filter: funds":       {FundRecordListQuery{}, ""},
		"no filter: credit note": {CreditNoteListQuery{}, ""},
		"no filter: charges":     {ChargeListQuery{}, ""},
		"every filter: statements": {StatementListQuery{Kind: StatementPurchase, Status: StatementReversed, CounterpartyID: "supplier.1", OrderID: "order.1",
			CommitmentID: "commitment.1", Number: "APS-202612-00001", From: at, Until: later, Search: "aps", After: "", Limit: kernel.MaxListPage}, ""},
		"every filter: balances": {BalanceListQuery{Status: StatementConfirmed, CounterpartyID: "customer.1", OrderID: "order.1", CommitmentID: "commitment.1",
			Number: "ARS-202612-00001", DueFrom: at, DueUntil: later, Search: "x", Limit: 1}, ""},
		"every filter: funds": {FundRecordListQuery{Direction: DirectionOut, Kind: FundReturnedRemittance, Status: FundReversed, CounterpartyID: "customer.1",
			Number: "PV-202612-00001", From: at, Until: later, Search: "MT103/1"}, ""},
		"every filter: credit notes": {CreditNoteListQuery{Kind: CreditClaim, Status: CreditRejected, StatementID: "st.1", OrderID: "order.1",
			CounterpartyID: "customer.1", Number: "CN-202612-00001", From: at, Until: later, Search: "cn"}, ""},
		"every filter: charges": {ChargeListQuery{Status: ChargePending, SourceKind: ChargeSourceInternal, SourcePartyID: "forwarder.1", OrderID: "order.1",
			CostComponent: ComponentInsurance, Number: "CHG-202612-00001", From: "2026-12-01", Until: "2026-12-02", Search: "BILL 1"}, ""},

		// The opening items (opening.go), a list since stl-read-followups.
		"no filter: openings":       {OpeningListQuery{}, ""},
		"every filter: openings":    {OpeningListQuery{CutoffAt: at, Limit: kernel.MaxListPage}, ""},
		"opening cutoff, a date":    {OpeningListQuery{CutoffAt: "2026-12-01"}, "/cutoff_at"},
		"opening cutoff, an offset": {OpeningListQuery{CutoffAt: "2026-12-01T00:00:00+08:00"}, "/cutoff_at"},
		"opening after":             {OpeningListQuery{After: "x"}, "/after"},
		"opening limit":             {OpeningListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},

		"statement kind":         {StatementListQuery{Kind: "opening"}, "/kind"},
		"statement status":       {StatementListQuery{Status: "open"}, "/status"},
		"statement counterparty": {StatementListQuery{CounterpartyID: "a b"}, "/counterparty_id"},
		"statement order":        {StatementListQuery{OrderID: "-o"}, "/order_id"},
		"statement commitment":   {StatementListQuery{CommitmentID: "c/1"}, "/commitment_id"},
		"statement number":       {StatementListQuery{Number: "ars-1"}, "/number"},
		"statement from, a date": {StatementListQuery{From: "2026-12-01"}, "/from"},
		"statement until":        {StatementListQuery{Until: "2026-12-01T00:00:00+08:00"}, "/until"},
		"statement empty period": {StatementListQuery{From: at, Until: at}, "/until"},
		"statement period back":  {StatementListQuery{From: later, Until: at}, "/until"},
		"statement search":       {StatementListQuery{Search: "\t"}, "/q"},
		"statement after":        {StatementListQuery{After: "x"}, "/after"},
		"statement limit":        {StatementListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},
		"statement limit below":  {StatementListQuery{Limit: -1}, "/limit"},

		"balance status":       {BalanceListQuery{Status: "paid"}, "/status"},
		"balance commitment":   {BalanceListQuery{CommitmentID: "c 1"}, "/commitment_id"},
		"balance due from":     {BalanceListQuery{DueFrom: "soon"}, "/due_from"},
		"balance due until":    {BalanceListQuery{DueUntil: "2026-12-01"}, "/due_until"},
		"balance empty period": {BalanceListQuery{DueFrom: at, DueUntil: at}, "/due_until"},
		"balance limit":        {BalanceListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},

		"fund direction":    {FundRecordListQuery{Direction: "inbound"}, "/direction"},
		"fund kind":         {FundRecordListQuery{Kind: "deposit"}, "/kind"},
		"fund status":       {FundRecordListQuery{Status: "applied"}, "/status"},
		"fund counterparty": {FundRecordListQuery{CounterpartyID: "a b"}, "/counterparty_id"},
		"fund number":       {FundRecordListQuery{Number: "RV 1"}, "/number"},
		"fund empty period": {FundRecordListQuery{From: at, Until: at}, "/until"},
		"fund search":       {FundRecordListQuery{Search: " "}, "/q"},

		"credit note kind":      {CreditNoteListQuery{Kind: "discount"}, "/kind"},
		"credit note status":    {CreditNoteListQuery{Status: "open"}, "/status"},
		"credit note statement": {CreditNoteListQuery{StatementID: "a b"}, "/statement_id"},
		"credit note from":      {CreditNoteListQuery{From: "x"}, "/from"},

		"charge status":            {ChargeListQuery{Status: "paid"}, "/status"},
		"charge source kind":       {ChargeListQuery{SourceKind: "invoice"}, "/source_kind"},
		"charge source party":      {ChargeListQuery{SourcePartyID: "a b"}, "/source_party_id"},
		"charge cost component":    {ChargeListQuery{CostComponent: "freight"}, "/cost_component"},
		"charge from, a timestamp": {ChargeListQuery{From: at}, "/from"},
		"charge until, no day":     {ChargeListQuery{Until: "2026-02-30"}, "/until"},
		"charge empty period":      {ChargeListQuery{From: "2026-12-01", Until: "2026-12-01"}, "/until"},
		"charge after":             {ChargeListQuery{After: "x"}, "/after"},
	} {
		if got := pathOf(c.q.Validate()); got != c.want {
			t.Errorf("%s: refused at %q, want %q", name, got, c.want)
		}
	}
}

// A period is bounded by the instants (for charges, the days) it names and by nothing else: a bound that is not set
// is nil, and the zero instant 0001-01-01T00:00:00Z is a bound like any other.
func TestAListPeriodIsBoundedByWhatItNames(t *testing.T) {
	if from, until := (StatementListQuery{}).Period(); from != nil || until != nil {
		t.Errorf("a query without a period bounds %v, %v", from, until)
	}
	zero := "0001-01-01T00:00:00Z"
	if err := (FundRecordListQuery{Until: zero}).Validate(); err != nil {
		t.Fatalf("until the zero instant: %v", err)
	}
	if from, until := (FundRecordListQuery{Until: zero}).Period(); from != nil || until == nil || !until.IsZero() {
		t.Errorf("until the zero instant bounds %v, %v", from, until)
	}
	if got := pathOf((CreditNoteListQuery{From: zero, Until: zero}).Validate()); got != "/until" {
		t.Errorf("an empty period at the zero instant is refused at %q", got)
	}
	from, until := (BalanceListQuery{DueFrom: "2026-12-01T08:00:00.123456Z", DueUntil: "2026-12-31T00:00:00Z"}).DuePeriod()
	if from == nil || until == nil || !from.Equal(time.Date(2026, 12, 1, 8, 0, 0, 123456000, time.UTC)) ||
		!until.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("a due period bounds %v, %v", from, until)
	}
	day, next := (ChargeListQuery{From: "2026-11-10", Until: "2026-11-11"}).Period()
	if day == nil || next == nil || !day.Equal(time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)) || next.Sub(*day) != 24*time.Hour {
		t.Errorf("a period of days bounds %v, %v", day, next)
	}
}

package api

import (
	"strings"
	"testing"
)

// The closed contract of the bank statements' commands and reads, and of the fund record made from a line: each member is
// refused at its own path. A layout is stated for a table and for nothing else.
func TestBankStatementContract(t *testing.T) {
	account := ConfigRef{Kind: KindBankAccount, ConfigID: "bank.usd", Revision: 1}
	file := ImportBankStatement{IdempotencyKey: "k", StatementID: "bs.1", BankAccount: account, FileID: "file.1", Format: BankFormatMT940}
	table := edited(file, func(c *ImportBankStatement) {
		c.Format, c.Layout = BankFormatTable, &ConfigRef{Kind: KindBankStatementLayout, ConfigID: "layout.1", Revision: 2}
	})
	match := MatchBankLine{IdempotencyKey: "k", StatementID: "bs.1", Line: 3, ExpectedVersion: 1, FundRecordIDs: []string{"fund.1", "fund.2"}}
	aside := SetAsideBankLine{IdempotencyKey: "k", StatementID: "bs.1", Line: 3, ExpectedVersion: 1, Category: BankCategoryCharge, Note: "账户管理费"}
	reopen := ReopenBankLine{IdempotencyKey: "k", StatementID: "bs.1", Line: 3, ExpectedVersion: 2, Reason: "The other payment is meant"}
	discard := DiscardBankStatement{IdempotencyKey: "k", StatementID: "bs.1", ExpectedVersion: 1, Reason: "Read with the wrong layout"}
	fund := RecordFund{IdempotencyKey: "k", FundRecordID: "fund.1", FundKind: FundReceipt, CounterpartyID: "party.1",
		Currency: ConfigRef{Kind: KindCurrency, ConfigID: "USD", Revision: 1}, BankAccount: account, ReceivedAmount: "10", ValueDate: "2026-12-10T01:00:00Z",
		BankReference: "TT-1", StatementLine: &StatementLineRef{StatementID: "bs.1", Line: 3}}
	period := BankReconciliationQuery{BankAccountID: "bank.usd", From: "2026-01-01", Until: "2027-01-01"}
	refusals(t, map[string]struct {
		contract validated
		path     string
	}{
		"import":                    {file, ""},
		"import one of several":     {edited(file, func(c *ImportBankStatement) { c.StatementNumber = "00012/001" }), ""},
		"import a table":            {table, ""},
		"import key":                {edited(file, func(c *ImportBankStatement) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"import id":                 {edited(file, func(c *ImportBankStatement) { c.StatementID = "" }), "/args/statement_id"},
		"import a long id":          {edited(file, func(c *ImportBankStatement) { c.StatementID = strings.Repeat("s", 60) }), "/args/statement_id"},
		"import account":            {edited(file, func(c *ImportBankStatement) { c.BankAccount.Kind = KindCurrency }), "/args/bank_account/kind"},
		"import file":               {edited(file, func(c *ImportBankStatement) { c.FileID = "" }), "/args/file_id"},
		"import format":             {edited(file, func(c *ImportBankStatement) { c.Format = "pdf" }), "/args/format"},
		"import without a layout":   {edited(table, func(c *ImportBankStatement) { c.Layout = nil }), "/args/layout"},
		"import a needless layout":  {edited(table, func(c *ImportBankStatement) { c.Format = BankFormatCamt053 }), "/args/layout"},
		"import another layout":     {edited(table, func(c *ImportBankStatement) { c.Layout = &account }), "/args/layout/kind"},
		"import a long number":      {edited(file, func(c *ImportBankStatement) { c.StatementNumber = strings.Repeat("1", 36) }), "/args/statement_number"},
		"import a table's number":   {edited(table, func(c *ImportBankStatement) { c.StatementNumber = "12" }), "/args/statement_number"},
		"match":                     {match, ""},
		"match key":                 {edited(match, func(c *MatchBankLine) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"match statement":           {edited(match, func(c *MatchBankLine) { c.StatementID = "a b" }), "/args/statement_id"},
		"match line":                {edited(match, func(c *MatchBankLine) { c.Line = 0 }), "/args/line"},
		"match a line too far":      {edited(match, func(c *MatchBankLine) { c.Line = MaxBankStatementLines + 1 }), "/args/line"},
		"match version":             {edited(match, func(c *MatchBankLine) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"match nothing":             {edited(match, func(c *MatchBankLine) { c.FundRecordIDs = nil }), "/args/fund_record_ids"},
		"match many":                {edited(match, func(c *MatchBankLine) { c.FundRecordIDs = make([]string, 51) }), "/args/fund_record_ids"},
		"match one twice":           {edited(match, func(c *MatchBankLine) { c.FundRecordIDs = []string{"fund.1", "fund.1"} }), "/args/fund_record_ids/1"},
		"set aside":                 {aside, ""},
		"set aside line":            {edited(aside, func(c *SetAsideBankLine) { c.Line = -1 }), "/args/line"},
		"set aside category":        {edited(aside, func(c *SetAsideBankLine) { c.Category = "fee" }), "/args/category"},
		"set aside without a note":  {edited(aside, func(c *SetAsideBankLine) { c.Note = " " }), "/args/note"},
		"reopen":                    {reopen, ""},
		"reopen version":            {edited(reopen, func(c *ReopenBankLine) { c.ExpectedVersion = -1 }), "/args/expected_version"},
		"reopen, why":               {edited(reopen, func(c *ReopenBankLine) { c.Reason = "" }), "/args/reason"},
		"discard":                   {discard, ""},
		"discard statement":         {edited(discard, func(c *DiscardBankStatement) { c.StatementID = "" }), "/args/statement_id"},
		"discard, why":              {edited(discard, func(c *DiscardBankStatement) { c.Reason = "" }), "/args/reason"},
		"from a line":               {fund, ""},
		"from a line, and evidence": {edited(fund, func(c *RecordFund) { c.EvidenceIDs = []string{"src.1"} }), ""},
		"from a line, bad evidence": {edited(fund, func(c *RecordFund) { c.EvidenceIDs = []string{"a b"} }), "/args/evidence_ids/0"},
		"from no line, no evidence": {edited(fund, func(c *RecordFund) { c.StatementLine = nil }), "/args/evidence_ids"},
		"from no statement":         {edited(fund, func(c *RecordFund) { c.StatementLine = &StatementLineRef{Line: 1} }), "/args/statement_line/statement_id"},
		"from line none":            {edited(fund, func(c *RecordFund) { c.StatementLine = &StatementLineRef{StatementID: "bs.1"} }), "/args/statement_line/line"},

		"list": {BankStatementListQuery{BankAccountID: "bank.usd", State: BankStatementOpen, Gap: BankGapFound, From: "2026-01-01", Until: "2026-12-31",
			Search: "00012"}, ""},
		"list account":     {BankStatementListQuery{BankAccountID: "a b"}, "/bank_account_id"},
		"list state":       {BankStatementListQuery{State: BankStatementImported}, "/state"},
		"list gap":         {BankStatementListQuery{Gap: "none"}, "/gap"},
		"list from":        {BankStatementListQuery{From: "2026"}, "/from"},
		"list until":       {BankStatementListQuery{Until: "2026-02-30"}, "/until"},
		"list text":        {BankStatementListQuery{Search: " "}, "/q"},
		"list a long page": {BankStatementListQuery{Limit: 201}, "/limit"},
		"lines":            {BankLineListQuery{StatementID: "bs.1", State: BankLineOpen, Direction: DirectionIn, From: "2026-01-01", Until: "2026-01-31"}, ""},
		"lines account":    {BankLineListQuery{BankAccountID: "a b"}, "/bank_account_id"},
		"lines statement":  {BankLineListQuery{StatementID: "a b"}, "/statement_id"},
		"lines state":      {BankLineListQuery{State: "done"}, "/state"},
		"lines direction":  {BankLineListQuery{Direction: "credit"}, "/direction"},
		"lines from":       {BankLineListQuery{From: "x"}, "/from"},
		"lines until":      {BankLineListQuery{Until: "x"}, "/until"},
		"lines after":      {BankLineListQuery{After: "x"}, "/after"},

		"reconciliation":             {period, ""},
		"reconciliation of a day":    {edited(period, func(q *BankReconciliationQuery) { q.Until = q.From }), ""},
		"reconciliation account":     {edited(period, func(q *BankReconciliationQuery) { q.BankAccountID = "" }), "/bank_account_id"},
		"reconciliation from":        {edited(period, func(q *BankReconciliationQuery) { q.From = "" }), "/from"},
		"reconciliation until":       {edited(period, func(q *BankReconciliationQuery) { q.Until = "" }), "/until"},
		"reconciliation backwards":   {edited(period, func(q *BankReconciliationQuery) { q.Until = "2025-12-31" }), "/until"},
		"reconciliation over a year": {edited(period, func(q *BankReconciliationQuery) { q.Until = "2027-01-02" }), "/until"},
	})
}

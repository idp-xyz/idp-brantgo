package httpapi

import (
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
)

// Bank statements (S8-03).
const (
	stlBankStatements     = "/api/brant/v1/stl/bank_statements"
	stlBankLines          = "/api/brant/v1/stl/bank_statement_lines"
	stlBankReconciliation = "/api/brant/v1/stl/bank_reconciliation"
)

// stlBankRoutes registers STL's reads of bank statements.
func (s *server) stlBankRoutes(mux routeMux) {
	mux.Handle("GET "+stlBankStatements, listOf(s, stlBankStatements, func(p map[string]string, limit int) stlapi.BankStatementListQuery {
		return stlapi.BankStatementListQuery{BankAccountID: p["bank_account_id"], State: p["state"], Gap: p["gap"], From: p["from"], Until: p["until"],
			Search: p["q"], After: p["after"], Limit: limit}
	}, s.cfg.STL.ListBankStatements))
	mux.Handle("GET "+stlBankStatements+"/{id}", s.authenticated(read(s, s.cfg.STL.GetBankStatement, okView[stlapi.BankStatementView])))
	mux.Handle("GET "+stlBankLines, listOf(s, stlBankLines, func(p map[string]string, limit int) stlapi.BankLineListQuery {
		return stlapi.BankLineListQuery{BankAccountID: p["bank_account_id"], StatementID: p["statement_id"], State: p["state"], Direction: p["direction"],
			From: p["from"], Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}
	}, s.cfg.STL.ListBankLines))
	mux.Handle("GET "+stlBankReconciliation, listOf(s, stlBankReconciliation, func(p map[string]string, _ int) stlapi.BankReconciliationQuery {
		return stlapi.BankReconciliationQuery{BankAccountID: p["bank_account_id"], From: p["from"], Until: p["until"]}
	}, s.cfg.STL.GetBankReconciliation))
}

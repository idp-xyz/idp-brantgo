//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Two persons at the same money: who comes first decides, and the other is told what became of it. A fund record is locked
// before the statement by whoever matches, records or reverses, so they wait for each other and never stand crosswise.
func TestTwoPersonsAtTheSameMoneyAreDecidedByOrder(t *testing.T) {
	w := newBankWorld(t)
	txs := []bankTx{}
	for i := range 8 {
		txs = append(txs, bankTx{-10, 100000, fmt.Sprintf("FT%d", i+1), "Northwind Trading LLC", "x"})
	}
	w.imported("bs.1", bankFile{number: "1", from: -20, until: -1, opening: 0, txs: txs})
	w.imported("bs.2", bankFile{number: "2", from: 0, until: 0, opening: 800000, txs: []bankTx{{0, 100, "FT9", "x", "x"}}})
	for i := range 4 {
		w.recorded(fmt.Sprintf("fund.%d", i+1), stlapi.FundReceipt, "USD", "1000.00", -10, fmt.Sprintf("x%d", i+1))
	}
	reverse := func(id string) func() error {
		return func() error {
			_, err := w.bank.ReverseFund(w.manager, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: id, ExpectedVersion: 1, Reason: "银行退回（合成）", EvidenceIDs: []string{w.advice}})
			return err
		}
	}
	match := func(id string, line int, fund string) func() error {
		return func() error { return w.match(id, line, 1, fund) }
	}
	pool := pgtest.AppPool(t)
	for _, c := range []struct {
		what, table, row string
		first, second    func() error
		code, reason     string
	}{
		{"one record for two lines", "fund_record", "fund_record_id = 'fund.1'", match("bs.1", 1, "fund.1"), match("bs.1", 2, "fund.1"), kernel.CodeInvalidState,
			"fund.1 is matched with line 1 of bs.1"},
		{"a match, then the record's reversal", "fund_record", "fund_record_id = 'fund.2'", match("bs.1", 3, "fund.2"), reverse("fund.2"), "OK", ""},
		{"a reversal, then a match with the record", "fund_record", "fund_record_id = 'fund.3'", reverse("fund.3"), match("bs.1", 4, "fund.3"), kernel.CodeInvalidState,
			"fund.3 is reversed"},
		{"a record made from a line, then a match of the line", "bank_statement", "statement_id = 'bs.1'", func() error {
			_, err := w.bank.RecordFund(w.treasury, w.fromLine("fund.line", "bs.1", 5))
			return err
		}, match("bs.1", 5, "fund.4"), kernel.CodeVersionConflict, ""},
		{"two records made from a line", "bank_statement", "statement_id = 'bs.1'", func() error {
			_, err := w.bank.RecordFund(w.treasury, w.fromLine("fund.6a", "bs.1", 6))
			return err
		}, func() error {
			_, err := w.bank.RecordFund(w.treasury2, w.fromLine("fund.6b", "bs.1", 6))
			return err
		}, stlapi.CodeBusinessKeyConflict, "The bank reference is recorded on the account as fund.6a"},
		{"a match, then the discarding", "bank_statement", "statement_id = 'bs.1'", match("bs.1", 7, "fund.4"), func() error { return w.discard("bs.1") }, kernel.CodeInvalidState,
			"lines are matched or set aside: open them again first"},
		{"a discarding, then a line set aside", "bank_statement", "statement_id = 'bs.2'", func() error { return w.discard("bs.2") }, func() error {
			return w.setAside("bs.2", 1, 1, stlapi.BankCategoryOther)
		}, kernel.CodeInvalidState, "The statement is discarded"},
	} {
		_, release := w.holding(`SELECT 1 FROM brant_stl.` + c.table + ` WHERE ` + c.row + ` FOR UPDATE`)
		first, second := make(chan error, 1), make(chan error, 1)
		go func() { first <- c.first() }()
		awaitWaiters(t, pool, "brant_stl."+c.table, 1)
		go func() { second <- c.second() }()
		awaitWaiters(t, pool, "brant_stl."+c.table, 2)
		release()
		if one, other := <-first, <-second; one != nil || code(other) != c.code || !strings.Contains(reasonOf(other), c.reason) {
			t.Errorf("%s: %v, then %v %q; want none, then %s %q", c.what, one, other, reasonOf(other), c.code, c.reason)
		}
	}
	var lines []string
	for _, l := range w.statement("bs.1").Lines {
		s := l.State
		for _, r := range l.Records {
			s += " " + r.FundRecordID
		}
		lines = append(lines, s)
	}
	if want := []string{"matched fund.1", "open", "open", "open", "matched fund.line", "matched fund.6a", "matched fund.4", "open"}; !slices.Equal(lines, want) {
		t.Errorf("the lines stand %q, want %q", lines, want)
	}

	// One file, or one line in two files, imported at the same time: one statement stands.
	for i := range 3 {
		day := -100 - 10*i
		one := bankFile{number: "1", from: day, until: day + 4, opening: 0, txs: []bankTx{{day + 3, 5000, fmt.Sprintf("R%d", i), "x", "x"}}}
		other := one
		other.number, other.until = "2", day+3
		same := w.uploaded(fmt.Sprintf("race.%d", i), "race.sta", w.mt940(one))
		overlapping := w.uploaded(fmt.Sprintf("race.%d.b", i), "race.sta", w.mt940(other))
		for name, files := range map[string][2]string{"same": {same, same}, "line": {same, overlapping}} {
			ids, results := []string{fmt.Sprintf("race.%s.%d.a", name, i), fmt.Sprintf("race.%s.%d.b", name, i)}, make(chan error, 2)
			for k, id := range ids {
				go func() {
					_, err := w.bank.ImportBankStatement(w.treasury, w.importCmd(id, "USD", files[k], stlapi.BankFormatMT940))
					results <- err
				}()
			}
			want := map[string]string{"same": stlapi.CodeBusinessKeyConflict, "line": stlapi.CodeBankLineDuplicate}[name]
			got := []string{code(<-results), code(<-results)}
			if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values([]string{"OK", want}))) {
				t.Errorf("%s: outcomes %q", name, got)
			}
			for _, id := range ids {
				if v, err := w.bank.GetBankStatement(w.treasury, id); err == nil {
					w.must(w.discard(v.StatementID))
				}
			}
		}
	}
}

// The database holds the rules against any writer: what was read never changes and nothing is added to it, a line moves only
// with a decision, a match is what the record moved, a reversed record is matched with nothing, and a company sees its own.
func TestTheDatabaseKeepsWhatABankStatementSays(t *testing.T) {
	w := newBankWorld(t)
	w.imported("bs.1", bankFile{number: "1", from: -20, until: -1, opening: 0, txs: []bankTx{{-18, 500000, "FT1", "Northwind Trading LLC", "x"}, {-15, -1500, "", "", "手续费"}}})
	w.recorded("fund.1", stlapi.FundReceipt, "USD", "5000.00", -18, "x1")
	w.recorded("fund.2", stlapi.FundPayment, "USD", "14.99", -15, "x2")
	w.must(w.match("bs.1", 1, 1, "fund.1"))
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	w.must(err)
	in := func(company string, do func(ctx context.Context, exec bentopg.Executor) error) error {
		return bento.ScopeTransactor{DB: db, Scope: w.scope(company)}.WithinTransaction(context.Background(), func(ctx context.Context) error {
			exec, err := db.RequireExecutor(ctx)
			if err != nil {
				return err
			}
			return do(ctx, exec)
		})
	}
	decide := func(line, version int, kind string) string {
		return fmt.Sprintf(`INSERT INTO brant_stl.bank_statement_decision (tenant_id, company_id, statement_id, line_no, version, kind, category, note, decided_by_kind,
			decided_by_id, decide_epoch, decided_at) VALUES (current_setting('app.tenant_id'), 'company.A', 'bs.1', %d, %d, '%s', CASE '%[3]s' WHEN 'set_aside' THEN 'other' END,
			CASE WHEN '%[3]s' <> 'matched' THEN 'x' END, 'human', 'x', 1, now())`, line, version, kind)
	}
	moved := func(line, version int, state string) string {
		return fmt.Sprintf(`UPDATE brant_stl.bank_statement_line SET state = '%s', version = %d WHERE statement_id = 'bs.1' AND line_no = %d`, state, version, line)
	}
	matched := func(line, version int, fund, minor string) string {
		return fmt.Sprintf(`INSERT INTO brant_stl.bank_statement_match (tenant_id, company_id, statement_id, line_no, version, fund_record_id, side, amount_minor)
			VALUES (current_setting('app.tenant_id'), 'company.A', 'bs.1', %d, %d, '%s', 'account', %s)`, line, version, fund, minor)
	}
	for _, c := range []struct {
		what, refused string
		statements    []string
	}{
		{"an amount changed", "permission denied", []string{`UPDATE brant_stl.bank_statement_line SET amount_minor = 1 WHERE line_no = 2`}},
		{"a balance changed", "permission denied", []string{`UPDATE brant_stl.bank_statement SET closing_minor = 1`}},
		{"a line removed", "permission denied", []string{`DELETE FROM brant_stl.bank_statement_line WHERE line_no = 2`}},
		{"a decision changed", "permission denied", []string{`UPDATE brant_stl.bank_statement_decision SET decided_by_id = 'y'`}},
		{"a line added", "does not move so", []string{`INSERT INTO brant_stl.bank_statement_line (tenant_id, company_id, statement_id, line_no, line_id, bank_account_id, booking_date,
			value_date, direction, amount_minor, line_key, state, version, updated_at) SELECT tenant_id, company_id, statement_id, 3, 'bs.1:0003', bank_account_id, booking_date, value_date,
			'in', 1, repeat('0', 64), 'open', 1, now() FROM brant_stl.bank_statement_line WHERE line_no = 2`}},
		{"a line moved twice at once", "does not move so", []string{decide(2, 2, "set_aside"), moved(2, 3, "set_aside")}},
		{"a line moved without a decision", "is not what was decided on it", []string{moved(2, 2, "set_aside")}},
		{"a decision that moves no line", "is not what was decided on it", []string{decide(2, 2, "set_aside")}},
		{"a line said to be matched with nothing", "is not what was decided on it", []string{decide(2, 2, "matched"), moved(2, 2, "matched")}},
		{"a match short of the line", "is not what was decided on it", []string{decide(2, 2, "matched"), matched(2, 2, "fund.2", "1499"), moved(2, 2, "matched")}},
		{"a match of more than the record moved", "is not what line 2 of bs.1 says", []string{decide(2, 2, "matched"), matched(2, 2, "fund.2", "1500")}},
		{"a match of the other way", "is not what line 1 of bs.1 says", []string{decide(1, 3, "matched"), matched(1, 3, "fund.2", "1499")}},
		{"a line opened with its match standing", "is not what was decided on it", []string{decide(1, 3, "reopened"), moved(1, 3, "open")}},
		{"a match that ends by itself", "is not what was decided on it", []string{`UPDATE brant_stl.bank_statement_match SET released_version = 3`}},
		{"a statement with a line decided discarded", "do not lead from its opening to its closing balance", []string{`UPDATE brant_stl.bank_statement SET status = 'discarded', version = 2,
			discarded_by_kind = 'human', discarded_by_id = 'x', discard_epoch = 1, discarded_at = now(), discard_reason = 'x', updated_at = now()`}},
	} {
		err := in("company.A", func(ctx context.Context, exec bentopg.Executor) error {
			for _, s := range c.statements {
				if _, err := exec.Exec(ctx, s); err != nil {
					return err
				}
			}
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), c.refused) {
			t.Errorf("%s: %v, want %q", c.what, err, c.refused)
		}
	}
	for company, want := range map[string]int{"company.A": 1 + 2 + 1 + 1, "company.B": 0} {
		var n int
		w.must(in(company, func(ctx context.Context, exec bentopg.Executor) error {
			return exec.QueryRow(ctx, `SELECT (SELECT count(*) FROM brant_stl.bank_statement) + (SELECT count(*) FROM brant_stl.bank_statement_line)
				+ (SELECT count(*) FROM brant_stl.bank_statement_decision) + (SELECT count(*) FROM brant_stl.bank_statement_match)`).Scan(&n)
		}))
		if n != want {
			t.Errorf("%s sees %d rows of bank statements, want %d", company, n, want)
		}
	}
	if l := w.line("bs.1", 2); l.State != stlapi.BankLineOpen || l.RowVersion != 1 {
		t.Errorf("after the attempts %+v", l.BankLineSummary)
	}
}

// The lists follow the rules of every list (list_proof_integration_test.go), and the reconciliation those of an answer that is
// no page. A statement is the whole company's: a caller with another data scope is listed none and reads none by its ID.
func TestBankStatementLists(t *testing.T) {
	w := newBankWorld(t)
	w.recorded("fund.1", stlapi.FundReceipt, "USD", "5000.00", -48, "FT1")
	w.recorded("fund.like", stlapi.FundReceipt, "USD", "77.00", -44, "x2")
	first := bankFile{number: "101", from: -50, until: -41, opening: 0, txs: []bankTx{{-48, 500000, "FT1", "Northwind Trading LLC", "x"}, {-45, 7700, "FT2", "Harbour LLC", "x"},
		{-45, -1500, "", "", "账户手续费"}, {-44, -50, "", "", "其他"}}}
	w.must2(w.bank.ImportBankStatement(w.treasury, w.importCmd("bs.first", "USD", w.uploaded("file.first", "first.csv", w.csvFile(first)), stlapi.BankFormatTable)))
	w.must(w.match("bs.first", 1, 1, "fund.1"))
	w.must(w.setAside("bs.first", 3, 1, stlapi.BankCategoryCharge))
	owned := bankFile{number: "102", from: -20, until: -11, opening: 1, txs: []bankTx{{-15, -2500, "FT3", "", "x"}}}
	w.must2(w.bank.ImportBankStatement(w.treasury, w.importCmd("bs.gap", "USD", w.uploaded("file.gap", "gap.sta", strings.Replace(w.mt940(owned), "NONREF", "PO-77", 1)), stlapi.BankFormatMT940)))
	w.imported("bs.done", bankFile{currency: "CNY", number: "7", from: -10, until: -1, opening: 0})
	w.imported("bs.wrong", bankFile{number: "103", from: -10, until: -1, opening: 0, txs: []bankTx{{-5, 100, "FT4", "x", "x"}}})
	w.must(w.discard("bs.wrong"))

	l := newListProof(t, w.world, "east", "olive", "tess", stlapi.PermissionRead, stlapi.PermissionAudit)
	account := func(id string) func(row) bool {
		return func(r row) bool { return r["bank_account"].(row)["id"] == id }
	}
	const statements, lines, reconciliation = apiRoot + "/stl/bank_statements", apiRoot + "/stl/bank_statement_lines", apiRoot + "/stl/bank_reconciliation"
	l.prove(t, provedList{route: statements, rows: "statements", id: by("statement_id"), at: "updated_at", command: "stl/" + stlapi.CommandListBankStatements,
		get: under(statements, "statement_id"), filters: map[string]func(row) bool{
			"bank_account_id=bank.cny":            account("bank.cny"),
			"state=open":                          is("state", "open"),
			"state=done":                          is("statement_id", "bs.done"),
			"state=discarded":                     is("statement_id", "bs.wrong"),
			"gap=found":                           is("statement_id", "bs.gap"),
			"from=" + w.day(-11):                  func(r row) bool { return r["until"].(string) >= w.day(-11) },
			"until=" + w.day(-20):                 func(r row) bool { return r["from"].(string) <= w.day(-20) },
			"q=102":                               is("statement_id", "bs.gap"),
			"q=BS.F":                              is("statement_id", "bs.first"),
			"bank_account_id=bank.usd&state=open": func(r row) bool { return account("bank.usd")(r) && r["state"] == "open" },
		}})
	l.prove(t, provedList{route: lines, rows: "lines", id: by("line_id"), at: "updated_at", command: "stl/" + stlapi.CommandListBankLines, filters: map[string]func(row) bool{
		"bank_account_id=bank.usd&state=open": is("state", "open"),
		"statement_id=bs.gap":                 is("statement_id", "bs.gap"),
		"state=matched":                       is("line_id", "bs.first:0001"),
		"state=set_aside":                     is("line_id", "bs.first:0003"),
		"state=discarded":                     is("line_id", "bs.wrong:0001"),
		"direction=out":                       is("direction", "out"),
		"from=" + w.day(-15):                  func(r row) bool { return r["value_date"].(string) >= w.day(-15) },
		"until=" + w.day(-45):                 func(r row) bool { return r["value_date"].(string) <= w.day(-45) },
		"q=harbour":                           is("line_id", "bs.first:0002"),
		"q=手续费":                               is("line_id", "bs.first:0003"),
		"q=PO-77":                             is("line_id", "bs.gap:0001"),
		"q=FT4":                               is("line_id", "bs.wrong:0001"),
	}})
	period := "?bank_account_id=bank.usd&from=" + w.day(-50) + "&until=" + w.day(-1)
	l.unpaged(t, reconciliation, "stl/"+stlapi.CommandGetBankReconciliation, []string{"open_lines[].category", "open_lines[].note", "open_lines[].records", "open_lines[].records[].amount_minor",
		"open_lines[].records[].fund_record_id", "open_lines[].records[].side"}, period)
	for name, c := range l.others {
		if status, body := c.do(http.MethodGet, reconciliation+period, nil); (status != http.StatusNotFound || body["code"] != kernel.CodeNotFound) && !strings.HasPrefix(name, "another") {
			t.Errorf("%s is told of the account: %d %v", name, status, body)
		} else if strings.HasPrefix(name, "another") && status == http.StatusOK && len(body["totals"].([]any))+len(body["open_lines"].([]any))+len(body["open_records"].([]any)) != 0 {
			t.Errorf("%s is told of the account: %v", name, body)
		}
	}
}

// Over HTTP with OIDC access tokens on the composed platform, as the web workbench does it: the layout is published, the
// file uploaded and imported (replayed and reconciled with the same action), a fund record made from a line without other
// evidence, a line matched, one set aside and opened again, and the account reconciled, each answer in the structure the
// OpenAPI document states. An AI agent holding every permission is refused each command.
func TestBankStatementsOverHTTP(t *testing.T) {
	w := newBankWorld(t)
	commands := []string{stlapi.CommandImportBankStatement, stlapi.CommandMatchBankLine, stlapi.CommandSetAsideBankLine, stlapi.CommandReopenBankLine, stlapi.CommandDiscardBankStatement}
	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.treasury"), DataScope: "company", Permissions: append(slices.Clone(commands), stlapi.PermissionRead)})
	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	person := func(actor, kind string, n int) *client {
		return &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", actor, kind), n: n}
	}
	treasurer, editor, reviewer, agent := person("treasury.1", "human", 300), person("editor", "human", 400), person("reviewer", "human", 500), person("agent.treasury", "ai", 600)
	ref := func(r polapi.ConfigRef) map[string]any {
		return map[string]any{"kind": r.Kind, "id": r.ConfigID, "revision": r.Revision}
	}
	const root = apiRoot + "/stl/commands/"
	for _, command := range commands {
		if status, out := agent.do("POST", root+command, map[string]any{"command": command}); status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
			t.Errorf("an agent's %s: %d %v", command, status, out)
		}
	}

	editor.command("pol", polapi.Contract, "config.save_draft", map[string]any{"kind": "bank_statement_layout", "id": "layout.http", "expected_version": 0,
		"valid_from": kernel.FormatTimestamp(newWindow().from), "data": map[string]any{"name": "合成银行网银明细", "encoding": "gb18030", "skip_rows": 1, "skip_last_rows": 1,
			"columns": map[string]any{"booking_date": "交易日期", "debit": "借方发生额", "credit": "贷方发生额", "balance": "余额", "reference": "交易流水号", "counterparty_name": "对方户名",
				"counterparty_account": "对方账号", "text": "摘要"}, "date_format": "YYYYMMDD", "thousands_mark": "comma", "decimal_mark": "point", "sign": "by_column"}})
	reviewer.command("pol", polapi.Contract, "config.publish", map[string]any{"kind": "bank_statement_layout", "id": "layout.http", "expected_version": 1, "revision": 1, "evidence_ids": []any{w.advice}, "reason": "核对了合成银行的明细表"})
	f := aMonth()
	treasurer.command("evd", evdapi.Contract, evdapi.CommandRegisterFile, map[string]any{"id": "file.http", "file_name": "十一月明细.csv", "mime_type": evdapi.MimeCSV,
		"content_base64": base64.StdEncoding.EncodeToString([]byte(w.csvFile(f)))})
	importing := map[string]any{"contract": stlapi.Contract, "command": stlapi.CommandImportBankStatement, "idempotency_key": "bank.http.import", "args": map[string]any{
		"statement_id": "bs.http", "bank_account": ref(w.bankUSD), "file_id": "file.http", "format": "table",
		"layout": map[string]any{"kind": "bank_statement_layout", "id": "layout.http", "revision": 1}}}
	status, first := treasurer.do("POST", root+stlapi.CommandImportBankStatement, importing)
	if status != http.StatusOK || first["object_id"] != "bs.http" || first["status"] != stlapi.BankStatementImported || first["row_version"] != 1.0 {
		t.Fatalf("bank_statement.import %d %v", status, first)
	}
	if status, again := treasurer.do("POST", root+stlapi.CommandImportBankStatement, importing); status != http.StatusOK || again["replayed"] != true || again["action_id"] != first["action_id"] {
		t.Errorf("the same request again %d %v", status, again)
	}
	if status, rec := treasurer.do("POST", root+stlapi.CommandImportBankStatement+"/reconcile", importing); status != http.StatusOK || rec["state"] != "committed" || rec["action_id"] != first["action_id"] {
		t.Errorf("reconcile %d %v", status, rec)
	}
	unnamed := map[string]any{"idempotency_key": "bank.http.again", "contract": stlapi.Contract, "command": stlapi.CommandImportBankStatement, "args": map[string]any{
		"statement_id": "bs.http.2", "bank_account": ref(w.bankUSD), "file_id": "file.http", "format": "table"}}
	if status, out := treasurer.do("POST", root+stlapi.CommandImportBankStatement, unnamed); status != http.StatusUnprocessableEntity || refusedMember(out) != "/args/layout" {
		t.Errorf("a table without a layout %d %v", status, out)
	}

	command := func(name string, args map[string]any) map[string]any {
		t.Helper()
		args["statement_id"] = "bs.http"
		return treasurer.command("stl", stlapi.Contract, name, args)
	}
	treasurer.command("stl", stlapi.Contract, stlapi.CommandRecordFund, map[string]any{"fund_record_id": "fund.http", "kind": stlapi.FundReceipt, "counterparty_id": "customer.1",
		"currency": ref(w.usd), "bank_account": ref(w.bankUSD), "received_amount": "5000.00", "value_date": kernel.FormatTimestamp(w.noon(-18)), "bank_reference": "FT0018001",
		"statement_line": map[string]any{"statement_id": "bs.http", "line": 1}})
	w.recorded("fund.pay", stlapi.FundPayment, "USD", "1200.50", -14, "PAY-1")
	if out := command(stlapi.CommandMatchBankLine, map[string]any{"line": 2, "expected_version": 1, "fund_record_ids": []any{"fund.pay"}}); out["object_id"] != "bs.http:0002" || out["status"] != "matched" {
		t.Errorf("matched %v", out)
	}
	command(stlapi.CommandSetAsideBankLine, map[string]any{"line": 3, "expected_version": 1, "category": "interest", "note": "合成：利息"})
	command(stlapi.CommandReopenBankLine, map[string]any{"line": 3, "expected_version": 2, "reason": "是手续费，不是利息"})
	if out := command(stlapi.CommandSetAsideBankLine, map[string]any{"line": 3, "expected_version": 3, "category": "bank_charge", "note": "合成：手续费"}); out["status"] != "set_aside" || out["row_version"] != 4.0 {
		t.Errorf("set aside %v", out)
	}
	w.recorded("fund.late", stlapi.FundReceipt, "USD", "670.00", -1, "x")

	p := newSchemaProbe(t, treasurer)
	const statement, lines, reconciliation, funds = apiRoot + "/stl/bank_statements/{id}", apiRoot + "/stl/bank_statement_lines", apiRoot + "/stl/bank_reconciliation", apiRoot + "/stl/fund_records/{id}"
	v := p.get(statement, apiRoot+"/stl/bank_statements/bs.http")
	if v["state"] != "open" || v["open_line_count"] != 1.0 || brcDig(v, "layout", "id") != "layout.http" || brcDig(v, "lines", 0, "records", 0, "fund_record_id") != "fund.http" ||
		brcDig(v, "lines", 2, "category") != "bank_charge" || brcDig(v, "lines", 3, "proposals", 0, "fund_record_id") != "fund.late" || brcDig(v, "lines", 3, "counterparty_account_end") != "1234" {
		t.Errorf("read %v", v)
	}
	if out := p.get(lines, lines+"?state=open&bank_account_id=bank.usd"); len(out["lines"].([]any)) != 1 {
		t.Errorf("the worklist %v", out)
	}
	if out := p.get(funds, apiRoot+"/stl/fund_records/fund.http"); brcDig(out, "statement_line", "file_id") != "file.http" || brcDig(out, "statement_lines", 0, "line") != 1.0 || out["evidence_ids"] != nil {
		t.Errorf("the record made from a line %v", out)
	}
	for _, member := range p.unmet(funds) {
		if strings.HasPrefix(member, "statement_line") {
			t.Errorf("the record made from a line does not hold %s", member)
		}
	}
	if out := p.get(reconciliation, reconciliation+"?bank_account_id=bank.usd&from="+w.day(-20)+"&until="+w.day(0)); brcDig(out, "totals", 0, "open_lines_minor") != "67000" ||
		brcDig(out, "open_records", 0, "fund_record_id") != "fund.late" {
		t.Errorf("reconciled %v", out)
	}
	for _, q := range []string{"?bank_account_id=bank.usd&from=" + w.day(-1) + "&until=" + w.day(-2), "?from=" + w.day(-2) + "&until=" + w.day(-1), "?bank_account_id=bank.usd&from=2026-01-01&until=2027-01-02"} {
		if status, out := treasurer.do("GET", reconciliation+q, nil); status != http.StatusUnprocessableEntity || out["code"] != kernel.CodeSchemaInvalid {
			t.Errorf("%s: %d %v", q, status, out)
		}
	}
	// Nothing an answer holds is the whole number of an account.
	if s := fmt.Sprint(v); strings.Contains(s, bankNumber) || strings.Contains(s, payerNumber) {
		t.Error("the statement shows an account number")
	}
}

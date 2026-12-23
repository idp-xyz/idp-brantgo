//go:build integration

package bootstrap_test

import (
	"context"
	"maps"
	"math/big"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads the web workbench still lacked in STL (S7-06, second half), over HTTP against the reads by ID. TRD's orders,
// FUL's shipments and PUR's deliveries are the stand-ins of the fund, ledger and result worlds; STL's rows are real.

// finance is an actor of company.A with every permission of STL's people, the company's data scope and team: what it
// confirms or records belongs to it and to team. newListProof narrows the grants of the actors it names afterwards.
func finance(w *world, id, team string) context.Context {
	w.t.Helper()
	var every []string
	for _, role := range []string{"treasury", "credit_manager", "credit_officer", "sales_clerk"} {
		every = append(every, templatePermissions(w.t, role)...)
	}
	slices.Sort(every)
	return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id), Permissions: slices.Compact(every),
		DataScope: authorization.DataScopeCompany, Team: team})
}

// ordered has TRD's stand-in show order id of customer active at revision rev with stages.
func (fw *fundWorld) ordered(id string, rev int64, customer string, currency polapi.ConfigRef, stages ...stl.OrderStage) stl.Order {
	o := stl.Order{Binding: stl.OrderBinding{OrderID: id, OrderRevision: rev, OrderHash: orderHashOf(id, rev)}, Status: stl.OrderActive,
		CustomerID: customer, Currency: stl.CurrencyRef{ID: currency.ConfigID, Revision: currency.Revision}, Stages: stages}
	fw.orders.put(o)
	return o
}

// sumOf adds the minor units member holds in each of rows.
func sumOf(rows []any, member string) string {
	sum := new(big.Int)
	for _, r := range rows {
		n, _ := new(big.Int).SetString(r.(row)[member].(string), 10)
		sum.Add(sum, n)
	}
	return sum.String()
}

// stl/order_accounts lists the order accounts exactly as each caller reads them by ID, with the stages the read by ID
// shows and their sums; stl/payment_plan_reviews the reviews of those accounts as the read of one account's shows them.
// The accounts: order.a paid its first stage and has its second open; order.b (CNY) paid nothing; order.c paid all of
// its one stage and was amended to less than it paid (open below zero, the review settled); order.d was amended twice
// (the first review superseded, the second open) after it paid more than its first stage now asks.
func TestOrderAccountAndPaymentPlanReviewLists(t *testing.T) {
	fw := newFundWorld(t)
	olive, tess, wes := finance(fw.world, "olive", "east"), finance(fw.world, "tess", "east"), finance(fw.world, "wes", "west")
	open := func(by context.Context, o stl.Order) {
		t.Helper()
		_, err := fw.stl.OpenOrderAccount(by, fw.openCmd(o))
		fw.must(err)
	}
	amend := func(by context.Context, o stl.Order) {
		t.Helper()
		_, err := fw.stl.OpenPaymentPlanReview(by, stlapi.OpenPaymentPlanReview{IdempotencyKey: fw.key(), OrderID: o.Binding.OrderID,
			OrderRevision: o.Binding.OrderRevision, OrderHash: o.Binding.OrderHash})
		fw.must(err)
	}
	later := stl.OrderStage{StageID: "P2", Trigger: "after_shipment", Days: 30, Percent: "80", AmountMinor: "80000", ReleaseControl: "documents",
		Instrument: stlapi.InstrumentLetterOfCredit}
	open(olive, fw.ordered("order.a", 1, "customer.1", fw.usd, payStage("P1", "order_confirmed", "20000"), later))
	open(tess, fw.ordered("order.b", 1, "customer.2", fw.cny, payStage("P1", "order_confirmed", "10000")))
	open(wes, fw.ordered("order.c", 1, "customer.1", fw.usd, payStage("P1", "order_confirmed", "5000")))
	open(tess, fw.ordered("order.d", 1, "customer.1", fw.usd, payStage("P1", "order_confirmed", "10000"), payStage("P2", "before_shipment", "4000")))
	fw.receipt("fund.1", "1000.00", "")
	for order, amount := range map[string]string{"order.a": "200.00", "order.c": "50.00", "order.d": "100.00"} {
		_, err := fw.apply("app."+order, "fund.1", order, "P1", amount)
		fw.must(err)
	}
	amend(wes, fw.ordered("order.c", 2, "customer.1", fw.usd, payStage("P1", "order_confirmed", "4000")))
	reviews, err := fw.stl.ListPaymentPlanReviews(wes, "order.c")
	fw.must(err)
	settle := stlapi.SettlePaymentPlanReview{IdempotencyKey: fw.key(), OrderID: "order.c", OrderRevision: 2, ExpectedVersion: reviews.AccountVersion,
		Reason: "多收部分退回客户"}
	for _, item := range reviews.Reviews[0].Items {
		settle.Items = append(settle.Items, stlapi.ReviewDisposition{Seq: item.Seq, Disposition: "accepted", Note: "客户同意"})
	}
	_, err = fw.stl.SettlePaymentPlanReview(wes, settle)
	fw.must(err)
	amend(tess, fw.ordered("order.d", 2, "customer.1", fw.usd, payStage("P1", "order_confirmed", "8000"), payStage("P2", "before_shipment", "6000")))
	amend(tess, fw.ordered("order.d", 3, "customer.1", fw.usd, payStage("P1", "order_confirmed", "9000"), payStage("P2", "before_shipment", "5000")))

	l := newListProof(t, fw.world, "east", "olive", "tess", stlapi.PermissionRead, stlapi.PermissionAudit)
	const accounts = apiRoot + "/stl/order_accounts"
	hasOpen := func(r row) bool {
		return slices.ContainsFunc(r["stages"].([]any), func(s any) bool {
			n, _ := new(big.Int).SetString(s.(row)["open_minor"].(string), 10)
			return n.Sign() > 0
		})
	}
	l.prove(t, provedList{route: accounts, rows: "order_accounts", id: by("order_id"), at: "updated_at", command: "stl/order_account.list",
		get: under(accounts, "order_id"), filters: map[string]func(row) bool{
			"party_id=customer.1":        is("party_id", "customer.1"),
			"order_id=order.b":           is("order_id", "order.b"),
			"status=open":                func(row) bool { return true },
			"open=true":                  hasOpen,
			"q=R.d":                      is("order_id", "order.d"),
			"party_id=customer.1&q=er.c": is("order_id", "order.c"),
		}})
	_, page := l.reader.do(http.MethodGet, accounts, nil)
	for _, v := range page["order_accounts"].([]any) {
		r := v.(row)
		_, one := l.reader.do(http.MethodGet, accounts+"/"+r["order_id"].(string), nil)
		stages := one["stages"].([]any)
		if !reflect.DeepEqual(r["stages"], one["stages"]) || r["amount_minor"] != sumOf(stages, "amount_minor") || r["applied_minor"] != sumOf(stages, "applied_minor") ||
			r["open_minor"] != sumOf(stages, "open_minor") {
			t.Errorf("listed %v, read by ID %v", r, one)
		}
		for _, member := range []string{"order_revision", "party_id", "currency", "status", "version", "opened_at"} {
			if r[member] != one[member] {
				t.Errorf("%s: listed %s %v, read by ID %v", r["order_id"], member, r[member], one[member])
			}
		}
	}
	want := map[string][3]string{"order.a": {"100000", "20000", "80000"}, "order.b": {"10000", "0", "10000"}, "order.c": {"4000", "5000", "-1000"},
		"order.d": {"14000", "10000", "4000"}}
	for id, sums := range want {
		r := oneOf(l.reader, accounts, "order_accounts", is("order_id", id))
		if got := [3]string{r["amount_minor"].(string), r["applied_minor"].(string), r["open_minor"].(string)}; got != sums {
			t.Errorf("%s: amount, applied and open %v, want %v", id, got, sums)
		}
	}

	const reviewed = apiRoot + "/stl/payment_plan_reviews"
	of := func(r row) string { return accounts + "/" + r["order_id"].(string) + "/payment_plan_reviews" }
	l.prove(t, provedList{route: reviewed, rows: "payment_plan_reviews", at: "opened_at", command: "stl/payment_plan_review.list", get: of,
		id: func(r row) string { return r["order_id"].(string) + "@" + r["status"].(string) },
		filters: map[string]func(row) bool{
			"status=open":       is("status", "open"),
			"status=settled":    is("status", "settled"),
			"status=superseded": is("status", "superseded"),
			"order_id=order.d":  is("order_id", "order.d"),
		}})
	_, page = l.reader.do(http.MethodGet, reviewed, nil)
	if n := len(page["payment_plan_reviews"].([]any)); n != 3 {
		t.Fatalf("%d reviews, want 3", n)
	}
	for _, v := range page["payment_plan_reviews"].([]any) {
		r := v.(row)
		_, account := l.reader.do(http.MethodGet, accounts+"/"+r["order_id"].(string), nil)
		_, all := l.reader.do(http.MethodGet, of(r), nil)
		i := slices.IndexFunc(all["reviews"].([]any), func(x any) bool { return x.(row)["order_revision"] == r["order_revision"] })
		if i < 0 {
			t.Fatalf("%v is no review of its account: %v", r, all)
		}
		one := all["reviews"].([]any)[i].(row)
		items, _ := one["items"].([]any)
		if r["account_version"] != all["account_version"] || r["currency"] != all["currency"] || r["party_id"] != account["party_id"] ||
			r["item_count"] != float64(len(items)) {
			t.Errorf("listed %v, its account %v and reviews %v", r, account, all)
		}
		for _, member := range []string{"from_revision", "responsible_role", "status", "version", "opened_by", "opened_at", "settled_by", "settled_at",
			"superseded_by", "superseded_at"} {
			// The read of one account writes an actor who does not exist as {}, the list leaves it out.
			if nobody, ok := one[member].(row); r[member] == nil && ok && len(nobody) == 0 {
				continue
			}
			if !reflect.DeepEqual(r[member], one[member]) {
				t.Errorf("%s revision %v: listed %s %v, read with its account %v", r["order_id"], r["order_revision"], member, r[member], one[member])
			}
		}
	}
}

// every returns all rows of the list at path, as c is answered it.
func every(c *client, path, rows string) []row {
	c.t.Helper()
	status, body := c.do(http.MethodGet, path+"limit=200", nil)
	if status != http.StatusOK || body["next"] != nil {
		c.t.Fatalf("GET %s: %d %v", path, status, body["next"])
	}
	list, _ := body[rows].([]any)
	out := make([]row, len(list))
	for i, r := range list {
		out[i] = r.(row)
	}
	return out
}

// readOne returns the object at path, as c is answered it.
func readOne(c *client, path string) row {
	c.t.Helper()
	status, body := c.do(http.MethodGet, path, nil)
	if status != http.StatusOK {
		c.t.Fatalf("GET %s: %d %v", path, status, body)
	}
	return body
}

// agingSide is one of the two agings and the reads by ID its sums are compared with.
type agingSide struct {
	route, command string
	statements     string // the kind of its statements
	balances       string // the path of the balance of one
	fund           string // the kind of its fund records
	credits        bool   // whether credit notes stand beside it
}

var (
	receivableSide = agingSide{apiRoot + "/stl/receivable_aging", "stl/receivable.aging", "sales", apiRoot + "/stl/receivables/", "receipt", true}
	payableSide    = agingSide{apiRoot + "/stl/payable_aging", "stl/payable.aging", "purchase", apiRoot + "/stl/payables/", "payment", false}
)

// agedByID is what the aging view should say by currency and counterparty: the sums of what c reads one document at a
// time now — the open amount of each installment of a statement, in the class its due date and the day of the view make,
// both dates of the calendar of the view; what each fund record still has available; and what rests of each confirmed
// credit note of a statement that stands. The list of balances with open=true holds exactly the statements open by ID.
func (side agingSide) agedByID(c *client, view row) []any {
	c.t.Helper()
	zone, err := time.LoadLocation(view["time_zone"].(string))
	if err != nil {
		c.t.Fatal(err)
	}
	date := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			c.t.Fatal(err)
		}
		return d
	}
	day := date(view["as_of_date"].(string))
	members := []string{"open_minor", "not_due_minor", "days_1_30_minor", "days_31_60_minor", "days_61_90_minor", "days_over_90_minor", "unapplied_minor"}
	if side.credits {
		members = append(members, "unapplied_credit_minor")
	}
	sums := map[string]map[string]map[string]*big.Int{}
	add := func(currency, party, minor string, to ...string) {
		n, ok := new(big.Int).SetString(minor, 10)
		if !ok {
			c.t.Fatalf("minor units %q", minor)
		}
		if n.Sign() == 0 {
			return
		}
		for _, who := range []string{"", party} {
			if sums[currency] == nil {
				sums[currency] = map[string]map[string]*big.Int{}
			}
			if sums[currency][who] == nil {
				sums[currency][who] = map[string]*big.Int{}
				for _, m := range members {
					sums[currency][who][m] = new(big.Int)
				}
			}
			for _, m := range to {
				sums[currency][who][m].Add(sums[currency][who][m], n)
			}
		}
	}
	unpaid := map[string][]string{}
	for _, s := range every(c, apiRoot+"/stl/settlement_statements?kind="+side.statements+"&", "statements") {
		b := readOne(c, side.balances+s["statement_id"].(string))
		open := new(big.Int)
		for _, v := range b["installments"].([]any) {
			i := v.(row)
			due, err := time.Parse(time.RFC3339, i["due_at"].(string))
			if err != nil {
				c.t.Fatal(err)
			}
			class := "days_over_90_minor"
			switch past := day.Sub(date(due.In(zone).Format(time.DateOnly))) / (24 * time.Hour); {
			case past <= 0:
				class = "not_due_minor"
			case past <= 30:
				class = "days_1_30_minor"
			case past <= 60:
				class = "days_31_60_minor"
			case past <= 90:
				class = "days_61_90_minor"
			}
			add(b["currency"].(string), b["counterparty_id"].(string), i["open_minor"].(string), "open_minor", class)
			n, _ := new(big.Int).SetString(i["open_minor"].(string), 10)
			open.Add(open, n)
		}
		if b["open_minor"] != open.String() {
			c.t.Fatalf("the installments of %s are open %s: %v", s["statement_id"], open, b)
		}
		ids := unpaid[b["currency"].(string)]
		if open.Sign() > 0 {
			ids = append(ids, s["statement_id"].(string))
		}
		unpaid[b["currency"].(string)] = ids
	}
	balances := strings.TrimSuffix(side.balances, "/")
	_, member, _ := strings.Cut(balances, "/stl/")
	for currency, ids := range unpaid {
		var listed []string
		for _, b := range every(c, balances+"?open=true&currency="+currency+"&", member) {
			listed = append(listed, b["statement_id"].(string))
		}
		if !slices.Equal(listed, ids) {
			c.t.Errorf("%s?open=true&currency=%s lists %v, by ID something is unpaid on %v", balances, currency, listed, ids)
		}
	}
	for _, f := range every(c, apiRoot+"/stl/fund_records?kind="+side.fund+"&", "fund_records") {
		if r := readOne(c, apiRoot+"/stl/fund_records/"+f["fund_record_id"].(string)); r["status"] != "reversed" {
			add(r["currency"].(string), r["counterparty_id"].(string), r["available_minor"].(string), "unapplied_minor")
		}
	}
	if side.credits {
		for _, n := range every(c, apiRoot+"/stl/credit_notes?status=confirmed&", "credit_notes") {
			if r := readOne(c, apiRoot+"/stl/credit_notes/"+n["credit_note_id"].(string)); r["statement_status"] == "confirmed" {
				add(r["currency"].(string), r["counterparty_id"].(string), r["rest_minor"].(string), "unapplied_credit_minor")
			}
		}
	}
	amounts := func(of map[string]*big.Int) row {
		out := row{}
		for m, n := range of {
			out[m] = n.String()
		}
		return out
	}
	var out []any
	for _, currency := range slices.Sorted(maps.Keys(sums)) {
		r := amounts(sums[currency][""])
		r["currency"], r["minor_units"] = currency, float64(map[string]int{"USD": 2, "CNY": 2, "JPY": 0}[currency])
		var parties []any
		for _, party := range slices.Sorted(maps.Keys(sums[currency])) {
			if party != "" {
				p := amounts(sums[currency][party])
				p["counterparty_id"] = party
				parties = append(parties, p)
			}
		}
		r["counterparties"] = parties
		out = append(out, r)
	}
	return out
}

// check fails t unless c's aging with query says what c reads by ID now, and returns it.
func (side agingSide) check(t *testing.T, who string, c *client, query string) row {
	t.Helper()
	view := readOne(c, side.route+query)
	got, _ := view["currencies"].([]any)
	if want := side.agedByID(c, view); !reflect.DeepEqual(got, want) {
		t.Errorf("%s%s for %s:\n%v\nthe reads by ID add up to\n%v", side.route, query, who, got, want)
	}
	return view
}

// of returns the part of currency and party (none: the whole currency) of an aging view.
func agedOf(view row, currency, party string) row {
	list, _ := view["currencies"].([]any)
	for _, v := range list {
		c := v.(row)
		if c["currency"] != currency {
			continue
		}
		if party == "" {
			return c
		}
		parties, _ := c["counterparties"].([]any)
		for _, p := range parties {
			if p.(row)["counterparty_id"] == party {
				return p.(row)
			}
		}
	}
	return nil
}

// stl/receivable_aging and stl/payable_aging, compared with the sums of the reads by ID each caller is answered.
//
// The receivables: customer.1 owes USD 600.00 due today (400.00 of 1,000.00 received), USD 450.00 due yesterday (a
// credit note of 120.00 took off 50.00, the rest is unapplied), USD 200.00 45 days past due (of 300.00, a CNY receipt
// paid 100.00 at the settlement rate) and an opening balance of USD 7,000.00, 4,000.00 of it 120 days past due;
// customer.2 USD 200.00 70 days past due and 100.00 a prepayment covers, CNY 8,000.00 not due and JPY 12,345 100 days
// past due; a statement of USD 700.00 was reversed. The payables: an opening balance and a purchase statement in CNY,
// adjusted and paid in part; another reversed. Funds: partly applied, drawn by a refund, short and resolved, reversed,
// non-goods money. Half of it happens after a first reading: asked for at the instant of that reading, the aging says
// what it said then; asked for in 60 days, it ages what stands now.
func TestAgingAddsUpToTheReadsByID(t *testing.T) {
	w := newR8World(t)
	now := time.Now().UTC()
	win := newWindow()
	w.company(w.editor, w.reviewer, win)
	jpy := w.configure(w.editor, w.reviewer, polapi.KindCurrency, "JPY", 0, win.from, time.Time{}, currencyData("JPY", 0, "JPY"), true)
	w.must2(w.c.PTY.SaveParty(w.editor, ptyapi.SaveParty{IdempotencyKey: w.key(), PartyID: "supplier.1", Name: "supplier.1", Roles: []string{ptyapi.RoleSupplier}}))
	w.must2(w.c.PTY.ConfirmParty(w.editor, ptyapi.ConfirmParty{IdempotencyKey: w.key(), PartyID: "supplier.1", ExpectedVersion: 1,
		EvidenceIDs: []string{"evidence"}}))
	olive, tess, wes := finance(w.world, "olive", "east"), finance(w.world, "tess", "east"), finance(w.world, "wes", "west")

	owes := func(by context.Context, id, customer string, currency polapi.ConfigRef, minor string, pastDue int) stl.Order {
		t.Helper()
		o := w.ordered("order."+id, 1, customer, currency, stl.OrderStage{StageID: "P1", Trigger: "after_shipment", Days: 30, Percent: "100",
			AmountMinor: minor})
		w.must2(w.stl.OpenOrderAccount(by, w.openCmd(o)))
		w.ful.shipped(o, "shipment."+id, "100", minor, now.AddDate(0, 0, -30-pastDue))
		w.ful.mu.Lock()
		line := w.ful.lines[stlapi.SettlementSourceRef{ShipmentID: "shipment." + id, LineID: "S1"}]
		line.Line.Currency, line.Line.BasisNet = currency.ConfigID, minor
		w.ful.lines[stlapi.SettlementSourceRef{ShipmentID: "shipment." + id, LineID: "S1"}] = line
		w.ful.mu.Unlock()
		w.must2(w.stl.ConfirmSettlement(by, salesCmd(w.key(), "st."+id, "shipment."+id)))
		return o
	}
	money := func(by context.Context, id, kind, party, source string, currency, account polapi.ConfigRef, received, remitted string) {
		t.Helper()
		w.must2(w.stl.RecordFund(by, stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: id, FundKind: kind, CounterpartyID: party,
			SourceFundRecordID: source, Currency: stlRef(currency), BankAccount: stlRef(account), ReceivedAmount: received, RemittedAmount: remitted,
			ValueDate: kernel.FormatTimestamp(now), BankReference: "ref." + id, EvidenceIDs: []string{w.advice}}))
	}
	apply := func(by context.Context, id, fund, note, kind, statement, amount string, rate *polapi.ConfigRef) {
		t.Helper()
		cmd := stlapi.Apply{IdempotencyKey: w.key(), ApplicationID: id, FundRecordID: fund, CreditNoteID: note, Target: toStatement(kind, statement, ""), Amount: amount}
		if rate != nil {
			r := stlRef(*rate)
			cmd.FXRate = &r
		}
		w.must2(w.stl.Apply(by, cmd))
	}
	opening := func(by context.Context, id, kind, party string, currency polapi.ConfigRef, amount string, due ...any) {
		t.Helper()
		c := stlapi.RecordOpening{IdempotencyKey: w.key(), OpeningID: id, OpeningKind: kind, CutoffAt: kernel.FormatTimestamp(now.AddDate(0, 0, -12)),
			Source:         stlapi.OpeningSource{Document: "LEGACY-" + id, IssuedAt: kernel.FormatTimestamp(now.AddDate(0, 0, -150)), Amount: "10000.00"},
			CounterpartyID: party, Currency: stlRef(currency), Amount: amount, EvidenceIDs: []string{w.advice}}
		for i := 0; i < len(due); i += 2 {
			c.Installments = append(c.Installments, stlapi.OpeningInstallment{Amount: due[i].(string),
				DueAt: kernel.FormatTimestamp(now.AddDate(0, 0, due[i+1].(int)))})
		}
		w.must2(w.stl.RecordOpening(by, c))
	}
	bought := func(by context.Context, id, minor string) {
		t.Helper()
		o := w.ordered("order."+id, 1, "customer.1", w.usd, payStage("P1", "order_confirmed", "1000000"))
		w.pur.bought(o, "commitment."+id, "supplier.sa", "delivery."+id, "100", minor)
		w.must2(w.stl.ConfirmSettlement(by, stlapi.ConfirmSettlement{IdempotencyKey: w.key(), StatementID: "st." + id, StatementKind: stlapi.StatementPurchase,
			Sources: []stlapi.SettlementSourceRef{{DeliveryID: "delivery." + id, LineID: "L1", Version: 1}}}))
	}

	owes(olive, "today", "customer.1", w.usd, "100000", 0)
	owes(tess, "yesterday", "customer.1", w.usd, "50000", 1)
	owes(wes, "late", "customer.1", w.usd, "30000", 45)
	owes(wes, "later", "customer.2", w.usd, "20000", 70)
	owes(tess, "wrong", "customer.2", w.usd, "70000", 1)
	owes(tess, "yen", "customer.2", jpy, "12345", 100)
	opening(tess, "ob.receivable", stlapi.OpeningReceivable, "customer.1", w.usd, "7000.00", "4000.00", -120, "3000.00", 10)
	money(tess, "fund.part", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "1500.00", "")
	money(olive, "fund.pre", stlapi.FundReceipt, "customer.2", "", w.usd, w.bankUSD, "300.00", "")
	money(wes, "fund.short", stlapi.FundReceipt, "customer.2", "", w.usd, w.bankUSD, "95.00", "100.00")
	money(wes, "fund.void", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "77.00", "")
	money(olive, "fund.rebate", stlapi.FundNonGoods, "customer.1", "", w.usd, w.bankUSD, "33.00", "")
	money(wes, "fund.yuan", stlapi.FundReceipt, "customer.1", "", w.cny, w.bankCNY, "1400.00", "")
	apply(wes, "app.mistake", "fund.part", "", stlapi.TargetReceivable, "st.late", "10.00", nil)
	w.must2(w.requestCredit(tess, "cn.1", "st.yesterday", "order.yesterday", "price_allowance", "120.00"))
	prepaid := w.ordered("order.pre", 1, "customer.2", w.usd, payStage("P1", "order_confirmed", "10000"))
	w.must2(w.stl.OpenOrderAccount(olive, w.openCmd(prepaid)))
	w.must2(w.stl.Apply(olive, w.applyCmd("app.pre", "fund.pre", "order.pre", "P1", "100.00")))
	opening(wes, "ob.payable", stlapi.OpeningPayable, "supplier.1", w.cny, "1800.00", "1000.00", -5, "800.00", 20)
	bought(olive, "bought", "400000")
	bought(tess, "returned", "90000")
	money(tess, "pay.1", stlapi.FundPayment, "supplier.sa", "", w.cny, w.bankPay, "1500.00", "")
	money(olive, "pay.2", stlapi.FundPayment, "forwarder.1", "", w.cny, w.bankPay, "650.00", "")
	apply(tess, "app.bought", "pay.1", "", stlapi.TargetPayable, "st.bought", "1000.00", nil)

	l := newListProof(t, w.world, "east", "olive", "tess", stlapi.PermissionRead, stlapi.PermissionAudit)
	sides := []agingSide{receivableSide, payableSide}
	var then []row
	for _, side := range sides {
		then = append(then, side.check(t, "the reader at first", l.reader, ""))
	}

	// What happens after the first reading. The grants of olive and tess are narrow now: wes and new people act.
	kate, liam := finance(w.world, "kate", "east"), finance(w.world, "liam", "west")
	owes(kate, "yuan", "customer.2", w.cny, "888888", -5)
	money(kate, "fund.new", stlapi.FundReceipt, "customer.2", "", w.cny, w.bankCNY, "1000.00", "")
	apply(kate, "app.new", "fund.new", "", stlapi.TargetReceivable, "st.yuan", "888.88", nil)
	apply(kate, "app.today", "fund.part", "", stlapi.TargetReceivable, "st.today", "400.00", nil)
	apply(kate, "app.late", "fund.yuan", "", stlapi.TargetReceivable, "st.late", "700.00", &w.preRate)
	w.must2(w.stl.Unapply(kate, stlapi.Unapply{IdempotencyKey: w.key(), ApplicationID: "app.mistake", ExpectedVersion: 1, Reason: "核销到错误的应收"}))
	w.must2(w.decideCredit(liam, "cn.1", 1, "confirm"))
	apply(kate, "app.credit", "", "cn.1", stlapi.TargetReceivable, "st.yesterday", "50.00", nil)
	w.must2(w.reverse(liam, "st.wrong", 1))
	w.must2(w.reverse(liam, "st.returned", 1))
	w.must2(w.stl.ReverseFund(liam, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund.void", ExpectedVersion: 1, Reason: "银行退回"}))
	w.must2(w.resolve(liam, "fund.short", 1, "5.00"))
	money(kate, "fund.refund", stlapi.FundRefund, "", "fund.part", w.usd, w.bankUSD, "50.00", "")
	w.convert("fund.sold", "fund.part", "100.00", "7.0", "700.00") // the bank's exchange takes nothing off what is available
	w.ful.shipped(prepaid, "shipment.pre", "100", "20000", now.AddDate(0, 0, -2))
	w.must2(w.stl.ConfirmSettlement(kate, salesCmd(w.key(), "st.pre", "shipment.pre")))
	w.invoices.set(stl.PurchaseInvoice{PurchaseInvoiceID: "inv.blue", Status: "verified", Colour: "blue", Number: "SYN0001", SupplierPartyID: "supplier.sa",
		CurrencyCode: "CNY", Matches: []stl.PurchaseInvoiceMatch{{LineNo: 1, CommitmentID: "commitment.bought", OrderLineID: "L1"}}, Reversal: "partial",
		ReversedBy: []string{"inv.red"}}, stl.PurchaseInvoice{PurchaseInvoiceID: "inv.red", Status: "verified", Colour: "red", Number: "SYN0002",
		SupplierPartyID: "supplier.sa", CurrencyCode: "CNY", RedOf: "inv.blue"})
	w.must2(w.withCNX.RequestPayableAdjustment(kate, stlapi.RequestPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: "adj.1", StatementID: "st.bought",
		AdjustmentKind: stlapi.AdjustmentPriceAllowance, Amount: "200.00", PurchaseInvoiceID: "inv.red", Basis: "工厂价格折让（合成）", EvidenceIDs: []string{w.bill}}))
	w.must2(w.withCNX.ConfirmPayableAdjustment(liam, stlapi.ConfirmPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: "adj.1", ExpectedVersion: 1,
		Decision: stlapi.DecisionConfirm, Reason: "红票核对一致"}))

	for i, side := range sides {
		view := side.check(t, "the reader", l.reader, "")
		if reflect.DeepEqual(view["currencies"], then[i]["currencies"]) {
			t.Fatalf("%s: nothing happened", side.route)
		}
		if again := readOne(l.reader, side.route+"?as_of="+then[i]["as_of"].(string)); !reflect.DeepEqual(again, then[i]) {
			t.Errorf("%s as of %s:\n%v\nit said then\n%v", side.route, then[i]["as_of"], again, then[i])
		}
		ahead := side.check(t, "the reader in 60 days", l.reader, "?as_of="+kernel.FormatTimestamp(now.AddDate(0, 0, 60)))
		if reflect.DeepEqual(ahead["currencies"], view["currencies"]) {
			t.Errorf("%s: 60 days make nobody later", side.route)
		}
		for name, c := range l.others {
			if strings.HasPrefix(name, "another") {
				status, body := c.do(http.MethodGet, side.route, nil)
				if status != http.StatusUnprocessableEntity || body["code"] != kernel.CodeReferenceInvalid || refusedMember(body) != "/" {
					t.Errorf("%s in a company without a profile, for %s: %d %v", side.route, name, status, body)
				}
				continue
			}
			side.check(t, name, c, "")
		}
	}
	for _, x := range []struct {
		side            agingSide
		currency, party string
		open, unapplied string
		credit          any
	}{
		{receivableSide, "USD", "customer.1", "825000", "105000", "7000"}, // 600 + 450 + 200 + 7,000; 1,500 − 400 − 50 = 1,050
		{receivableSide, "USD", "customer.2", "30000", "30000", "0"},      // 200 + 200 − 100; 300 − 100 + 100
		{receivableSide, "CNY", "customer.1", "0", "70000", "0"},          // 1,400 − 700
		{receivableSide, "CNY", "customer.2", "800000", "11112", "0"},
		{receivableSide, "JPY", "customer.2", "12345", "0", "0"},
		{payableSide, "CNY", "supplier.1", "180000", "0", nil},
		{payableSide, "CNY", "supplier.sa", "280000", "50000", nil}, // 4,000 − 1,000 − 200; 1,500 − 1,000
		{payableSide, "CNY", "forwarder.1", "0", "65000", nil},
	} {
		if r := agedOf(readOne(l.reader, x.side.route), x.currency, x.party); r["open_minor"] != x.open || r["unapplied_minor"] != x.unapplied ||
			r["unapplied_credit_minor"] != x.credit {
			t.Errorf("%s: %s of %s is %v, want open %s, unapplied %s and credit %v", x.side.route, x.currency, x.party, r, x.open, x.unapplied, x.credit)
		}
	}
	whole := readOne(l.reader, receivableSide.route)
	for _, class := range []string{"not_due_minor", "days_1_30_minor", "days_31_60_minor", "days_61_90_minor", "days_over_90_minor"} {
		if agedOf(whole, "USD", "")[class] == "0" {
			t.Errorf("nothing of the story is %s", class)
		}
	}
	for _, name := range []string{"own", "team"} {
		if v := readOne(l.others[name], receivableSide.route); v["currencies"] == nil || reflect.DeepEqual(v["currencies"], whole["currencies"]) {
			t.Errorf("%s sees all or nothing: %v", name, v)
		}
	}
	if v := readOne(l.others["no data"], receivableSide.route); v["currencies"] != nil {
		t.Errorf("who owns nothing sees %v", v)
	}
	narrow := readOne(l.reader, receivableSide.route+"?counterparty_id=customer.2")
	for _, v := range narrow["currencies"].([]any) {
		c := v.(row)
		if parties := c["counterparties"].([]any); len(parties) != 1 || !reflect.DeepEqual(parties[0], agedOf(whole, c["currency"].(string), "customer.2")) {
			t.Errorf("customer.2 alone: %v", c)
		}
	}
	if len(narrow["currencies"].([]any)) != 3 {
		t.Errorf("customer.2 alone: %v", narrow)
	}

	// Company.B has a calendar of its own, and nothing in it.
	editor, reviewer := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "editor.b"), Permissions: allPermissions,
		DataScope: "company"}), w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "reviewer.b"), Permissions: allPermissions,
		DataScope: "company"})
	w.source(editor, "evidence", "合成配置核实依据")
	w.currency(editor, reviewer, "CNY", win)
	w.configure(editor, reviewer, polapi.KindCompanyProfile, "company.B", 0, win.from, time.Time{}, companyData("CNY"), true)
	for _, side := range sides {
		if v := readOne(l.others["another company"], side.route); v["currencies"] != nil || v["time_zone"] != "Asia/Shanghai" {
			t.Errorf("%s of company.B: %v", side.route, v)
		}
		var unmet []string
		if !side.credits { // what credit notes still give is said of receivables only
			unmet = []string{"currencies[].unapplied_credit_minor", "currencies[].counterparties[].unapplied_credit_minor"}
		}
		l.unpaged(t, side.route, side.command, unmet, "", "?counterparty_id=customer.2", "?as_of="+kernel.FormatTimestamp(now))
	}
}

// marginMembers are the sums of a margin summary and where an order result states the figure each adds up.
var marginMembers = map[string]func(stlapi.ConfirmedResultView) string{
	"net_sales":      func(c stlapi.ConfirmedResultView) string { return c.NetSalesMinor },
	"credits":        func(c stlapi.ConfirmedResultView) string { return c.CreditsMinor },
	"purchase_cost":  func(c stlapi.ConfirmedResultView) string { return c.PurchaseCostMinor },
	"write_off_cost": func(c stlapi.ConfirmedResultView) string { return c.WriteOffCostMinor },
	"direct_charges": func(c stlapi.ConfirmedResultView) string { return c.DirectChargesMinor },
	"result":         func(c stlapi.ConfirmedResultView) string { return c.ResultMinor },
}

// marginsByID is what a margin summary should say: the confirmed figures of the last closing of each order whose result
// ctx reads by ID as settled and closed within the period, added up by currency and month of the closing in zone.
func marginsByID(t *testing.T, ctx context.Context, m *stl.Module, orders []string, zone *time.Location, within func(time.Time) bool) []stlapi.CurrencyMargin {
	t.Helper()
	type sums struct {
		orders int
		of     map[string]*big.Int
	}
	months := map[string]map[string]*sums{}
	for _, id := range orders {
		v, err := m.GetOrderResult(ctx, id)
		if code(err) == kernel.CodeNotFound {
			continue
		}
		rdMust(t, err)
		if v.Status != stlapi.ResultSettled {
			continue
		}
		last := slices.MaxFunc(v.Snapshots, func(a, b stlapi.SnapshotView) int { return a.Seq - b.Seq })
		if !within(last.ClosedAt) {
			continue
		}
		c := last.Figures.Currency
		for _, month := range []string{"", last.ClosedAt.In(zone).Format("2006-01")} {
			if months[c] == nil {
				months[c] = map[string]*sums{}
			}
			if months[c][month] == nil {
				months[c][month] = &sums{of: map[string]*big.Int{}}
			}
			months[c][month].orders++
			for name, figure := range marginMembers {
				n, _ := new(big.Int).SetString(figure(last.Figures.Confirmed), 10)
				if n == nil {
					n = new(big.Int) // a closing that states no written-off cost had none
				}
				if months[c][month].of[name] == nil {
					months[c][month].of[name] = new(big.Int)
				}
				months[c][month].of[name].Add(months[c][month].of[name], n)
			}
		}
	}
	amounts := func(s *sums) stlapi.MarginAmounts {
		out := stlapi.MarginAmounts{Orders: s.orders, NetSalesMinor: s.of["net_sales"].String(), CreditsMinor: s.of["credits"].String(),
			PurchaseCostMinor: s.of["purchase_cost"].String(), WriteOffCostMinor: s.of["write_off_cost"].String(),
			DirectChargesMinor: s.of["direct_charges"].String(), ResultMinor: s.of["result"].String()}
		if revenue := new(big.Int).Sub(s.of["net_sales"], s.of["credits"]); revenue.Sign() != 0 {
			margin := new(big.Rat).SetFrac(new(big.Int).Mul(s.of["result"], big.NewInt(100)), revenue)
			out.Margin = margin.FloatString(2) // rounds half away from zero, as HALF_UP does
		}
		return out
	}
	var out []stlapi.CurrencyMargin
	for _, c := range slices.Sorted(maps.Keys(months)) {
		x := stlapi.CurrencyMargin{Currency: c, MinorUnits: 2, MarginAmounts: amounts(months[c][""])}
		for _, month := range slices.Backward(slices.Sorted(maps.Keys(months[c]))) {
			if month != "" {
				x.Months = append(x.Months, stlapi.MonthMargin{Month: month, MarginAmounts: amounts(months[c][month])})
			}
		}
		out = append(out, x)
	}
	return out
}

// stl/margin_summary adds up what the settled orders of a period earned, compared with the results each caller reads by
// ID; order_result.list with figures states of each result what order_result.get derives now.
//
// The orders, all sold in USD: order.gain (analysed in CNY: 7,000.00 − 4,000.00) and order.west (customer.2; a credit
// note of 20.00 and a loss) closed this month; order.gone, cancelled, its goods written off and its freight paid; order.usd
// analysed and bought in USD; order.again closed, reopened and closed again 40 days later, when order.late was closed
// too; order.open reopened after its closing, and order.review only reviewed: both count nowhere.
func TestMarginSummaryAddsUpTheClosings(t *testing.T) {
	w := newR8World(t)
	win := newWindow()
	clerk := w.assign("sales.1", "sales_clerk")
	sold := func(id, customer string, analysis polapi.ConfigRef, rate, sale, cost string) {
		t.Helper()
		order := "order." + id
		o := w.activeOrder(order, customer, w.usd, payStage("P1", "after_shipment", sale))
		o.Analysis, o.NetMinor = &stl.OrderAnalysis{OrderCurrency: "USD", Currency: analysis.ConfigID, Rate: rate, CurrencyRevision: analysis.Revision}, sale
		w.orders.put(o)
		w.pur.bought(o, "commitment."+id, "supplier.sa", "delivery."+id, "100", cost)
		w.ful.shipped(o, "shipment."+id, "100", sale, time.Now().Add(-48*time.Hour))
		account := w.bankPay
		if analysis.ConfigID == "USD" { // bought in USD too
			account = w.bankUSD
			w.pur.mu.Lock()
			w.pur.commitments[order][0].Currency = "USD"
			ref := stlapi.SettlementSourceRef{DeliveryID: "delivery." + id, LineID: "L1", Version: 1}
			line := w.pur.lines[ref]
			line.Line.Currency = "USD"
			w.pur.lines[ref] = line
			w.pur.mu.Unlock()
		}
		w.settle("sales."+id, "shipment."+id)
		w.must2(w.stl.ConfirmSettlement(w.treasury, stlapi.ConfirmSettlement{IdempotencyKey: w.key(), StatementID: "purchase." + id,
			StatementKind: stlapi.StatementPurchase, Sources: []stlapi.SettlementSourceRef{{DeliveryID: "delivery." + id, LineID: "L1", Version: 1}}}))
		major := func(minor string) string { return minor[:len(minor)-2] + "." + minor[len(minor)-2:] }
		if id == "west" {
			w.must2(w.requestCredit(clerk, "cn.west", "sales.west", order, stlapi.CreditPriceAllowance, "20.00"))
			w.must2(w.decideCredit(w.manager, "cn.west", 1, stlapi.DecisionConfirm))
			w.must2(w.applyCredit("app.cn.west", "cn.west", "sales.west", "20.00"))
			n, _ := new(big.Int).SetString(sale, 10)
			sale = n.Sub(n, big.NewInt(2000)).String()
		}
		cmd := w.receiptCmd("in."+id, major(sale))
		cmd.CounterpartyID = customer
		w.must2(w.stl.RecordFund(w.treasury, cmd))
		w.must2(w.applyTo("app.in."+id, "in."+id, "sales."+id, "", major(sale)))
		w.must2(w.stl.RecordFund(w.treasury, stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: "out." + id, FundKind: stlapi.FundPayment,
			CounterpartyID: "supplier.sa", Currency: stlRef(map[bool]polapi.ConfigRef{true: w.usd, false: w.cny}[analysis.ConfigID == "USD"]),
			BankAccount: stlRef(account), ReceivedAmount: major(cost), ValueDate: kernel.FormatTimestamp(time.Now()), BankReference: "out." + id,
			EvidenceIDs: []string{w.advice}}))
		w.must2(w.stl.Apply(w.treasury, stlapi.Apply{IdempotencyKey: w.key(), ApplicationID: "app.out." + id, FundRecordID: "out." + id,
			Target: toStatement(stlapi.TargetPayable, "purchase."+id, ""), Amount: major(cost)}))
		w.ended(order, "order.close")
		w.must2(w.review(w.treasury, order, 0))
	}
	closed := func(id string, version int64) {
		t.Helper()
		w.must2(w.close(w.treasury, "order."+id, version))
	}
	reopened := func(id string) {
		t.Helper()
		w.must2(w.stl.ReopenOrderResult(w.treasury, stlapi.ReopenOrderResult{IdempotencyKey: w.key(), OrderID: "order." + id, ExpectedVersion: 2,
			Reason: "迟到的费用账单（合成）", EvidenceIDs: []string{w.advice}}))
	}
	sold("gain", "customer.1", w.cny, "7.0", "100000", "400000")
	sold("west", "customer.2", w.cny, "7.0", "50000", "390000")
	sold("usd", "customer.1", w.usd, "1", "80000", "50033")
	sold("again", "customer.1", w.cny, "7.0", "30000", "100000")
	sold("late", "customer.2", w.cny, "7.0", "60000", "111111")
	sold("open", "customer.1", w.cny, "7.0", "10000", "10000")
	sold("review", "customer.1", w.cny, "7.0", "20000", "10000")
	gone := w.activeOrder("order.gone", "customer.1", w.usd, payStage("P1", "order_confirmed", "100000"))
	gone.Analysis, gone.NetMinor = &stl.OrderAnalysis{OrderCurrency: "USD", Currency: "CNY", Rate: "7.0", CurrencyRevision: w.cny.Revision}, "100000"
	w.orders.put(gone)
	w.pur.bought(gone, "commitment.gone", "supplier.sa", "delivery.gone", "60", "240000")
	w.pur.mu.Lock()
	line := &w.pur.commitments["order.gone"][0]
	line.Status, line.NetMinor, line.PurchaseQuantity, line.VerifiedQuantity = "cancelled", "400000", "100", "60"
	line.Dispositions = []stl.OrderDisposition{{DispositionID: "disposition.1", Disposition: "write_off", Quantity: "60"}}
	w.pur.mu.Unlock()
	w.must2(w.stl.ConfirmSettlement(w.treasury, stlapi.ConfirmSettlement{IdempotencyKey: w.key(), StatementID: "purchase.gone",
		StatementKind: stlapi.StatementPurchase, Sources: []stlapi.SettlementSourceRef{{DeliveryID: "delivery.gone", LineID: "L1", Version: 1}}}))
	w.payment("out.gone", "supplier.sa", "2400.00")
	w.must2(w.stl.Apply(w.treasury, stlapi.Apply{IdempotencyKey: w.key(), ApplicationID: "app.out.gone", FundRecordID: "out.gone",
		Target: toStatement(stlapi.TargetPayable, "purchase.gone", ""), Amount: "2400.00"}))
	w.must2(w.record(w.officer, w.estimate("freight.gone", "OFFER-GONE", "650.00", orderTarget("order.gone"))))
	w.must2(w.confirmCharge(w.treasury, "freight.gone", 1))
	w.orders.mu.Lock()
	gone.Status, gone.Ended = "cancelled", "order.cancel"
	w.orders.orders["order.gone"] = gone
	w.orders.mu.Unlock()
	w.must2(w.review(w.treasury, "order.gone", 0))

	for _, id := range []string{"gain", "west", "usd", "gone", "again", "open"} {
		closed(id, 1)
	}
	reopened("open")
	reopened("again")
	middle := time.Now().Add(20 * 24 * time.Hour)
	w.stl.Clock = laterClock{40 * 24 * time.Hour}
	w.must2(w.review(w.treasury, "order.again", 3))
	closed("again", 4)
	closed("late", 1)
	w.stl.Clock = laterClock{}

	// TRD shows every order to treasury.1; to rr.east those of customer.1 but one; to rr.none nothing.
	orders := []string{"order.gain", "order.west", "order.usd", "order.gone", "order.again", "order.late", "order.open", "order.review"}
	sight := &rdSightOrders{inner: w.orders, tenant: w.tenant, all: map[string]bool{"treasury.1": true}, seen: map[string][]string{"order.gain": {"rr.east"},
		"order.usd": {"rr.east"}, "order.gone": {"rr.east"}, "order.open": {"rr.east"}, "order.review": {"rr.east"}}}
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	w.must(err)
	m, err := stl.New(db, stl.Upstream{Orders: sight, Configs: w.c.POL, Parties: w.c.PTY, Sources: w.c.EVD, Shipments: resultShipments{w.ful},
		Deliveries: w.pur, Numbers: w.c.POL})
	w.must(err)
	reader := func(company, id string, permissions ...string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: actorRef("human", id), Permissions: permissions, DataScope: "company"})
	}
	east, none, outside := reader("company.A", "rr.east", stlapi.PermissionRead), reader("company.A", "rr.none", stlapi.PermissionRead),
		reader("company.B", "rr.outside", stlapi.PermissionRead)
	if _, err = m.MarginSummary(w.treasury, stlapi.MarginSummaryQuery{}); code(err) != kernel.CodeReferenceInvalid || path(err) != "/" {
		t.Fatalf("without a company profile: %v", err)
	}
	w.company(w.editor, w.reviewer, win)
	zone, err := time.LoadLocation("Asia/Shanghai")
	w.must(err)
	cut := kernel.FormatTimestamp(middle)
	for _, c := range []struct {
		who    string
		ctx    context.Context
		q      stlapi.MarginSummaryQuery
		within func(time.Time) bool
		orders []string
		months int
	}{
		{"treasury", w.treasury, stlapi.MarginSummaryQuery{}, func(time.Time) bool { return true }, orders, 2},
		{"treasury, this month", w.treasury, stlapi.MarginSummaryQuery{Until: cut}, func(at time.Time) bool { return at.Before(middle) }, orders, 1},
		{"treasury, later", w.treasury, stlapi.MarginSummaryQuery{From: cut}, func(at time.Time) bool { return !at.Before(middle) }, orders, 1},
		{"treasury, customer.2", w.treasury, stlapi.MarginSummaryQuery{CustomerID: "customer.2"}, func(time.Time) bool { return true },
			[]string{"order.west", "order.late"}, 2},
		{"rr.east", east, stlapi.MarginSummaryQuery{}, func(time.Time) bool { return true }, orders, 1},
		{"rr.none", none, stlapi.MarginSummaryQuery{}, func(time.Time) bool { return true }, orders, 0},
	} {
		got, err := m.MarginSummary(c.ctx, c.q)
		w.must(err)
		want := marginsByID(t, c.ctx, m, c.orders, zone, c.within)
		if !reflect.DeepEqual(got.Currencies, want) || got.TimeZone != "Asia/Shanghai" || got.CheckedAt.IsZero() {
			t.Errorf("%s:\n%+v\nthe results by ID add up to\n%+v", c.who, got, want)
		}
		if c.months == 0 && len(got.Currencies) != 0 || c.months > 0 && len(got.Currencies[0].Months) != c.months {
			t.Errorf("%s: %+v", c.who, got)
		}
	}
	all, err := m.MarginSummary(w.treasury, stlapi.MarginSummaryQuery{})
	w.must(err)
	// CNY: 7,000 + 3,500 + 2,100 + 4,200 of sales; 140 of credits; 4,000 + 3,900 + 1,000 + 1,111.11 + 2,400 written off;
	// 650 of freight. USD: 800.00 − 500.33 = 299.67, 37.46 %.
	want := []stlapi.MarginAmounts{
		{Orders: 5, NetSalesMinor: "1680000", CreditsMinor: "14000", PurchaseCostMinor: "1241111", WriteOffCostMinor: "240000",
			DirectChargesMinor: "65000", ResultMinor: "359889", Margin: "21.60"},
		{Orders: 1, NetSalesMinor: "80000", CreditsMinor: "0", PurchaseCostMinor: "50033", WriteOffCostMinor: "0", DirectChargesMinor: "0",
			ResultMinor: "29967", Margin: "37.46"},
	}
	for i, c := range all.Currencies {
		if c.MarginAmounts != want[i] {
			t.Errorf("%s: %+v, want %+v", c.Currency, c.MarginAmounts, want[i])
		}
	}
	if _, err = m.MarginSummary(outside, stlapi.MarginSummaryQuery{}); code(err) != kernel.CodeReferenceInvalid {
		t.Errorf("company.B has no profile: %v", err)
	}
	if _, err = m.MarginSummary(reader("company.A", "rr.unread", stlapi.PermissionAudit), stlapi.MarginSummaryQuery{}); code(err) != kernel.CodePermissionDenied {
		t.Errorf("without stl.read: %v", err)
	}

	// The list with figures: what the read by ID derives now, or the code it refuses with.
	w.orders.mu.Lock()
	broken := w.orders.orders["order.review"]
	broken.Analysis = &stl.OrderAnalysis{OrderCurrency: "USD", Currency: "CNY", Rate: "7.0", CurrencyRevision: w.cny.Revision + 1} // POL has no such revision
	w.orders.orders["order.review"] = broken
	w.orders.mu.Unlock()
	page, err := m.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{Figures: true})
	w.must(err)
	refused := 0
	for _, r := range page.OrderResults {
		v, err := m.GetOrderResult(w.treasury, r.OrderID)
		if err != nil {
			refused++
			if r.Figures != nil || r.FiguresRefused != code(err) {
				t.Errorf("%s: listed %+v %q, read by ID %v", r.OrderID, r.Figures, r.FiguresRefused, err)
			}
			continue
		}
		figure := func(f stlapi.FigureView) stlapi.LiveFigure {
			return stlapi.LiveFigure{NetSalesMinor: f.NetSalesMinor, CreditsMinor: f.CreditsMinor, PurchaseCostMinor: f.PurchaseCostMinor,
				DirectChargesMinor: f.DirectChargesMinor, ResultMinor: f.ResultMinor, Margin: f.Margin, Gaps: f.Gaps}
		}
		live := &stlapi.LiveFigures{AsOf: v.Live.AsOf, Currency: v.Live.Currency, MinorUnits: v.Live.MinorUnits, Cancelled: v.Live.Cancelled,
			Forecast: figure(v.Live.Forecast), Executing: figure(v.Live.Executing), Confirmed: figure(v.Live.Confirmed.FigureView)}
		if r.Figures == nil || r.FiguresRefused != "" {
			t.Errorf("%s: %+v", r.OrderID, r)
			continue
		}
		if r.Figures.AsOf.IsZero() || r.Figures.AsOf.After(v.Live.AsOf) {
			t.Errorf("%s: figures of %s, read by ID later at %s", r.OrderID, r.Figures.AsOf, v.Live.AsOf)
		}
		live.AsOf = r.Figures.AsOf
		if !reflect.DeepEqual(r.Figures, live) {
			t.Errorf("%s: listed\n%+v\nread by ID\n%+v", r.OrderID, r.Figures, live)
		}
	}
	if len(page.OrderResults) != len(orders) || refused != 1 {
		t.Errorf("%d results listed, %d refused", len(page.OrderResults), refused)
	}
	if _, err = m.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{Figures: true, Limit: 51}); code(err) != kernel.CodeSchemaInvalid || path(err) != "/limit" {
		t.Errorf("51 results with figures: %v", err)
	}
	plain, err := m.ListOrderResults(w.treasury, stlapi.OrderResultListQuery{})
	w.must(err)
	for _, r := range plain.OrderResults {
		if r.Figures != nil || r.FiguresRefused != "" {
			t.Errorf("figures nobody asked for: %+v", r)
		}
	}
}

// order_results with figures and margin_summary on TRD's, PUR's and FUL's real records (BRC-001: 960.00 − 600.00 =
// 360.00 USD, 37.50 %), over HTTP: the figures are the live ones of the read by ID, before and after the closing; the
// summary counts the closing for the callers TRD shows the order.
func TestOrderResultFiguresAndMarginSummaryOverHTTP(t *testing.T) {
	w := newStatementWorld(t)
	order := w.order.ObjectID
	w.statementSettled()
	_, err := w.c.STL.ReviewOrderResult(w.treasury, stlapi.ReviewOrderResult{IdempotencyKey: w.key(), OrderID: order, Note: "复核履约、账款与费用"})
	w.must(err)
	_, err = w.c.TRD.CloseOrder(w.merch, trdapi.CloseOrder{IdempotencyKey: w.key(), OrderID: order, ExpectedVersion: w.orderVersion(order)})
	w.must(err)
	l := newListProof(t, w.world, "trade", "editor", "proof.mate", stlapi.PermissionRead, stlapi.PermissionAudit, "trd.read")
	const results, summary = apiRoot + "/stl/order_results", apiRoot + "/stl/margin_summary"
	live := func(when string) {
		t.Helper()
		r := oneOf(l.reader, results+"?figures=true", "order_results", is("order_id", order))
		one := readOne(l.reader, apiRoot+"/stl/orders/"+order+"/result")["live"].(row)
		figures := r["figures"].(row)
		for _, view := range []string{"forecast", "executing", "confirmed"} {
			for member, value := range figures[view].(row) {
				if !reflect.DeepEqual(value, one[view].(row)[member]) {
					t.Errorf("%s: %s %s is %v, read by ID %v", when, view, member, value, one[view].(row)[member])
				}
			}
		}
		if figures["currency"] != "USD" || figures["confirmed"].(row)["result_minor"] != "36000" || r["figures_refused"] != nil {
			t.Errorf("%s: %v", when, r)
		}
		if r := oneOf(l.reader, results, "order_results", is("order_id", order)); r["figures"] != nil {
			t.Errorf("figures nobody asked for: %v", r)
		}
	}
	live("reviewed")
	if v := readOne(l.reader, summary); v["currencies"] != nil {
		t.Fatalf("nothing is closed: %v", v)
	}
	_, err = w.c.STL.CloseOrderResult(w.treasury, stlapi.CloseOrderResult{IdempotencyKey: w.key(), OrderID: order, ExpectedVersion: 1, Reason: "成本结算完成"})
	w.must(err)
	live("settled")
	closing := oneOf(l.reader, results, "order_results", is("order_id", order))["last_closing"].(row)
	sees := 0
	for name, c := range l.others {
		status, _ := c.do(http.MethodGet, apiRoot+"/stl/orders/"+order+"/result", nil)
		if strings.HasPrefix(name, "another") {
			if status != http.StatusNotFound {
				t.Errorf("%s reads the result: %d", name, status)
			}
			if status, body := c.do(http.MethodGet, summary, nil); status != http.StatusUnprocessableEntity || body["code"] != kernel.CodeReferenceInvalid {
				t.Errorf("%s without a company profile: %d %v", name, status, body)
			}
			continue
		}
		v := readOne(c, summary)
		if shown := v["currencies"] != nil; shown != (status == http.StatusOK) {
			t.Errorf("%s reads the result by ID %d, and the summary says %v", name, status, v)
		} else if shown {
			sees++
		}
	}
	if sees == 0 || sees == len(l.others)-2 {
		t.Errorf("%d callers of company.A see the closing", sees)
	}
	v := readOne(l.reader, summary)
	c := v["currencies"].([]any)[0].(row)
	month := c["months"].([]any)[0].(row)
	at, err := time.Parse(time.RFC3339, closing["closed_at"].(string))
	w.must(err)
	zone, err := time.LoadLocation(v["time_zone"].(string))
	w.must(err)
	if len(v["currencies"].([]any)) != 1 || len(c["months"].([]any)) != 1 || c["currency"] != "USD" || c["minor_units"] != float64(2) ||
		c["orders"] != float64(1) || month["month"] != at.In(zone).Format("2006-01") {
		t.Errorf("summary %v", v)
	}
	for _, member := range []string{"net_sales_minor", "credits_minor", "purchase_cost_minor", "direct_charges_minor", "result_minor", "margin"} {
		if c[member] != closing[member] || month[member] != closing[member] {
			t.Errorf("%s: %v in the summary, %v in the closing", member, c[member], closing[member])
		}
	}
	until, from := "?until="+closing["closed_at"].(string), "?from="+closing["closed_at"].(string)
	if before, since := readOne(l.reader, summary+until), readOne(l.reader, summary+from); before["currencies"] != nil || since["currencies"] == nil {
		t.Errorf("until the closing %v, from it %v", before, since)
	}
	if v := readOne(l.reader, summary+"?customer_id=customer.2"); v["currencies"] != nil {
		t.Errorf("another customer's: %v", v)
	}
	l.unpaged(t, summary, "stl/order_result.summary", nil, "", "?customer_id=customer.1", from)
	if status, body := l.reader.do(http.MethodGet, results+"?figures=true&limit=51", nil); status != http.StatusUnprocessableEntity || refusedMember(body) != "/limit" {
		t.Errorf("51 results with figures: %d %v", status, body)
	}
}

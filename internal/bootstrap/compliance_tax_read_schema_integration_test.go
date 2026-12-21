//go:build integration

package bootstrap_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ctClient is a client of the composed platform's API for actorID of company in tenant.
func ctClient(t *testing.T, p *bootstrap.Platform, tenant, company, actorID string) *client {
	t.Helper()
	is := newIssuer(t)
	handler, err := p.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &client{t: t, base: srv.URL, token: is.token(tenant, company, actorID, "human")}
}

// ctPages reads the pages of route that ?limit=1 and its nexts give, each against the route's schema.
func ctPages(t *testing.T, p *schemaProbe, route string) {
	t.Helper()
	out := p.get(route, route+"?limit=1")
	next, _ := out["next"].(string)
	if next == "" {
		t.Errorf("GET %s?limit=1 has no next", route)
	}
	for n := 0; next != "" && n < 10; n++ {
		out = p.get(route, route+"?limit=1&after="+url.QueryEscape(next))
		next, _ = out["next"].(string)
	}
}

// The response schemas of the reads the pages 贸易合规, 出口许可 and 退税与进项发票 are built on (owner 2026-12-21,
// unit ui-reads-c) say what the handlers write: the workbench's types are generated from them. Over HTTP through the
// composed platform's API, every answer of the five list reads — whole, narrowed by every filter at once, empty and a
// page at a time — and of the reads by ID the pages open (a licence, a shipment's licence verdict, a purchase invoice,
// a tax refund case, an opening item, a regulation's and a programme list's clear conclusions, a party's screening and
// the screenings due) satisfies its schema: no member the schema does not name, none it requires absent, every value
// of the type it says. Every member each schema names is held by some answer, but those the fixtures are known not to
// reach, named below with the reason. A check the caller does not see is answered as a missing one, and so is every
// object of another company; a list narrowed to an object the caller does not see is the list narrowed to a missing
// one.
func TestComplianceAndTaxReadsAnswerWhatTheirSchemasSay(t *testing.T) {
	const api = "/api/brant/v1"
	at := func(t time.Time) string { return url.QueryEscape(kernel.FormatTimestamp(t)) }

	t.Run("compliance", func(t *testing.T) {
		w := newCheckListFixture(t)
		w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "pty.reader"},
			Permissions: []string{"pty.read"}, DataScope: authorization.DataScopeCompany})
		p := documentProbe(t, w.platform, w.tenant, "officer")
		page, err := w.cnx.ListChecks(w.compliance, cnxapi.CheckListQuery{})
		w.must(err)
		d := page.Checks[1] // d, reopened
		checks := api + "/cnx/trade_compliance_checks"
		ctPages(t, p, checks)
		readsAnswerBut(t, p, map[string][]string{
			checks: {checks, checks + "?status=pending&outcome=no_match&order_id=" + w.order["d"] + "&regulation_id=screening&list_code=" + cnProgrammeList +
				"&from=" + at(d.OpenedAt) + "&until=" + at(d.OpenedAt.Add(time.Second)) + "&q=quote", checks + "?status=blocked", checks + "?q=nothing"},
			api + "/cnx/regulations/{id}/trade_compliance": {api + "/cnx/regulations/screening/trade_compliance",
				api + "/cnx/regulations/screening/trade_compliance?revision=" + itoa(w.regulation.Revision),
				api + "/cnx/regulations/screening.none/trade_compliance"},
			api + "/cnx/programme_lists/{id}/trade_compliance": {api + "/cnx/programme_lists/" + cnProgrammeList + "/trade_compliance",
				api + "/cnx/programme_lists/" + cnProgrammeList + "/trade_compliance?version=v1",
				api + "/cnx/programme_lists/" + cnProgrammeList + "/trade_compliance?version=v2"},
		}, map[string][]string{
			// The check of an order's earlier revision: the fixture amends no order (cnx_order_change_integration_test.go does).
			checks: {"checks[].previous_check_id"},
		})
		e := scEntry(p.get(checks, checks+"?order_id="+w.order["d"]), "checks", 0)
		if e["status"] != cnxapi.StatusPending || e["reopenings"] != float64(1) || e["current_evaluation_id"] != nil || e["evaluation"] == nil ||
			e["last_reopening"] == nil {
			t.Errorf("the reopened check over HTTP: %v", e)
		}

		// The party screening reads, as a reader of PTY.
		pty := documentProbe(t, w.platform, w.tenant, "pty.reader")
		readsAnswerBut(t, pty, map[string][]string{
			api + "/pty/parties/{id}/screening": {api + "/pty/parties/customer.1/screening"},
			api + "/pty/screenings/due":         {api + "/pty/screenings/due", api + "/pty/screenings/due?at=" + at(time.Now().AddDate(1, 0, 0))},
		}, map[string][]string{
			// A screening that found a suspected match, decided by compliance, and the positive and negative lists:
			// pty_screening_integration_test.go reads them in process.
			api + "/pty/parties/{id}/screening": {"screenings[].decision*", "screenings[].hits*", "positive_entries*", "negative*",
				"screenings[].missing_lists"},
		})
		if out := pty.get(api+"/pty/screenings/due", api+"/pty/screenings/due?at="+at(time.Now().AddDate(1, 0, 0))); len(scList(out, "due")) == 0 ||
			out["at"] == nil {
			t.Errorf("the screenings due in a year: %v", out)
		}

		// A team's reader is answered a check of the other team as a missing one; the lists narrowed to it alike.
		east := documentProbe(t, w.platform, w.tenant, "reader.east")
		unseenAsMissing(t, east.client, [][2]string{
			{api + "/cnx/trade_compliance_checks/" + w.check["a"], api + "/cnx/trade_compliance_checks/tcc-none"},
			{checks + "?order_id=" + w.order["a"], checks + "?order_id=order.none"},
			{checks + "?q=" + w.check["c"], checks + "?q=tcc-none"},
		})
		if out := east.get(checks, checks); !slices.Equal(ctIDs(scList(out, "checks"), "check_id"), w.ids("d", "b")) {
			t.Errorf("the east team's reader lists %v", out)
		}
		// The checks of an order the reader does not see are an empty list, as the order's checks read answers them.
		if status, out := east.client.do("GET", api+"/cnx/orders/"+w.order["a"]+"/trade_compliance", nil); status != http.StatusOK ||
			len(scList(out, "checks")) != 0 {
			t.Errorf("the west team's order's checks for the east team's reader: %d %v", status, out)
		}
	})

	t.Run("licences", func(t *testing.T) {
		w := newLicenseListFixture(t)
		p := documentProbe(t, w.platform, w.tenant, "doc.2")
		licenses := api + "/cnx/export_licenses"
		ctPages(t, p, licenses)
		readsAnswerBut(t, p, map[string][]string{
			licenses: {licenses, licenses + "?state=valid&number=SYN-EL-LD&destination=DE&shipment_id=ship.L&from=" + at(w.now.Add(-time.Hour)) +
				"&until=" + at(w.now.Add(time.Hour)) + "&q=syn", licenses + "?state=expired", licenses + "?q=nothing"},
			licenses + "/{id}": {licenses + "/" + w.license["a"].LicenseID, licenses + "/" + w.license["b"].LicenseID,
				licenses + "/" + w.license["c"].LicenseID, licenses + "/" + w.license["d"].LicenseID},
			api + "/cnx/shipments/{id}/export_license": {api + "/cnx/shipments/ship.1/export_license", api + "/cnx/shipments/ship.L/export_license",
				api + "/cnx/shipments/ship.none/export_license"},
		}, map[string][]string{
			// A release on a declaration receipt CNX recorded (the fixture's receipts are stated by a person):
			// s5r_cnx_integration_test.go reads one in process.
			licenses + "/{id}": {"allocations[].releases[].receipt_id"},
		})
		a := p.get(licenses+"/{id}", licenses+"/"+w.license["a"].LicenseID)
		if u, _ := a["usage"].(map[string]any); u["allocated_quantity"] != "500" || u["available_value_minor"] != "500000" {
			t.Errorf("licence a over HTTP: %v", a)
		}
		entry := scEntry(p.get(licenses, licenses+"?number=SYN-EL-LA"), "licenses", 0)
		if c, _ := entry["currency"].(map[string]any); c["code"] != "USD" || c["minor_units"] != float64(2) || entry["usage"] == nil {
			t.Errorf("licence a's entry over HTTP: %v", entry)
		}
		outside := ctClient(t, w.platform, w.tenant, "company.B", "doc.b")
		if status, out := outside.do("GET", licenses, nil); status != http.StatusOK || len(out) != 1 || out["ok"] != true {
			t.Errorf("another company's list: %d %v", status, out)
		}
		unseenAsMissing(t, outside, [][2]string{
			{licenses + "/" + w.license["a"].LicenseID, licenses + "/elc-none"},
			{licenses + "?shipment_id=ship.1", licenses + "?shipment_id=ship.none"},
			{licenses + "?number=SYN-EL-LA", licenses + "?number=SYN-EL-NONE"},
		})
	})

	t.Run("tax", func(t *testing.T) {
		w := newTaxListFixture(t)
		p := documentProbe(t, w.platform, w.tenant, "tax.2")
		invoices, cases, openings := api+"/cnx/purchase_invoices", api+"/cnx/tax_refund_cases", api+"/cnx/tax_openings"
		reads := map[string][]string{
			invoices: {invoices, invoices + "?status=reversed&kind=special_vat&colour=blue&supplier_id=supplier.1&number=SYNL0003&commitment_id=commitment.1" +
				"&from=2026-11-10&until=2026-11-11&q=synl", invoices + "?status=imported", invoices + "?q=nothing"},
			cases: {cases, cases + "?status=approved&export_lot_id=lot.ta&order_id=order.1&tax_period=2026-11&from=" + at(w.exported["a"]) + "&until=" +
				at(w.exported["a"].Add(time.Second)) + "&q=ta", cases + "?status=planned", cases + "?q=nothing"},
			openings: {openings, openings + "?kind=refund_case&cutoff_at=" + at(w.cutoff) + "&case_id=" + w.cases["c"] +
				"&source_document=" + url.QueryEscape("TR-REG/0102") + "&q=case", openings + "?kind=invoice_balance", openings + "?q=nothing"},
		}
		for _, id := range w.invoices {
			reads[invoices+"/{id}"] = append(reads[invoices+"/{id}"], invoices+"/"+id)
		}
		for _, id := range w.cases {
			reads[cases+"/{id}"] = append(reads[cases+"/{id}"], cases+"/"+id)
		}
		for _, id := range w.openings {
			reads[openings+"/{id}"] = append(reads[openings+"/{id}"], openings+"/"+id)
		}
		for _, route := range []string{invoices, cases, openings} {
			ctPages(t, p, route)
		}
		readsAnswerBut(t, p, reads, map[string][]string{
			// A received stage (an STL fund record), a rolled back stage, a policy rebinding, a replaced allocation, an
			// export tax policy revision with an end (the fixture's are open-ended) and an expected case whose export date
			// no revision covers any more (POL's code in policy_at): TestCNAT10…, TestCNAT05…,
			// s5r_cnx_customs_tax_integration_test.go read them in process.
			cases + "/{id}": {"results[].fund_record_id", "results[].purchase_invoice_id", "rebindings*", "amounts.received_minor",
				"amounts.received_less_approved_minor", "allocations[].replaces", "allocations[].replaced_by", "policy.valid_until",
				"policy_at.code"},
			cases: {"tax_refund_cases[].amounts.received_minor"},
		})
		inv := scEntry(p.get(invoices, invoices+"?number=SYNL0005"), "purchase_invoices", 0)
		if inv["gross_total"] != "5650.00" || inv["currency_code"] != "CNY" || inv["minor_units"] != float64(2) || inv["verified"] != true {
			t.Errorf("an invoice entry over HTTP: %v", inv)
		}
		c := scEntry(p.get(cases, cases+"?status=approved"), "tax_refund_cases", 0)
		if a, _ := c["amounts"].(map[string]any); a["approved_minor"] != "45000" || a["offset_minor"] != "2000" || a["currency_code"] != "CNY" ||
			a["minor_units"] != float64(2) {
			t.Errorf("a case entry over HTTP: %v", c)
		}
		outside := ctClient(t, w.platform, w.tenant, "company.B", "tax.outside")
		for _, route := range []string{invoices, cases, openings} {
			if status, out := outside.do("GET", route, nil); status != http.StatusOK || len(out) != 1 || out["ok"] != true {
				t.Errorf("another company's %s: %d %v", route, status, out)
			}
		}
		unseenAsMissing(t, outside, [][2]string{
			{invoices + "/" + w.invoices["plain"], invoices + "/pin-none"},
			{cases + "/" + w.cases["a"], cases + "/trc-none"},
			{openings + "/op.bal", openings + "/op.none"},
			{invoices + "?number=SYNL0005", invoices + "?number=SYNL9999"},
			{cases + "?export_lot_id=lot.ta", cases + "?export_lot_id=lot.none"},
			{openings + "?source_document=" + url.QueryEscape("TR-REG/0101"), openings + "?source_document=" + url.QueryEscape("TR-REG/9999")},
		})
	})
}

// ctIDs is the member key of each entry of l.
func ctIDs(l []any, key string) []string {
	out := []string{}
	for _, e := range l {
		if m, ok := e.(map[string]any); ok {
			id, _ := m[key].(string)
			out = append(out, id)
		}
	}
	return out
}

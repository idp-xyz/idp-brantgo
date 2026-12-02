//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/transport/httpapi"
)

// The response schemas of the four reads of the numbering page (S7-11) say what the handlers write:
// the workbench's types are generated from them. Every answer here satisfies its schema, and every
// member a schema names is met in an answer, but the few that cannot occur and are named below. The
// states are those a page meets: a sequence in force that issued numbers, one with a check digit,
// one that is exhausted and never resets, a draft whose publication would be refused, a sequence
// whose numbers are partly another's, one of a document type that is not registered, and a next
// period that is already full. And the draft the catalogue states for a standard rule is sent to
// config.save_draft exactly as it was read.
func TestNumberingReadsAnswerWhatTheirSchemasSay(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	win := newWindow()
	w.currency(editor, reviewer, "CNY", win)
	w.company(editor, reviewer, win)
	quote := w.numberSequence(editor, reviewer, "quote.seq", polapi.NumberSequence{DocumentType: polapi.DocumentTypeQuote, Prefix: "QT-", Width: 5,
		Reset: polapi.ResetAnnual, TimeZone: "Asia/Shanghai"})
	checked := templateSequence(polapi.DocumentTypePackingList, "PL-{yyyy}{mm}{dd}-{seq:4}{check}", polapi.ResetDaily, "Europe/Berlin")
	checked.CheckAlgorithm = polapi.CheckLuhn
	packing := w.numberSequence(editor, reviewer, "packing.seq", checked)
	po := w.numberSequence(editor, reviewer, "po.seq", templateSequence(polapi.DocumentTypePurchaseOrder, "PO-{seq:4}", polapi.ResetNever, "UTC"))
	legacy := func(documentType string) string {
		return fmt.Sprintf(`{"document_type":"%s","prefix":"INV-","width":5,"reset":"annual","time_zone":"UTC"}`, documentType)
	}
	invoice := w.publishedBeforeTheRule("invoice.seq", legacy(polapi.DocumentTypeInvoice))
	w.publishedBeforeTheRule("proforma.seq", legacy(polapi.DocumentTypeProformaInvoice))
	w.publishedBeforeTheRule("memo.seq", `{"document_type":"memo","prefix":"MM-","width":5,"reset":"annual","time_zone":"UTC"}`)
	// A draft that can form the quote sequence's numbers.
	w.at(longAgo)
	colliding := templateSequence(polapi.DocumentTypeQuote, "QT-2026-{seq:5}", polapi.ResetNever, "UTC")
	_, err := w.saveConfig(editor, polapi.KindNumberSequence, "quote.fixed", 0, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &colliding})
	w.must(err)
	// Numbers, at the instant the API will read at.
	w.at(time.Now())
	for i := 1; i <= 2; i++ {
		_, err = w.issue(editor, quote, fmt.Sprintf("quote.%d:1", i))
		w.must(err)
		_, err = w.issue(reviewer, invoice, fmt.Sprintf("shipment.%d", i))
		w.must(err)
	}
	_, err = w.issue(editor, packing, "set.1")
	w.must(err)
	_, err = w.issue(editor, po, "commitment.1")
	w.must(err)
	w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 9999 WHERE document_type = 'purchase_order'`))
	// The packing lists' next day is full already.
	tomorrow := w.preview(editor, packing).NextPeriod.Period
	w.must(w.exec("company.A", fmt.Sprintf(`INSERT INTO brant_pol.number_counter (tenant_id, company_id, document_type, period, last_value, updated_at)
		VALUES ('%s', 'company.A', 'packing_list', '%s', 9999, now())`, w.tenant, tomorrow)))

	base, is := e2eListen(t, w.platform, false)
	p := newSchemaProbe(t, &client{t: t, base: base, token: is.token(w.tenant, "company.A", "editor", "human")})
	const api = "/api/brant/v1"

	// The catalogue.
	types := api + "/pol/document_types"
	scheme := p.get(types, types)
	if scheme["time_zone"] != "Asia/Shanghai" || len(brcList(scheme["document_types"])) != 26 {
		t.Fatalf("the catalogue: %v, %d types", scheme["time_zone"], len(brcList(scheme["document_types"])))
	}
	var standard map[string]any
	for _, d := range brcList(scheme["document_types"]) {
		if brcDig(d, "code") == polapi.DocumentTypeFundReceipt {
			standard = brcMap(brcDig(d, "standard_draft"))
		}
		if code := brcDig(d, "code"); (code == "quote" || code == "packing_list") && (brcDig(d, "standard_draft") != nil || len(brcList(brcDig(d, "sequences"))) == 0) {
			t.Errorf("%s has sequences: %v", code, d)
		}
	}
	if standard == nil || standard["id"] != "number.fund_receipt" || standard["kind"] != "number_sequence" || standard["expected_version"] != float64(0) ||
		brcDig(standard, "data", "template") != "RV-{yyyy}{mm}-{seq:5}" || brcDig(standard, "data", "time_zone") != "Asia/Shanghai" {
		t.Fatalf("the standard draft of fund_receipt: %v", standard)
	}
	if unmet := p.unmet(types); !slices.Equal(unmet, []string{"document_types[].standard_draft.data.check_algorithm", "document_types[].standard_draft.data.prefix"}) {
		t.Errorf("GET %s: its schema names %v, which no answer held (a standard is a template without a check digit)", types, unmet)
	}
	// Adopting the standard: the draft as it was read is the argument of config.save_draft.
	saved := p.client.command("pol", polapi.Contract, polapi.CommandSaveDraft, standard)
	if saved["status"] != polapi.StatusWorking || saved["row_version"] != float64(1) {
		t.Fatalf("config.save_draft of the standard draft: %v", saved)
	}
	for _, d := range brcList(p.get(types, types)["document_types"]) {
		if brcDig(d, "code") == polapi.DocumentTypeFundReceipt && (brcDig(d, "standard_draft") != nil || brcDig(d, "sequences", 0, "id") != "number.fund_receipt" ||
			brcDig(d, "sequences", 0, "working_revision") != float64(1) || brcDig(d, "sequences", 0, "in_force") != false) {
			t.Errorf("fund_receipt after its standard was saved: %v", d)
		}
	}

	// The preview, of every state.
	preview := api + "/pol/number_sequences/{id}/revisions/{revision}/preview"
	read := func(id string) map[string]any {
		return p.get(preview, api+"/pol/number_sequences/"+id+"/revisions/1/preview")
	}
	if out := read("quote.seq"); brcDig(out, "next", "value") != float64(3) || brcDig(out, "last_value") != float64(2) || out["status"] != "active" ||
		out["sequence_refusal"] != nil || brcDig(out, "sequence", "id") != "quote.seq" || out["template"] != "QT-{yyyy}-{seq:5}" || out["reset"] != "annual" {
		t.Errorf("the quote sequence: %v", out)
	}
	if out := read("packing.seq"); out["check_algorithm"] != "luhn" || brcDig(out, "next_period", "first_refusal", "code") != polapi.CodeSequenceExhausted ||
		brcDig(out, "next_period", "first") != nil || brcDig(out, "next_period", "period") != tomorrow {
		t.Errorf("the packing list sequence: %v", out)
	}
	if out := read("po.seq"); brcDig(out, "next_refusal", "code") != polapi.CodeSequenceExhausted || out["next"] != nil || out["next_period"] != nil ||
		out["period"] != nil || out["last_number"] != "PO-9999" {
		t.Errorf("the purchase order sequence: %v", out)
	}
	if out := read("quote.fixed"); out["status"] != "working" || brcDig(out, "sequence_refusal", "code") != polapi.CodeConfigNotActive ||
		brcDig(out, "publication_refusal", "code") != polapi.CodeBusinessKeyConflict || brcDig(out, "publication_refusal", "path") != "/args/data/document_type" ||
		brcDig(out, "rule_of_type", "id") != "quote.seq" || brcDig(out, "rule_of_type", "revision") != float64(1) ||
		brcDig(out, "collides_with", "id") != "quote.seq" || brcDig(out, "collides_with", "revision") != float64(1) {
		t.Errorf("the colliding draft: %v", out)
	}
	if out := read("proforma.seq"); brcDig(out, "next", "skipped_values") != float64(2) || brcDig(out, "next", "skipped_for", "id") != "invoice.seq" ||
		brcDig(out, "next", "skipped_for", "revision") != float64(1) || brcDig(out, "next", "skipped_for", "kind") != "number_sequence" {
		t.Errorf("the proforma sequence: %v", out)
	}
	if out := read("memo.seq"); brcDig(out, "sequence_refusal", "code") != kernel.CodeReferenceInvalid || brcDig(out, "sequence_refusal", "reason") == nil {
		t.Errorf("a sequence of an unregistered type: %v", out)
	}
	read("number.fund_receipt")
	// A first number of the next period that passes over another sequence's is the one state not
	// built here; its structure is that of next, which is met.
	if unmet := p.unmet(preview); !slices.Equal(unmet, []string{"next_period.first.skipped_for", "next_period.first.skipped_for.id",
		"next_period.first.skipped_for.kind", "next_period.first.skipped_for.revision"}) {
		t.Errorf("GET %s: its schema names %v, which no answer held", preview, unmet)
	}

	// The two lists: whole, narrowed, empty, and page by page.
	lists := map[string][]string{
		api + "/pol/number_counters": {"", "?document_type=quote", "?document_type=claim", "?limit=1"},
		api + "/pol/issued_numbers": {"", "?number=PO-0001", "?document_type=quote&business_ref=quote.1:1", "?document_type=invoice&period=" +
			time.Now().UTC().Format("2006") + "&sequence_id=invoice.seq", "?number=PO-0002", "?limit=1"},
	}
	for route, queries := range lists {
		for _, query := range queries {
			out := p.get(route, route+query)
			if query == "?limit=1" {
				next, _ := out["next"].(string)
				if next == "" {
					t.Errorf("GET %s%s has no next", route, query)
					continue
				}
				p.get(route, route+"?limit=1&after="+url.QueryEscape(next))
			}
		}
		if unmet := p.unmet(route); len(unmet) != 0 {
			t.Errorf("GET %s: its schema names %v, which no entry held", route, unmet)
		}
	}
	found := brcList(p.get(api+"/pol/issued_numbers", api+"/pol/issued_numbers?document_type=quote&business_ref=quote.1:1")["numbers"])
	if len(found) != 1 || brcDig(found[0], "business_ref") != "quote.1:1" || brcDig(found[0], "value") != float64(1) || brcDig(found[0], "issued_by", "id") != "editor" ||
		brcDig(found[0], "sequence", "id") != "quote.seq" || brcDig(found[0], "sequence", "kind") != "number_sequence" {
		t.Fatalf("a number by its business reference: %v", found)
	}

	// The read of a configuration (the second round): its 200 schema is true of what is written, for
	// a number sequence in every state here and for two other kinds; a revision's data is the
	// structure of its kind, the pol.<kind> component.
	raw, err := httpapi.OpenAPI()
	w.must(err)
	var doc struct {
		Components struct {
			Schemas map[string]map[string]any `json:"schemas"`
		} `json:"components"`
	}
	w.must(json.Unmarshal(raw, &doc))
	// History on a sequence that lived through every command: published by the reviewer, a second
	// revision saved and published by the editor's reviewer, retired, a draft discarded, valid until.
	admin := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "reviewer", "human"), n: 500}
	next := map[string]any{"kind": "number_sequence", "id": "quote.seq", "expected_version": 2, "valid_from": kernel.FormatTimestamp(longAgo),
		"valid_until": "2099-01-01T00:00:00.000000Z", "data": map[string]any{"document_type": "quote", "prefix": "QT-", "width": 5, "reset": "annual", "time_zone": "UTC"}}
	p.client.command("pol", polapi.Contract, polapi.CommandSaveDraft, next)
	admin.command("pol", polapi.Contract, polapi.CommandPublish, map[string]any{"kind": "number_sequence", "id": "quote.seq", "expected_version": 3, "revision": 2,
		"evidence_ids": []string{"evidence"}, "reason": "改时区"})
	admin.command("pol", polapi.Contract, polapi.CommandRetire, map[string]any{"kind": "number_sequence", "id": "quote.seq", "expected_version": 4, "reason": "停用"})
	next["expected_version"] = 5
	p.client.command("pol", polapi.Contract, polapi.CommandSaveDraft, next)
	admin.command("pol", polapi.Contract, polapi.CommandDiscardDraft, map[string]any{"kind": "number_sequence", "id": "quote.seq", "expected_version": 6, "reason": "不用了"})
	config := api + "/pol/configs/{kind}/{id}"
	for _, c := range []struct{ kind, id string }{{"number_sequence", "quote.seq"}, {"number_sequence", "packing.seq"}, {"number_sequence", "quote.fixed"},
		{"number_sequence", "invoice.seq"}, {"number_sequence", "number.fund_receipt"}, {"currency", "CNY"}, {"company_profile", "company.A"}} {
		out := p.get(config, api+"/pol/configs/"+c.kind+"/"+c.id)
		for _, r := range brcList(out["revisions"]) {
			for _, problem := range conform(doc.Components.Schemas["pol."+c.kind], brcDig(r, "data"), "data.", map[string]bool{}) {
				t.Errorf("GET %s/%s: the data of a revision is not the structure of its kind: %s", c.kind, c.id, problem)
			}
		}
	}
	if unmet := p.unmet(config); len(unmet) != 0 {
		t.Errorf("GET %s: its schema names %v, which no answer held", config, unmet)
	}
	seq := p.get(config, api+"/pol/configs/number_sequence/quote.seq")
	if brcDig(seq, "revisions", 1, "publish_reason") != "改时区" || brcDig(seq, "revisions", 1, "ended_by", "id") != "reviewer" ||
		brcDig(seq, "revisions", 1, "end_reason") != "停用" || brcDig(seq, "revisions", 2, "status") != "discarded" || brcDig(seq, "revisions", 2, "end_reason") != "不用了" ||
		brcDig(seq, "history", 3, "command") != "config.publish" || brcDig(seq, "history", 3, "revision") != float64(2) ||
		brcDig(seq, "history", 3, "actor", "id") != "reviewer" || brcDig(seq, "history", 3, "reason") != "改时区" || len(brcList(seq["history"])) != 7 {
		t.Errorf("the history of quote.seq over HTTP: %v", seq)
	}

	// What the routes refuse.
	for bad, want := range map[string]int{
		"/pol/document_types?kind=quote":                         http.StatusUnprocessableEntity,
		"/pol/number_sequences/quote.seq/revisions/0/preview":    http.StatusUnprocessableEntity,
		"/pol/number_sequences/quote.seq/revisions/1/preview?at": http.StatusUnprocessableEntity,
		"/pol/number_sequences/quote.seq/revisions/7/preview":    http.StatusNotFound,
		"/pol/number_sequences/none/revisions/1/preview":         http.StatusNotFound,
		"/pol/number_counters?document_type=Quote":               http.StatusUnprocessableEntity,
		"/pol/number_counters?period=2026":                       http.StatusUnprocessableEntity,
		"/pol/issued_numbers?business_ref=quote.1:1":             http.StatusUnprocessableEntity,
		"/pol/issued_numbers?number=qt-1":                        http.StatusUnprocessableEntity,
		"/pol/issued_numbers?limit=0":                            http.StatusUnprocessableEntity,
	} {
		if status, out := p.client.do("GET", api+bad, nil); status != want || out["ok"] != false {
			t.Errorf("GET %s: %d %v, want %d", bad, status, out, want)
		}
	}
}

// S7-11, on the composed process with OIDC access tokens and every actor holding its role template
// the way a tenant assigns it: a holder of each of the nine templates that run a command at which a
// document takes its number takes a number with number.issue; the six other jobs are refused
// (PERMISSION_DENIED) and take nothing; and so is the Q01 agent, whose template is what it was.
func TestTheJobsThatRunNumberedCommandsTakeANumber(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	seq := w.numberSequence(editor, reviewer, "claim.seq", templateSequence(polapi.DocumentTypeClaim, "CLM-{seq:6}", polapi.ResetNever, "UTC"))
	base, is := e2eListen(t, w.platform, false)
	issue := func(c *client, ref string) (int, map[string]any) {
		return c.try("pol", polapi.Contract, polapi.CommandIssueNumber, map[string]any{"business_ref": ref,
			"sequence": map[string]any{"kind": seq.Kind, "id": seq.ConfigID, "revision": seq.Revision}})
	}
	issuers := []string{"administrator", "credit_manager", "documentation", "merchandiser", "order_reviewer", "purchaser", "quality_inspector", "sales_clerk", "treasury"}
	var numbers []string
	for i, tpl := range authorization.Templates() {
		kind := kernel.ActorHuman
		if tpl.Code == "ai_q01_agent" {
			kind = kernel.ActorAI
		}
		id := "holder." + tpl.Code
		if _, err := w.platform.AssignRoles(context.Background(), w.scope("company.A"), kernel.ActorRef{Kind: kind, ID: id}, []string{tpl.Code},
			authorization.DataScopeOwn, ""); err != nil {
			t.Fatal(err)
		}
		status, out := issue(e2eWho(t, base, w.tenant, is, id, string(kind), 100*i), "claim."+tpl.Code)
		if slices.Contains(issuers, tpl.Code) {
			number, _ := out["object_id"].(string)
			if status != http.StatusOK || out["ok"] != true || out["status"] != polapi.StatusIssued || number == "" {
				t.Errorf("%s takes a number: %d %v", tpl.Code, status, out)
			}
			numbers = append(numbers, number)
			continue
		}
		if status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
			t.Errorf("%s takes a number: %d %v", tpl.Code, status, out)
		}
	}
	slices.Sort(numbers)
	want := []string{}
	for i := 1; i <= len(issuers); i++ {
		want = append(want, fmt.Sprintf("CLM-%06d", i))
	}
	if !slices.Equal(numbers, want) || w.count("company.A", "brant_pol.issued_number") != len(issuers) {
		t.Fatalf("numbers %v", numbers)
	}
}

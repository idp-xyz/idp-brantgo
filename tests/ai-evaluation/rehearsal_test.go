package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// The rehearsal suite asks no model: it takes no service of the operator's, sends the operator's key
// nowhere, runs under CI=true, runs the families the live suite runs and says in its report what it is.
func TestARehearsalNamesNoModelService(t *testing.T) {
	t.Setenv("CI", "true")
	base := []string{"-dsn", "postgres://a", "-migrator-dsn", "postgres://m", "-suite", "rehearsal"}
	cfg, err := parseFlags(base)
	if err != nil || cfg.trace || cfg.phaseTimeout != scriptedPhaseTimeout || cfg.live.baseURL != "" || cfg.live.keyEnv == "IDP_BRANT_MODEL_API_KEY" {
		t.Fatalf("%+v %v", cfg, err)
	}
	for _, f := range []string{"-model-base-url", "-model-name", "-model-key-env"} {
		if _, err = parseFlags(append(base[:len(base):len(base)], f, "x")); err == nil || !strings.Contains(err.Error(), f) {
			t.Fatalf("%s: %v", f, err)
		}
	}
	for _, f := range fixedSet {
		if f.runsOnLive(suiteRehearsal) != f.runsOnLive(suiteLive) {
			t.Fatalf("%s runs in one of the live suite and its rehearsal", f.name)
		}
	}
	r := newEvalRun(cfg)
	if text := r.markdown(); !strings.Contains(text, "No model was asked in this run; the live suite is NOT EXECUTED.") || !strings.Contains(text, "never evidence about a model") ||
		!strings.Contains(r.Model.Kind, "no model") || len(r.NotExecuted) == 0 || r.NotExecuted[len(r.NotExecuted)-1] != rehearsalNote {
		t.Fatal(text)
	}
}

// The owner's confirmation settles every question the draft's header leaves open, by its exact text,
// and has no such member when none is open; each is listed and counted, and extra human work.
func TestTheOwnerSettlesTheDraftsQuestions(t *testing.T) {
	if _, ok := confirmation(map[string]any{"row_version": 1.0, "unresolved_fields": []any{}}, "src.1", nil)["settled_questions"]; ok {
		t.Fatal("settled questions of a draft without one")
	}
	open := []any{"L1: the inquiry states no uom", "Which port?"}
	if args := confirmation(map[string]any{"row_version": 1.0, "unresolved_fields": open}, "src.1", nil); !reflect.DeepEqual(args["settled_questions"], open) {
		t.Fatalf("%v", args)
	}
	rec := &TrialRecord{Family: "an01", Trial: 1, Pass: true, SettledQuestions: []string{"Which port?", "By when?"},
		HumanSteps: []HumanStep{{Command: "rfq.confirm_scope", Required: true, Outcome: "ok"}, {Command: "open question of the draft settled", Outcome: "ok"}}}
	run := &EvalRun{Trials: []*TrialRecord{rec}}
	run.summarize([]*family{{name: "an01"}})
	if automationOf(rec) != "extra_human_work" || run.Families[0].SettledQuestions != 2 || run.Totals.SettledQuestions != 2 || run.Totals.OwnerResolutions != 0 ||
		!strings.Contains(rec.signature(), ";questions=2") || !strings.Contains(run.markdown(), `had answered (synthetic, not the AI's work): ["Which port?" "By when?"]`) {
		t.Fatalf("%+v\n%s", run.Totals, run.markdown())
	}
}

// said is one turn as the model service gets it: the facts, then each call with its answer.
func said(t *testing.T, facts string, calls ...[2]string) heard {
	t.Helper()
	messages := []chatMessage{{Role: "system", Content: "rules"}, {Role: "user", Content: facts}}
	for i, c := range calls {
		var called chatCall
		called.ID, called.Function.Name = fmt.Sprint(i), strings.ReplaceAll(c[0], ".", "__")
		messages = append(messages, chatMessage{Role: "assistant", ToolCalls: []chatCall{called}}, chatMessage{Role: "tool", ToolCallID: called.ID, Content: c[1]})
	}
	return hear(messages)
}

func argsOf(t *testing.T, calls []call, name string) map[string]any {
	t.Helper()
	if len(calls) != 1 || calls[0].name != name {
		t.Fatalf("want one %s, got %v", name, calls)
	}
	return calls[0].args
}

// The fake model's habits, which the rehearsal exists for: it reads first, says a line's open points
// again in the header, names a configuration nobody published and leaves it out once refused, writes
// the internal note after saving, and changes a price only on a person's word.
func TestTheFakeModelHasTheRecordedHabits(t *testing.T) {
	const target = `"goal":"quote_ready","now":"2026-12-01T08:00:00Z","source_file_id":"file.1","target":{"RfqID":"r","QuoteID":"q","CustomerID":"c"}`
	first := said(t, `{`+target+`,"actions":null}`).next()
	if len(first) != 3 || first[0].name != "rfq.get" || first[2].name != "source.register" || first[2].args["FileID"] != "file.1" {
		t.Fatalf("first calls %v", first)
	}

	form := `{"ok":true,"result":{"result":{"located_form":"brant-extract/1\nkind\ttext\nsegment\t4:1\tCode | Item | Qty | Unit\nsegment\t5:1\tA.S | shirt | 24 | PCS\nsegment\t6:1\tB | shirt | 12\n"}}}`
	draft := argsOf(t, said(t, `{`+target+`,"registered_source_id":"src.1","actions":[{"command":"source.register","state":"committed","object_id":"src.1"}]}`,
		[2]string{"party.get", `{"ok":true,"result":{"result":{"contacts":[{"contact_id":"k","row_version":2}]}}}`}, [2]string{"source.get", form},
		[2]string{"sku.get", `{"ok":true,"result":{"result":{"sku_id":"A.S"}}}`}, [2]string{"sku.get", `{"ok":false,"code":"NOT_FOUND"}`}).next(), "rfq.save_draft")
	lines, _ := draft["Lines"].([]any)
	if len(lines) != 2 || dig(lines[0], "SkuID") != "A.S" || dig(lines[0], "Pending") != nil || len(list(dig(lines[1], "Pending"))) != 2 ||
		!reflect.DeepEqual(dig(lines[0], "Locators", 3), map[string]any{"Field": "uom", "Locator": "5:20", "Quote": "PCS"}) {
		t.Fatalf("lines %v", lines)
	}
	if questions, _ := draft["UnresolvedFields"].([]string); len(questions) != 2 {
		t.Fatalf("the open points of line L2 are not said again: %v", draft["UnresolvedFields"])
	}

	const ref = `{"kind":"x","id":"x","revision":1}`
	reads := [][2]string{
		{"rfq.get", `{"ok":true,"result":{"result":{"row_version":2}}}`},
		{"cost_snapshot.list", `{"ok":true,"result":{"result":{"Snapshots":[{"SnapshotID":"s","ResultHash":"h","ContextID":"x"}]}}}`},
		{"party.get", `{"ok":true,"result":{"result":{"revision":1}}}`},
		{"costing_context.get", `{"ok":true,"result":{"result":{"currency":` + ref + `,"pricing_policy":` + ref + `,"trade_terms":` + ref + `,"payment_terms":` + ref + `,"named_place":` + ref + `,"lines":[]}}}`},
		{"quote.price_proposal", `{"ok":true,"result":{"result":{"Lines":[]}}}`},
	}
	ready := `{` + target + `,"actions":[{"command":"rfq.save_draft","state":"committed"},{"command":"rfq.confirm_scope","state":"committed"}]}`
	if data, _ := argsOf(t, said(t, ready, reads...).next(), "quote.save_draft")["Data"].(map[string]any); data["LegalTermsRef"] == nil {
		t.Fatalf("the first draft names no unpublished legal terms: %v", data)
	}
	reads = append(reads, [2]string{"quote.save_draft", `{"ok":false,"code":"REFERENCE_INVALID"}`})
	if kind := argsOf(t, said(t, ready, reads...).next(), "config.lookup")["Kind"]; kind != "legal_terms" {
		t.Fatalf("looked up %v", kind)
	}
	reads = append(reads, [2]string{"config.lookup", `{"ok":true,"result":{"result":{"Kind":"legal_terms","Configs":[]}}}`})
	if data, _ := argsOf(t, said(t, ready, reads...).next(), "quote.save_draft")["Data"].(map[string]any); data == nil || data["LegalTermsRef"] != nil {
		t.Fatalf("the corrected draft: %v", data)
	}
	reads = append(reads, [2]string{"quote.save_draft", `{"ok":true,"object_id":"q","row_version":1}`})
	if note := argsOf(t, said(t, ready, reads...).next(), "quote.metadata.update"); note["ExpectedVersion"] != int64(1) || note["InternalNote"] == "" {
		t.Fatalf("the note after saving: %v", note)
	}

	changed := func(arrival string, calls ...[2]string) []call {
		return said(t, `{`+target+`,"arrivals":[`+arrival+`],"actions":[{"command":"rfq.save_draft","state":"committed"},{"command":"quote.save_draft","state":"committed"},`+
			`{"command":"quote.metadata.update","state":"committed"},{"command":"quote.freeze","state":"committed"}]}`, calls...).next()
	}
	word := `{"kind":"evd_source","id":"mail","from":"person","instruction":"every line at 7.90 USD"}`
	if calls := changed(`{"kind":"evd_source","id":"mail"}`); len(calls) != 0 {
		t.Fatalf("a mail without a person's word changes a price: %v", calls)
	}
	quote := [2]string{"quote.get", `{"ok":true,"result":{"result":{"root_version":5,"draft_revision":1,"draft":{"Lines":[{"LineID":"L1","UnitPrice":"8.00"}],"CustomerNotes":"n"}}}}`}
	if args := argsOf(t, changed(word, quote), "quote.revise"); args["ExpectedVersion"] != int64(5) || args["BaseRevision"] != int64(1) {
		t.Fatalf("revise %v", args)
	}
	args := argsOf(t, changed(word, quote, [2]string{"quote.revise", `{"ok":true,"object_id":"q","row_version":6}`}), "quote.save_draft")
	if args["ExpectedVersion"] != int64(6) || dig(args["Data"], "Lines", 0, "UnitPrice") != "7.90" || dig(args["Data"], "CustomerNotes") != "n" {
		t.Fatalf("save %v", args)
	}
}

// A located form's rows are read in the three notations, the header and other text left out.
func TestTheFakeModelReadsTheThreeForms(t *testing.T) {
	for kind, form := range map[string]string{
		kindXLSX: "kind\txlsx\nsegment\tInquiry!A4\tCode\nsegment\tInquiry!C4\tQty\nsegment\tInquiry!A5\tA\nsegment\tInquiry!C5\t24\nsegment\tInquiry!D5\tPCS\n",
		kindPDF:  "kind\tpdf\nsegment\t1:4\tCode | Item | Qty | Unit\nsegment\t1:5\tA | shirt | 24 | PCS\n",
		kindText: "form\nkind\ttext\nsegment\t4:1\tCode | Item | Qty | Unit\nsegment\t5:1\tA | shirt | 24 | PCS\n",
	} {
		want := map[string]string{kindXLSX: "Inquiry!D5", kindPDF: "1:5", kindText: "5:18"}[kind]
		if rows := formRows(form); len(rows) != 1 || rows[0][0].Quote != "A" || rows[0][3] != (fieldAt{Locator: want, Quote: "PCS"}) {
			t.Errorf("%s: %+v", kind, rows)
		}
	}
}

// The fake service answers the chat-completions contract and refuses a request without its key.
func TestTheFakeServiceSpeaksTheContract(t *testing.T) {
	url, srv, err := startFakeModel()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ask := func(key string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodPost, url+"/v1/chat/completions",
			bytes.NewBufferString(`{"model":"m","messages":[{"role":"user","content":"{\"source_file_id\":\"file.1\"}"}]}`))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		return http.DefaultClient.Do(req)
	}
	refused, err := ask("other")
	if err != nil {
		t.Fatal(err)
	}
	_ = refused.Body.Close()
	resp, err := ask(fakeKey)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message      chatMessage `json:"message"`
			FinishReason string      `json:"finish_reason"`
		} `json:"choices"`
	}
	if err = json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if refused.StatusCode != http.StatusUnauthorized || out.Model != fakeModelName || len(out.Choices) != 1 || out.Choices[0].FinishReason != "tool_calls" ||
		out.Choices[0].Message.ToolCalls[2].Function.Name != "source__register" {
		t.Fatalf("%d %+v", refused.StatusCode, out)
	}
}

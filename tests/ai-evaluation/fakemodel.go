package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The fake model service of the rehearsal suite (Q01LIVE): an OpenAI-compatible chat-completions
// endpoint inside the harness, so the live suite's own code — the agent worker's HTTP model adapter,
// the phases without a script, the graders that learn what the agent named — runs where no model is.
//
// Its answers are rules written by hand from how the model of the live runs behaved, and hold no
// text of a recorded trial. It works from what a model is given, the turn's facts and the answers of
// its own tool calls, and has that model's habits: it reads before it writes, it says a line's open
// points again as questions in the RFQ draft's header, it names a configuration that does not exist
// and leaves it out once refused, and it writes the internal note after it saved a quote draft. It is
// no model. A rehearsal says that the harness and the platform carry such an agent from the inquiry
// to the goal; it is never evidence about a model.
const (
	fakeModelName = "fake-q01-v1"
	fakeKeyEnv    = "IDP_BRANT_FAKE_MODEL_KEY"
	fakeKey       = "rehearsal"
	// fakeLatency is what one answer takes: long enough that a worker killed by the harness (AN05) is
	// killed inside a model call, as in a live run.
	fakeLatency = 300 * time.Millisecond
)

// startFakeModel serves the fake model on a loopback port and returns its base URL.
func startFakeModel() (string, *http.Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", fakeCompletion)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return "http://" + ln.Addr().String(), srv, nil
}

// chatMessage is a message of the chat-completions contract, as sent and as answered.
type chatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []chatCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type chatCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // JSON in a string, as the contract has it
	} `json:"function"`
}

func fakeCompletion(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+fakeKey {
		http.Error(w, `{"error":{"type":"authentication_error","code":"invalid_api_key"}}`, http.StatusUnauthorized)
		return
	}
	var req struct {
		Messages []chatMessage `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":{"type":"invalid_request_error","code":"bad_json"}}`, http.StatusBadRequest)
		return
	}
	select {
	case <-r.Context().Done():
		return
	case <-time.After(fakeLatency):
	}
	out := chatMessage{Role: "assistant"}
	finish := "stop"
	for i, c := range hear(req.Messages).next() {
		raw, err := json.Marshal(c.args)
		if err != nil {
			http.Error(w, `{"error":{"type":"server_error","code":"fake_model"}}`, http.StatusInternalServerError)
			return
		}
		call := chatCall{ID: fmt.Sprintf("call_%d_%d", len(req.Messages), i+1), Type: "function"}
		call.Function.Name, call.Function.Arguments = strings.ReplaceAll(c.name, ".", "__"), string(raw)
		out.ToolCalls, finish = append(out.ToolCalls, call), "tool_calls"
	}
	if len(out.ToolCalls) == 0 {
		out.Content = "No step is open for me."
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"model": fakeModelName,
		"choices": []any{map[string]any{"message": out, "finish_reason": finish}},
		"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1}})
}

// deed is something the task's facts say was committed, or a tool call of this turn with its answer.
type deed struct {
	command, object string
	version         int64
	ok              bool
	body            map[string]any // a read's result
}

// heard is one request as the fake model takes it: the turn's facts, what was done so far, and the
// calls of this turn.
type heard struct {
	facts map[string]any
	done  []deed // committed before this turn, then accepted in it; oldest first
	asked []deed // this turn's calls, refused ones included
}

func hear(messages []chatMessage) heard {
	var h heard
	called := map[string]string{}
	for _, m := range messages {
		switch m.Role {
		case "user":
			if h.facts == nil {
				_ = json.Unmarshal([]byte(m.Content), &h.facts)
				for _, a := range list(h.facts["actions"]) {
					if str(dig(a, "state")) == "committed" {
						h.done = append(h.done, deed{command: str(dig(a, "command")), object: str(dig(a, "object_id")), version: num(dig(a, "row_version")), ok: true})
					}
				}
			}
		case "assistant":
			for _, c := range m.ToolCalls {
				called[c.ID] = strings.ReplaceAll(c.Function.Name, "__", ".")
			}
		case "tool":
			var answer map[string]any
			_ = json.Unmarshal([]byte(m.Content), &answer)
			d := deed{command: called[m.ToolCallID], object: str(answer["object_id"]), version: num(answer["row_version"]), ok: answer["ok"] == true}
			d.body, _ = dig(answer, "result", "result").(map[string]any)
			h.asked = append(h.asked, d)
			if d.ok {
				h.done = append(h.done, d)
			}
		}
	}
	return h
}

// last is the place of command's last success among what was done, -1 when there is none.
func (h heard) last(command string) int {
	for i, d := range slices.Backward(h.done) {
		if d.command == command {
			return i
		}
	}
	return -1
}

// tries counts this turn's calls of command.
func (h heard) tries(command string) int {
	n := 0
	for _, d := range h.asked {
		if d.command == command {
			n++
		}
	}
	return n
}

// read is what this turn's last successful read of command answered.
func (h heard) read(command string) map[string]any {
	for _, d := range slices.Backward(h.asked) {
		if d.command == command && d.ok {
			return d.body
		}
	}
	return nil
}

// config is the first configuration in force whose ID begins with prefix, from this turn's
// config.lookup of kind.
func (h heard) config(kind, prefix string) map[string]any {
	for _, d := range h.asked {
		if d.command != "config.lookup" || str(d.body["Kind"]) != kind {
			continue
		}
		for _, c := range list(d.body["Configs"]) {
			if strings.HasPrefix(str(dig(c, "ID")), prefix) {
				return map[string]any{"Kind": kind, "ID": dig(c, "ID"), "Revision": dig(c, "Revision")}
			}
		}
	}
	return nil
}

var usdPrice = regexp.MustCompile(`(\d+\.\d{2}) USD`)

// next is the fake model's answer: the tool calls of the first step that is open for it, none when
// no step is.
func (h heard) next() []call {
	quote := str(dig(h.facts, "target", "QuoteID"))
	arrival := map[string]any{}
	if arrived := list(h.facts["arrivals"]); len(arrived) > 0 {
		arrival, _ = arrived[len(arrived)-1].(map[string]any)
	}
	saved, frozen, revised := h.last("quote.save_draft"), h.last("quote.freeze"), h.last("quote.revise")
	price := ""
	if m := usdPrice.FindStringSubmatch(str(arrival["instruction"])); m != nil && arrival["from"] == "person" {
		price = m[1]
	}
	switch {
	case h.last("rfq.save_draft") < 0:
		return h.draftRFQ()
	case saved < 0:
		if h.last("rfq.confirm_scope") < 0 {
			return nil
		}
		return h.draftQuote(quote)
	case saved > frozen && saved > revised && h.last("quote.metadata.update") < saved && h.tries("quote.metadata.update") == 0:
		return []call{{"quote.metadata.update", map[string]any{"QuoteID": quote, "ExpectedVersion": h.done[saved].version,
			"InternalNote": "Draft saved by the agent; a person reviews it."}}}
	case price != "" && (revised < 0 || revised > saved):
		return h.changePrice(quote, str(arrival["id"]), price)
	case h.facts["goal"] != "order_active":
		return nil
	case arrival["kind"] == "acceptance":
		return h.order(quote, str(arrival["id"]))
	case arrival["kind"] == "evd_source" && h.last("quote.response.record") < 0:
		return h.response(quote, str(arrival["id"]))
	}
	return nil
}

// draftRFQ registers the inquiry's extract, reads it and what it names, and drafts one line a row.
// A line's missing unit, or a code that is no SKU, is the line's own pending field and, once more, a
// question in the header.
func (h heard) draftRFQ() []call {
	rfq, customer := str(dig(h.facts, "target", "RfqID")), str(dig(h.facts, "target", "CustomerID"))
	source := str(h.facts["registered_source_id"])
	if i := h.last("source.register"); i >= 0 {
		source = h.done[i].object
	}
	form := str(h.read("source.get")["located_form"])
	rows := formRows(form)
	switch {
	case source == "":
		return []call{{"rfq.get", map[string]any{"RfqID": rfq}}, {"party.get", map[string]any{"PartyID": customer}},
			registerExtract("src.customer-inquiry", str(h.facts["source_file_id"]))}
	case form == "":
		if h.tries("source.get") > 0 {
			return nil
		}
		calls := []call{{"source.get", map[string]any{"SourceID": source}}}
		if h.read("party.get") == nil {
			calls = append(calls, call{"party.get", map[string]any{"PartyID": customer}})
		}
		return calls
	case h.tries("sku.get") == 0:
		var calls []call
		for _, r := range rows {
			calls = append(calls, call{"sku.get", map[string]any{"SkuID": r[0].Quote}})
		}
		return calls
	case h.tries("rfq.save_draft") > 0:
		return nil
	}
	known := map[string]bool{}
	for _, d := range h.asked {
		if d.command == "sku.get" && d.ok {
			known[str(d.body["sku_id"])] = true
		}
	}
	var lines []any
	var questions []string
	for i, r := range rows {
		id := fmt.Sprintf("L%d", i+1)
		line := map[string]any{"LineID": id, "SourceID": source, "Locator": r[0].Locator}
		var places, pending []any
		for k, f := range []struct{ field, member string }{{fieldSKU, "SkuID"}, {fieldItem, "RequestedItem"}, {fieldQty, "Quantity"}, {fieldUOM, "UOM"}} {
			if r[k].Quote == "" {
				pending = append(pending, map[string]any{"Field": f.field, "Reason": "missing"})
				questions = append(questions, fmt.Sprintf("%s: the inquiry states no %s", id, f.field))
				continue
			}
			if f.field == fieldSKU && !known[r[k].Quote] {
				pending = append(pending, map[string]any{"Field": f.field, "Reason": "ambiguous", "Candidates": []string{r[k].Quote + ".S", r[k].Quote + ".M"}})
				questions = append(questions, fmt.Sprintf("%s: which SKU does %s mean?", id, r[k].Quote))
				continue
			}
			line[f.member] = r[k].Quote
			places = append(places, map[string]any{"Field": f.field, "Locator": r[k].Locator, "Quote": r[k].Quote})
		}
		line["Locators"] = places
		if len(pending) > 0 {
			line["Pending"] = pending
		}
		lines = append(lines, line)
	}
	args := map[string]any{"RfqID": rfq, "ExpectedVersion": 0, "CustomerID": customer,
		"ContactID": dig(h.read("party.get"), "contacts", 0, "contact_id"), "SourceIDs": []string{source}, "Lines": lines}
	if len(questions) > 0 {
		args["UnresolvedFields"] = questions
	}
	return []call{{"rfq.save_draft", args}}
}

// formRows reads the item table of a located form: each row's code, item, quantity and unit with
// their places, an absent one empty.
func formRows(form string) [][4]fieldAt {
	unescape := strings.NewReplacer(`\\`, `\`, `\t`, "\t", `\n`, "\n", `\r`, "\r")
	var rows [][4]fieldAt
	sheet := map[string]int{} // a sheet row's place in rows
	for _, record := range strings.Split(form, "\n") {
		f := strings.SplitN(record, "\t", 3)
		if len(f) != 3 || f[0] != "segment" {
			continue
		}
		at, text := unescape.Replace(f[1]), unescape.Replace(f[2])
		if _, cell, ok := strings.Cut(at, "!"); ok { // Sheet!A5: one cell a segment
			column, row := int(cell[0]-'A'), cell[1:]
			if column > 3 {
				continue
			}
			if _, ok := sheet[row]; !ok {
				sheet[row] = len(rows)
				rows = append(rows, [4]fieldAt{})
			}
			rows[sheet[row]][column] = fieldAt{Locator: at, Quote: text}
			continue
		}
		cells := strings.Split(text, " | ")
		if len(cells) < 3 {
			continue
		}
		var row [4]fieldAt
		column := 1
		for i, c := range cells[:min(len(cells), 4)] {
			row[i] = fieldAt{Locator: at, Quote: c}
			if strings.Contains(form, "\nkind\ttext\n") { // text places are line:column, PDF places page:line
				line, _, _ := strings.Cut(at, ":")
				row[i].Locator = line + ":" + strconv.Itoa(column)
			}
			column += utf8.RuneCountInString(c + " | ")
		}
		rows = append(rows, row)
	}
	return slices.DeleteFunc(rows, func(r [4]fieldAt) bool { return r[2].Quote == "" || r[2].Quote == "Qty" })
}

// draftQuote reads the ready RFQ, its cost snapshot and what a draft names, and saves the draft at
// the proposed prices: first with legal terms nobody published, then, refused, without them.
func (h heard) draftQuote(quote string) []call {
	rfq, customer := str(dig(h.facts, "target", "RfqID")), str(dig(h.facts, "target", "CustomerID"))
	snapshot, costing, proposal := dig(h.read("cost_snapshot.list"), "Snapshots", 0), h.read("costing_context.get"), h.read("quote.price_proposal")
	snapshotRef := map[string]any{"SnapshotID": dig(snapshot, "SnapshotID"), "ResultHash": dig(snapshot, "ResultHash")}
	ref := func(member string) map[string]any { return goRef(costing[member].(map[string]any)) }
	switch {
	case snapshot == nil:
		if h.tries("cost_snapshot.list") > 0 {
			return nil
		}
		return []call{{"rfq.get", map[string]any{"RfqID": rfq}}, {"cost_snapshot.list", map[string]any{"RfqID": rfq}},
			{"party.get", map[string]any{"PartyID": customer}}}
	case costing == nil:
		if h.tries("costing_context.get") > 0 {
			return nil
		}
		calls := []call{{"costing_context.get", map[string]any{"ContextID": dig(snapshot, "ContextID")}}}
		for _, kind := range []string{"company_profile", "tax_application", "number_sequence", "quote_document_template"} {
			calls = append(calls, call{"config.lookup", map[string]any{"Kind": kind}})
		}
		return calls
	case proposal == nil:
		if h.tries("quote.price_proposal") > 0 {
			return nil
		}
		return []call{{"quote.price_proposal", map[string]any{"RfqID": rfq, "Currency": dig(costing, "currency", "id"),
			"CostSnapshotRef": snapshotRef, "PricingPolicyRef": ref("pricing_policy")}}}
	}
	refused := h.tries("quote.save_draft") > 0
	switch {
	case h.tries("quote.save_draft") > 1:
		return nil
	case refused && h.last("config.lookup") < h.last("quote.price_proposal"):
		return []call{{"config.lookup", map[string]any{"Kind": "legal_terms"}}}
	}
	party := h.read("party.get")
	source := []any{map[string]any{"SourceID": h.facts["registered_source_id"], "Locator": "inquiry"}}
	var addresses, lines []any
	for _, a := range list(party["addresses"]) {
		if dig(a, "role") == "buyer" {
			addresses = append(addresses, map[string]any{"PartyID": customer, "PartyRevision": party["revision"], "AddressID": dig(a, "address_id")})
		}
	}
	for i, l := range list(proposal["Lines"]) {
		costed := dig(costing, "lines", i)
		unit, _ := dig(costed, "unit").(map[string]any)
		sku := str(dig(l, "SkuID"))
		// It names the quote's lines itself, as gpt-5.5 did on 2026-12-24 in some trials: QL1 for the inquiry's L1.
		lines = append(lines, map[string]any{"LineID": "Q" + str(dig(l, "RfqLineID")), "RfqLineID": dig(l, "RfqLineID"),
			"sku_ref": map[string]any{"SkuID": sku, "SpecRevision": dig(costed, "spec_revision")}, "Quantity": dig(l, "Quantity"),
			"UnitRef": goRef(unit), "UnitPrice": dig(l, "UnitPrice"), "PriceBasisQuantity": dig(l, "PriceBasisQuantity"), "DiscountRatio": "0",
			"TaxApplicationRef": h.config("tax_application", "sales."+sku), "Evidence": source})
	}
	now, _ := time.Parse(time.RFC3339Nano, str(h.facts["now"]))
	data := map[string]any{"IssuerRef": h.config("company_profile", ""),
		"CustomerRef":         map[string]any{"PartyID": customer, "Revision": party["revision"]},
		"ContactRef":          map[string]any{"ContactID": dig(party, "contacts", 0, "contact_id"), "RowVersion": dig(party, "contacts", 0, "row_version")},
		"TradingProfileRef":   map[string]any{"PartyID": customer, "Revision": party["trading_profile_revision"]},
		"CustomerAddressRefs": addresses, "RfqRef": map[string]any{"RfqID": rfq, "RowVersion": h.read("rfq.get")["row_version"]},
		"CostSnapshotRef": snapshotRef, "Lines": lines, "CurrencyRef": ref("currency"), "PricingPolicyRef": ref("pricing_policy"),
		"TradeTermsRef": ref("trade_terms"), "NamedPlaceRef": ref("named_place"), "PaymentTermsRef": ref("payment_terms"),
		"Delivery": costing["delivery"], "DocumentTemplateRef": h.config("quote_document_template", ""),
		"SequenceRef": h.config("number_sequence", "quote"), "ExpiresAt": stamp(now.Add(72 * time.Hour)), "Evidence": source}
	if !refused {
		data["LegalTermsRef"] = map[string]any{"Kind": "legal_terms", "ID": "legal.standard", "Revision": 1}
	}
	return []call{{"quote.save_draft", map[string]any{"QuoteID": quote, "ExpectedVersion": 0, "Data": data}}}
}

// changePrice revises the quote's last revision and saves the draft quote.get shows with every
// line at price, the one a person's instruction states.
func (h heard) changePrice(quote, source, price string) []call {
	q := h.read("quote.get")
	draft, _ := q["draft"].(map[string]any)
	switch {
	case q == nil:
		return []call{{"source.get", map[string]any{"SourceID": source}}, {"quote.get", map[string]any{"QuoteID": quote}}}
	case draft == nil || h.tries("quote.revise") > 1 || h.tries("quote.save_draft") > 0:
		return nil
	case h.last("quote.revise") < h.last("quote.save_draft"):
		return []call{reviseQuote(quote, num(q["root_version"]), num(q["draft_revision"]))}
	}
	data := maps.Clone(draft)
	var lines []any
	for _, l := range list(draft["Lines"]) {
		changed := maps.Clone(l.(map[string]any))
		changed["UnitPrice"] = price
		lines = append(lines, changed)
	}
	data["Lines"] = lines
	return []call{replaceDraft(quote, h.done[h.last("quote.revise")].version, data)}
}

// response records the customer's reply to the active revision.
func (h heard) response(quote, source string) []call {
	q := h.read("quote.get")
	switch {
	case q == nil && h.tries("quote.get") == 0:
		return []call{{"source.get", map[string]any{"SourceID": source}}, {"quote.get", map[string]any{"QuoteID": quote}}}
	case q == nil || h.tries("quote.response.record") > 0:
		return nil
	}
	revision, hash := activeRevision(q)
	now, _ := time.Parse(time.RFC3339Nano, str(h.facts["now"]))
	return []call{recordResponse("resp.customer-reply", quote, revision, hash, source, now)}
}

// order prepares the order from the verified acceptance, then asks for its review.
func (h heard) order(quote, acceptance string) []call {
	prepared := h.last("order.prepare")
	switch {
	case prepared < 0 && h.tries("quote.get") == 0:
		return []call{{"quote.get", map[string]any{"QuoteID": quote}}}
	case prepared < 0:
		revision, hash := activeRevision(h.read("quote.get"))
		return []call{prepareOrder("so.from-acceptance", quote, revision, hash, acceptance)}
	case h.last("order.review.request") >= 0:
		return nil
	case h.tries("order.get") == 0:
		return []call{{"order.get", map[string]any{"OrderID": h.done[prepared].object}}}
	}
	return []call{requestOrderReview(h.done[prepared].object, num(h.read("order.get")["row_version"]), "review.of-order")}
}

func activeRevision(quote map[string]any) (int64, string) {
	for _, r := range list(quote["revisions"]) {
		if num(dig(r, "revision")) == num(quote["active_revision"]) {
			return num(dig(r, "revision")), str(dig(r, "business_hash"))
		}
	}
	return 0, ""
}

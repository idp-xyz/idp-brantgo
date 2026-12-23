package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/application"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Every read states the structure of its answer: the web workbench generates its types from the document, so a read
// without one is a read no page can be built on. A read that answers a file to save states the media types of its bytes
// and the headers that name and hash them. /healthz and /readyz are not reads of the API.
func TestEveryReadStatesItsAnswer(t *testing.T) {
	raw, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Headers map[string]any `json:"headers"`
				Content map[string]struct {
					Schema struct {
						Type       string         `json:"type"`
						Format     string         `json:"format"`
						Properties map[string]any `json:"properties"`
						Required   []string       `json:"required"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	reads := 0
	for path, operations := range doc.Paths {
		get, ok := operations["get"]
		if !ok || path == "/healthz" || path == "/readyz" {
			continue
		}
		reads++
		answer := get.Responses["200"]
		schema := answer.Content["application/json"].Schema
		if schema.Format == "binary" && answer.Headers["Content-Disposition"] != nil && answer.Headers["X-Content-SHA256"] != nil {
			continue
		}
		if schema.Type != "object" || schema.Properties["ok"] == nil || len(schema.Properties) < 2 || len(schema.Required) == 0 {
			t.Errorf("GET %s states no structure of its answer: %+v", path, schema)
		}
	}
	if reads < 190 {
		t.Fatalf("the document has %d reads", reads)
	}
}

// answeringPOL and answeringAI answer the two reads that wrote a map until their structure was stated.
type answeringPOL struct{ POL }

func (answeringPOL) GetSnapshot(_ context.Context, id string) (polapi.SnapshotView, error) {
	v := polapi.SnapshotView{SnapshotID: id, Purpose: "报价 <2026> & 成本", CapturedAt: time.Date(2026, 12, 22, 1, 2, 3, 4000, time.UTC),
		CapturedBy: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "u1"}, ContentHash: strings.Repeat("a", 64)}
	if id == "snap.full" {
		v.Entries = []polapi.SnapshotEntry{{Ref: polapi.ConfigRef{Kind: "currency", ConfigID: "USD", Revision: 2}, ContentHash: strings.Repeat("b", 64)}}
	}
	return v, nil
}

type answeringAI struct{ AI }

func (answeringAI) ExecutionBundle(context.Context, executionevidence.Ref) (executionevidence.Bundle, error) {
	return executionevidence.Bundle{BundleID: "bundle.1", Application: "brant.ai.execution/0.1.0", TaskProfile: "Q01 <a&b>", Goals: []string{"quote_ready@1"},
		Model: executionevidence.ModelProfile{ProfileID: "p.1", Provider: "scripted", Model: "m", MaxOutputTokens: 100, Currency: "CNY", MinorUnits: 2,
			InputPerMTok: "1", OutputPerMTok: "2", ReservePerCall: "0.50"},
		PromptSHA256: strings.Repeat("c", 64), Canonicalization: "brant.request_hash/1",
		Tools: []executionevidence.ToolRef{{Command: "evd.source.get", Context: "evd", Contract: "c", Version: 1, SideEffect: "read", Approval: "none",
			SchemaSHA256: strings.Repeat("d", 64)}},
		DefaultBudget: executionevidence.BudgetSpec{MaxModelCalls: 1, Currency: "CNY", MinorUnits: 2, MaxCost: "1.00"}}, nil
}

// The read of a foundation snapshot and that of an ExecutionBundle wrote a map; each writes a structure now, and the
// same bytes. The bundle is its canonical JSON as it was hashed: a client that hashes the member gets sha256.
func TestReadsThatWroteAMapAnswerTheSameBytes(t *testing.T) {
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: answeringPOL{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, AI: answeringAI{},
		Verifier: tokens{"Bearer good": alice}, Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	a64, b64, c64, d64 := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	bundle := `{"bundle_id":"bundle.1","application":"brant.ai.execution/0.1.0","task_profile":"Q01 \u003ca\u0026b\u003e","goals":["quote_ready@1"],` +
		`"model":{"profile_id":"p.1","provider":"scripted","model":"m","max_output_tokens":100,"currency":"CNY","minor_units":2,"input_per_mtok":"1","output_per_mtok":"2","reserve_per_call":"0.50"},` +
		`"prompt_sha256":"` + c64 + `","tools":[{"command":"evd.source.get","context":"evd","contract":"c","version":1,"side_effect":"read","approval":"none","schema_sha256":"` + d64 + `"}],` +
		`"canonicalization":"brant.request_hash/1","default_budget":{"max_model_calls":1,"max_retries":0,"currency":"CNY","minor_units":2,"max_cost":"1.00"}}`
	for path, want := range map[string]string{
		"/api/brant/v1/pol/snapshots/snap.full": `{"captured_at":"2026-12-22T01:02:03.000004Z","captured_by":{"kind":"human","id":"u1"},"content_hash":"` + a64 +
			`","entries":[{"content_hash":"` + b64 + `","id":"USD","kind":"currency","revision":2}],"ok":true,"purpose":"报价 <2026> & 成本","snapshot_id":"snap.full"}`,
		"/api/brant/v1/pol/snapshots/snap.empty": `{"captured_at":"2026-12-22T01:02:03.000004Z","captured_by":{"kind":"human","id":"u1"},"content_hash":"` + a64 +
			`","entries":[],"ok":true,"purpose":"报价 <2026> & 成本","snapshot_id":"snap.empty"}`,
		"/api/brant/v1/ai/execution_bundles/bundle.1/x": `{"bundle":` + bundle + `,"bundle_id":"bundle.1","ok":true,"sha256":"` +
			executionevidence.SHA256Hex([]byte(bundle)) + `"}`,
	} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer good")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got := strings.TrimSuffix(w.Body.String(), "\n"); w.Code != http.StatusOK || got != want {
			t.Errorf("GET %s: %d\n%s\nwant\n%s", path, w.Code, got, want)
		}
	}
}

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The export reads of listedSTL record what they are asked (S7-08).

func (f *listedSTL) ListGLExports(_ context.Context, q stlapi.GLExportListQuery) (stlapi.GLExportPage, error) {
	f.asked = append(f.asked, q)
	return stlapi.GLExportPage{}, nil
}

func (f *listedSTL) GetGLExport(_ context.Context, id string) (stlapi.GLExportView, error) {
	f.asked = append(f.asked, id)
	if id != "gl.1" {
		return stlapi.GLExportView{}, kernel.Reject(kernel.CodeNotFound, "/id", "")
	}
	return stlapi.GLExportView{GLExportSummary: stlapi.GLExportSummary{BatchID: id, Status: stlapi.GLExportReleased, Version: 2}}, nil
}

func (f *listedSTL) GetGLExportFile(_ context.Context, id, format string) (stlapi.GLExportFile, error) {
	f.asked = append(f.asked, [2]string{id, format})
	if id != "gl.1" {
		return stlapi.GLExportFile{}, kernel.Reject(kernel.CodeInvalidState, "/id", "")
	}
	return stlapi.GLExportFile{FileName: "gl-export_gl.1.csv", MediaType: "text/csv; charset=utf-8", SHA256: "5e", Content: []byte("\ufeff\"凭证\"\r\n")}, nil
}

// The export batches' routes need a token and STL; the list hands each filter to the member it names and refuses a
// parameter it does not have, the read by ID hands on its ID.
func TestGLExportRoutes(t *testing.T) {
	const list = "/api/brant/v1/stl/gl_exports"
	base := Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})}
	without, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	stl := &listedSTL{}
	base.STL = stl
	h, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{list, list + "/gl.1", list + "/gl.1/file?format=csv"} {
		if a := call(t, without, "GET", path, "Bearer good", ""); a.status != 404 || a.body["code"] != "NOT_FOUND" {
			t.Errorf("%s without STL composed: %d %v", path, a.status, a.body)
		}
		if a := call(t, h, "GET", path, "", ""); a.status != 401 || a.body["code"] != "UNAUTHENTICATED" {
			t.Errorf("%s without a token: %d %v", path, a.status, a.body)
		}
	}
	for _, query := range []string{"?party_id=c.1", "?q=", "?status=released&status=posted", "?limit=201", "/gl.1/file", "/gl.1/file?format=csv&format=json",
		"/gl.1/file?format=csv&x=1", "/gl.1/file?x=csv", "/gl.1/file?format=%zz"} {
		if a := call(t, h, "GET", list+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
			t.Errorf("%s: %d %v", query, a.status, a.body)
		}
	}
	if len(stl.asked) != 0 {
		t.Fatalf("STL was asked a malformed query: %v", stl.asked)
	}
	a := call(t, h, "GET", list+"?status=released&from=f&until=u&q=x&after=a&limit=7", "Bearer good", "")
	want := stlapi.GLExportListQuery{Status: "released", From: "f", Until: "u", Search: "x", After: "a", Limit: 7}
	if a.status != 200 || len(a.body) != 1 || !reflect.DeepEqual(stl.asked, []any{want}) {
		t.Errorf("the list: %d %v; STL was asked %+v", a.status, a.body, stl.asked)
	}
	if a = call(t, h, "GET", list+"/gl.1", "Bearer good", ""); a.status != 200 || a.body["ok"] != true || a.body["batch_id"] != "gl.1" || a.body["status"] != "released" {
		t.Errorf("a batch: %d %v", a.status, a.body)
	}
	if a = call(t, h, "GET", list+"/gl.2", "Bearer good", ""); a.status != 404 {
		t.Errorf("a batch STL does not show: %d %v", a.status, a.body)
	}
}

// The file is answered as its bytes, unchanged, under its name and type, with their SHA-256; a refusal is JSON.
func TestGLExportFileIsAnsweredAsBytes(t *testing.T) {
	stl := &listedSTL{}
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, STL: stl, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/brant/v1/stl/gl_exports/gl.1/file?format=csv", nil)
	req.Header.Set("Authorization", "Bearer good")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "\ufeff\"凭证\"\r\n" || !slices.Equal(stl.asked, []any{[2]string{"gl.1", "csv"}}) {
		t.Fatalf("%d %q; STL was asked %v", rec.Code, rec.Body.String(), stl.asked)
	}
	for name, want := range map[string]string{"Content-Type": "text/csv; charset=utf-8", "Content-Length": "13", "X-Content-SHA256": "5e",
		"Content-Disposition": `attachment; filename="gl-export_gl.1.csv"`, "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff"} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if a := call(t, h, "GET", "/api/brant/v1/stl/gl_exports/gl.2/file?format=csv", "Bearer good", ""); a.status != 422 || a.body["code"] != "INVALID_STATE" {
		t.Errorf("a file of a batch that is not released: %d %v", a.status, a.body)
	}
}

// The contract states the list's closed filter and period, and the file's answer: its media types, the parameter
// format with its values, and the header with the hash.
func TestGLExportContract(t *testing.T) {
	doc, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	type parameter struct {
		Name     string
		Required bool
		Schema   struct {
			Enum   []string
			Format string
		}
	}
	var contract struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Parameters  []parameter
			Responses   map[string]struct {
				Content map[string]struct{ Schema map[string]any }
				Headers map[string]any
			}
		}
	}
	if err = json.Unmarshal(doc, &contract); err != nil {
		t.Fatal(err)
	}
	list, file := contract.Paths[stlGLExports]["get"], contract.Paths[stlGLExportFile]["get"]
	for _, p := range list.Parameters {
		switch p.Name {
		case "status":
			if !slices.Equal(p.Schema.Enum, stlapi.GLExportStatuses) {
				t.Errorf("status is one of %v", p.Schema.Enum)
			}
		case "from", "until":
			if p.Schema.Format != "date-time" {
				t.Errorf("%s has the format %q", p.Name, p.Schema.Format)
			}
		}
	}
	if len(list.Parameters) != 6 || list.OperationID != "stl.gl_export.list" {
		t.Errorf("the list %s takes %+v", list.OperationID, list.Parameters)
	}
	ok := file.Responses["200"]
	if _, csv := ok.Content["text/csv"]; !csv || len(ok.Content) != 2 || ok.Content["application/json"].Schema["format"] != "binary" || ok.Headers["X-Content-SHA256"] == nil {
		t.Errorf("the file is answered as %+v", ok)
	}
	if i := slices.IndexFunc(file.Parameters, func(p parameter) bool { return p.Name == "format" }); i < 0 || !file.Parameters[i].Required || !slices.Equal(file.Parameters[i].Schema.Enum, stlapi.GLFormats) || file.OperationID != "stl.gl_export.file" {
		t.Errorf("the file %s takes %+v", file.OperationID, file.Parameters)
	}
	for status := range list.Responses {
		if _, stated := file.Responses[status]; !stated {
			t.Errorf("the file's answer %s is not stated", status)
		}
	}
}

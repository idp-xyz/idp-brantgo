package promtext

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type source string

func (s source) WritePrometheus(w io.Writer) error {
	_, err := io.WriteString(w, string(s))
	return err
}

// The text format 0.0.4: HELP and TYPE once per metric, buckets cumulative and "less than or equal", the last
// one +Inf, and the characters of a label value that end it escaped.
func TestTextFormat(t *testing.T) {
	var b strings.Builder
	Family(&b, "m", "histogram", "one\ntwo \\ three")
	h := NewHistogram([]float64{0.5, 1})
	for _, v := range []float64{0.25, 0.5, 0.75, 2} {
		h.Observe(v)
	}
	h.Write(&b, "m", L("route", `/a"b\c`+"\n"))
	want := `# HELP m one\ntwo \\ three
# TYPE m histogram
m_bucket{route="/a\"b\\c\n",le="0.5"} 2
m_bucket{route="/a\"b\\c\n",le="1"} 3
m_bucket{route="/a\"b\\c\n",le="+Inf"} 4
m_sum{route="/a\"b\\c\n"} 3.5
m_count{route="/a\"b\\c\n"} 4
`
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// Handler answers GET and HEAD with every source's metrics in order, and nothing else.
func TestHandlerServesEverySource(t *testing.T) {
	h := Handler(source("a 1\n"), source("b 2\n"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK || w.Body.String() != "a 1\nb 2\n" || w.Header().Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("%d %q %q", w.Code, w.Body.String(), w.Header().Get("Content-Type"))
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/metrics", nil))
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Allow"))
	}
}

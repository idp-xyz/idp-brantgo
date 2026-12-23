// Package promtext writes and serves metrics in the Prometheus text exposition format 0.0.4. Brant's
// processes count few things and keep the counts themselves, so they need no client library.
//
// A label holds what the code names: a route pattern, a source, a status class. It never holds an
// identifier, a tenant, a company or anything a caller chooses.
package promtext

import (
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Source writes its metrics.
type Source interface {
	WritePrometheus(w io.Writer) error
}

// Handler serves the metrics of sources, in their order, on GET and HEAD.
func Handler(sources ...Source) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		for _, s := range sources {
			if err := s.WritePrometheus(w); err != nil {
				return
			}
		}
	})
}

// Label is one label of a sample.
type Label struct{ Name, Value string }

// L returns the label name="value".
func L(name, value string) Label { return Label{Name: name, Value: value} }

// Family writes the HELP and TYPE lines of a metric. Its samples follow it.
func Family(b *strings.Builder, name, kind, help string) {
	b.WriteString("# HELP " + name + " " + strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(help) + "\n")
	b.WriteString("# TYPE " + name + " " + kind + "\n")
}

// Sample writes one sample.
func Sample(b *strings.Builder, name string, value float64, labels ...Label) {
	b.WriteString(name)
	if len(labels) > 0 {
		b.WriteByte('{')
		for i, l := range labels {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(l.Name + `="` + labelEscaper.Replace(l.Value) + `"`)
		}
		b.WriteByte('}')
	}
	b.WriteString(" " + formatFloat(value) + "\n")
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// UnixSeconds is t as a timestamp metric states it.
func UnixSeconds(t time.Time) float64 { return float64(t.UnixMicro()) / 1e6 }

// Histogram counts observations per bucket (not cumulative), the last one above every bound, with
// their sum and number. Its owner guards it against concurrent use.
type Histogram struct {
	bounds []float64
	counts []uint64
	sum    float64
	count  uint64
}

// NewHistogram returns an empty histogram with the upper bounds bounds, in ascending order.
func NewHistogram(bounds []float64) *Histogram {
	return &Histogram{bounds: bounds, counts: make([]uint64, len(bounds)+1)}
}

// Observe counts v.
func (h *Histogram) Observe(v float64) {
	i, _ := slices.BinarySearch(h.bounds, v) // the first bound >= v: buckets are "less than or equal"
	h.counts[i]++
	h.sum += v
	h.count++
}

// Write writes the histogram's samples as those of name.
func (h *Histogram) Write(b *strings.Builder, name string, labels ...Label) {
	var cumulative uint64
	for i, n := range h.counts {
		cumulative += n
		le := "+Inf"
		if i < len(h.bounds) {
			le = formatFloat(h.bounds[i])
		}
		Sample(b, name+"_bucket", float64(cumulative), append(slices.Clone(labels), L("le", le))...)
	}
	Sample(b, name+"_sum", h.sum, labels...)
	Sample(b, name+"_count", float64(h.count), labels...)
}

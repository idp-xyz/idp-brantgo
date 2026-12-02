package api

import (
	"strings"
	"testing"
)

// A number_sequence states a prefix and a width, or a template (S7-10): the closed contract of
// both shapes. What the template may hold is the domain's and the numbering library's to judge.
func TestNumberSequenceShapes(t *testing.T) {
	prefixed := func(edit func(*NumberSequence)) ConfigData {
		n := &NumberSequence{DocumentType: DocumentTypeQuote, Prefix: "QT-", Width: 5, Reset: ResetAnnual, TimeZone: "Asia/Shanghai"}
		edit(n)
		return ConfigData{NumberSequence: n}
	}
	templated := func(edit func(*NumberSequence)) ConfigData {
		n := &NumberSequence{DocumentType: DocumentTypeInvoice, Reset: ResetMonthly, TimeZone: "Asia/Shanghai", Template: "INV-{yyyy}{mm}-{seq:5}"}
		edit(n)
		return ConfigData{NumberSequence: n}
	}
	for _, c := range []struct {
		name string
		data ConfigData
		want string
	}{
		{"prefix and width", prefixed(func(*NumberSequence) {}), "OK"},
		{"prefix and width never reset otherwise", prefixed(func(n *NumberSequence) { n.Reset = ResetMonthly }), "SCHEMA_INVALID /args/data/reset"},
		{"prefix and width have no check digit", prefixed(func(n *NumberSequence) { n.CheckAlgorithm = CheckLuhn }), "SCHEMA_INVALID /args/data/check_algorithm"},
		{"width 3", prefixed(func(n *NumberSequence) { n.Width = 3 }), "SCHEMA_INVALID /args/data/width"},
		{"width 13", prefixed(func(n *NumberSequence) { n.Width = 13 }), "SCHEMA_INVALID /args/data/width"},
		{"lower-case prefix", prefixed(func(n *NumberSequence) { n.Prefix = "qt-" }), "SCHEMA_INVALID /args/data/prefix"},
		{"neither shape", prefixed(func(n *NumberSequence) { n.Prefix, n.Width = "", 0 }), "SCHEMA_INVALID /args/data/prefix"},
		{"template", templated(func(*NumberSequence) {}), "OK"},
		{"every reset", templated(func(n *NumberSequence) { n.Reset = ResetNever }), "OK"},
		{"template and prefix", templated(func(n *NumberSequence) { n.Prefix = "INV-" }), "SCHEMA_INVALID /args/data/prefix"},
		{"template and width", templated(func(n *NumberSequence) { n.Width = 5 }), "SCHEMA_INVALID /args/data/width"},
		{"unknown reset", templated(func(n *NumberSequence) { n.Reset = "weekly" }), "SCHEMA_INVALID /args/data/reset"},
		{"no reset", templated(func(n *NumberSequence) { n.Reset = "" }), "SCHEMA_INVALID /args/data/reset"},
		{"no time zone", templated(func(n *NumberSequence) { n.TimeZone = "" }), "SCHEMA_INVALID /args/data/time_zone"},
		{"64 characters", templated(func(n *NumberSequence) { n.Template = strings.Repeat("A", 57) + "{seq:4}" }), "OK"},
		{"65 characters", templated(func(n *NumberSequence) { n.Template = strings.Repeat("A", 58) + "{seq:4}" }), "SCHEMA_INVALID /args/data/template"},
		{"check algorithm", templated(func(n *NumberSequence) { n.CheckAlgorithm = CheckMod11 }), "OK"},
		{"unknown check algorithm", templated(func(n *NumberSequence) { n.CheckAlgorithm = "sscc" }), "SCHEMA_INVALID /args/data/check_algorithm"},
		{"unknown document type", templated(func(n *NumberSequence) { n.DocumentType = "memo" }), "SCHEMA_INVALID /args/data/document_type"},
	} {
		if got := code(save(KindNumberSequence, c.data).Validate()); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

package config

import (
	"testing"
	"time"
)

// A sequence of a prefix and a width is the template prefix{yyyy}-{seq:width} and holds the values
// of width digits (the old Counter.Next: prefix, year, '-' and the zero-padded value, exhausted at
// 10^width).
func TestPrefixAndWidthAreATemplate(t *testing.T) {
	for _, c := range []struct {
		prefix   string
		width    int
		template string
		capacity int64
	}{
		{"QT-", 5, "QT-{yyyy}-{seq:5}", 99999},
		{"7", 4, "7{yyyy}-{seq:4}", 9999},
		{"ABCDEFGHIJKLMNO-", 12, "ABCDEFGHIJKLMNO-{yyyy}-{seq:12}", 999999999999},
		// Widths the contract never admitted hold nothing, as before.
		{"QT-", 0, "QT-{yyyy}-{seq:0}", 0},
		{"QT-", 19, "QT-{yyyy}-{seq:19}", 0},
	} {
		f := (&NumberSequence{DocumentType: "quote", Prefix: c.prefix, Width: c.width, Reset: ResetAnnual, TimeZone: "UTC"}).Format()
		if f.Template != c.template || f.Capacity != c.capacity || f.CheckAlgorithm != "" {
			t.Errorf("%s %d: %+v", c.prefix, c.width, f)
		}
	}
}

func TestTemplateCapacityIsItsSequenceToken(t *testing.T) {
	for template, capacity := range map[string]int64{
		"STMT-{yyyy}{mm}-{seq:5}":   99999,
		"PO-{seq:12}":               999999999999,
		"SC-{yy}-{seq36:4}":         36*36*36*36 - 1,
		"{yyyy}{seq36:12}":          4738381338321616895, // 36^12 - 1, below 2^63
		"INV-{yyyy}-{seq:6}{check}": 999999,
	} {
		f := (&NumberSequence{Template: template, CheckAlgorithm: "luhn"}).Format()
		if f.Template != template || f.Capacity != capacity || f.CheckAlgorithm != "luhn" {
			t.Errorf("%s: %+v", template, f)
		}
	}
}

// What POL decides about a template (number_sequence.go): the tokens a document number may use, one
// sequence token with a capacity, the whole period in the number, the check digit and its algorithm.
func TestTemplateRules(t *testing.T) {
	const template, algorithm = "TEMPLATE_INVALID /args/data/template", "INVALID_KNOWN_VALUE /args/data/check_algorithm"
	for _, c := range []struct{ template, check, want string }{
		{"STMT-{yyyy}{mm}-{seq:5}", "", "OK"},
		{"{yy}{mm}{dd}{seq:4}", "", "OK"},
		{"Q-{yyyy}Q{q}-{seq:4}", "", "OK"},
		{"QT-{yyyy}{q}{mm}-{seq:12}", "", "OK"},
		{"PO-{seq:8}", "", "OK"},
		{"SC-{yy}-{seq36:4}", "", "OK"},
		{"INV-{yyyy}-{seq:6}-{check}", "mod10", "OK"},
		{"{seq:10}{check}", "luhn", "OK"},
		// No sequence token, two, or none with a width POL admits: no counter, no capacity.
		{"QT-{yyyy}", "", template},
		{"QT-{seq:4}-{seq36:4}", "", template},
		{"QT-{seq:4}-{seq:4}", "", template},
		{"QT-{yyyy}-{seq}", "", template},
		{"QT-{yyyy}-{seq:3}", "", template},
		{"QT-{yyyy}-{seq:13}", "", template},
		{"QT-{yyyy}-{seq:004}", "", template},
		{"QT-{yyyy:4}-{seq:4}", "", template},
		{"QT-{yyyy}{yyyy}-{seq:4}", "", template},
		// Tokens of the library POL does not admit, each for its reason.
		{"{type}-{yyyy}-{seq:4}", "", template},
		{"QT-{site}{owner}{region}{le}-{seq:4}", "", template},
		{"QT-{yyyy}{mm}{dd}{hh}{mi}{ss}{ms}-{seq:4}", "", template},
		{"QT-{yyyy}-{seq:4}-{rand:4}", "", template},
		{"QT-{yyyy}-{seqx:6}", "", template},
		{"QT-{yyyy}-{seqx36:6}", "", template},
		{"QT-{fy}-{seq:4}", "", template},
		{"QT-{fyyy}-{seq:4}", "", template},
		// Text a document number cannot hold; braces that are no token are text to the library.
		{"qt-{yyyy}-{seq:4}", "", template},
		{"QT {yyyy} {seq:4}", "", template},
		{"QT_{yyyy}_{seq:4}", "", template},
		{"QT/{yyyy}/{seq:4}", "", template},
		{"报价-{yyyy}-{seq:4}", "", template},
		{"-{yyyy}-{seq:4}", "", template},
		{"QT-{YYYY}-{seq:4}", "", template},
		{"QT-{yyyy}-{seq:4", "", template},
		{"QT-{yyyy}-seq:4}", "", template},
		{"QT-{{yyyy}}-{seq:4}", "", template},
		{"QT-{}-{seq:4}", "", template},
		{"QT-{unknown}-{seq:4}", "", template},
		// A period the number does not state repeats numbers: the first of January 2026 and 2027.
		{"QT-{mm}-{seq:4}", "", template},
		{"QT-{yyyy}{dd}-{seq:4}", "", template},
		{"QT-{mm}{dd}-{seq:4}", "", template},
		{"QT-{q}-{seq:4}", "", template},
		// The check digit.
		{"INV-{check}-{yyyy}-{seq:6}", "mod10", template},
		{"INV-{yyyy}-{seq:6}{check}X", "mod10", template},
		{"INV-{yyyy}-{seq:6}{check}{check}", "mod10", template},
		{"INV-{yyyy}-{seq36:6}{check}", "mod10", template},
		{"INV-{yyyy}-{seq:6}{check}", "", algorithm},
		{"INV-{yyyy}-{seq:6}", "luhn", algorithm},
	} {
		n := &NumberSequence{DocumentType: "invoice", Reset: ResetAnnual, TimeZone: "UTC", Template: c.template, CheckAlgorithm: c.check}
		if got := code(checkNumberTemplate(n)); got != c.want {
			t.Errorf("%s (%s): %s, want %s", c.template, c.check, got, c.want)
		}
	}
	prefixed := &NumberSequence{DocumentType: "invoice", Prefix: "CI-", Width: 5, Reset: ResetAnnual, TimeZone: "UTC", CheckAlgorithm: "luhn"}
	if got := code(checkNumberTemplate(prefixed)); got != algorithm {
		t.Error(got)
	}
	// Validate judges the template of a sequence being saved, after its time zone.
	c := Content{Kind: KindNumberSequence, ValidFrom: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		NumberSequence: &NumberSequence{DocumentType: "invoice", Reset: ResetMonthly, TimeZone: "Asia/Shanghai", Template: "INV-{mm}-{seq:4}"}}
	if got := code(Validate("invoice.seq", c)); got != template {
		t.Error(got)
	}
	c.NumberSequence.TimeZone = "Mars/Olympus_Mons"
	if got := code(Validate("invoice.seq", c)); got != "INVALID_KNOWN_VALUE /args/data/time_zone" {
		t.Error(got)
	}
}

// A template sequence stores neither a prefix nor a width, and a sequence of a prefix and a width
// stores what it always stored (compat_test.go pins its hash).
func TestSequenceShapesAsStored(t *testing.T) {
	from := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	for want, n := range map[string]*NumberSequence{
		`{"document_type":"invoice","reset":"monthly","time_zone":"Asia/Shanghai","template":"INV-{yyyy}{mm}-{seq:5}{check}","check_algorithm":"mod10"}`: {
			DocumentType: "invoice", Reset: ResetMonthly, TimeZone: "Asia/Shanghai", Template: "INV-{yyyy}{mm}-{seq:5}{check}", CheckAlgorithm: "mod10"},
		`{"document_type":"quote","prefix":"QT-","width":5,"reset":"annual","time_zone":"UTC"}`: {
			DocumentType: "quote", Prefix: "QT-", Width: 5, Reset: ResetAnnual, TimeZone: "UTC"},
	} {
		c := Content{Kind: KindNumberSequence, ValidFrom: from, NumberSequence: n}
		raw, err := c.DataJSON()
		if err != nil || string(raw) != want {
			t.Errorf("%s, %v", raw, err)
		}
		back := Content{Kind: KindNumberSequence, ValidFrom: from}
		if err = back.DecodeData(raw); err != nil || *back.NumberSequence != *n {
			t.Errorf("%+v, %v", back.NumberSequence, err)
		}
	}
}

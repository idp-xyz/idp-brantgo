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

func prefixSequence(documentType, prefix string, width int) *NumberSequence {
	return &NumberSequence{DocumentType: documentType, Prefix: prefix, Width: width, Reset: ResetAnnual, TimeZone: "UTC"}
}

func templateSequence(documentType, template string) *NumberSequence {
	return &NumberSequence{DocumentType: documentType, Template: template, TimeZone: "UTC"}
}

// Two formats can form the same document number when their numbers are equally long and some
// character fits both at every position; sequences of one document type with the same template and
// check algorithm number alike and never do. The first three are the shapes the review of S7-10
// found blocking a sequence for the rest of its period.
func TestFormatsThatCanFormTheSameNumber(t *testing.T) {
	mod11 := templateSequence("invoice", "INV-{yyyy}-{seq:5}{check}")
	mod11.CheckAlgorithm = "mod11"
	luhn := templateSequence("invoice", "INV-{yyyy}-{seq:5}{check}")
	luhn.CheckAlgorithm = "luhn"
	shanghai := prefixSequence("quote", "QT-", 5)
	shanghai.TimeZone = "Asia/Shanghai"
	for _, c := range []struct {
		name string
		a, b *NumberSequence
		want bool
	}{
		{"base 10 to base 36 at one width: PO-0800 is the 800th and the 10368th",
			templateSequence("purchase_order", "PO-{seq:4}"), templateSequence("purchase_order", "PO-{seq36:4}"), true},
		{"two sequences of one type, one month, base 10 and 36",
			templateSequence("order", "SC-{yyyy}{mm}-{seq:4}"), templateSequence("order", "SC-{yyyy}{mm}-{seq36:4}"), true},
		{"a prefix sequence and a template that spells one of its years",
			prefixSequence("quote", "QT-", 6), templateSequence("quote", "QT-2026-{seq:6}"), true},
		{"two document types with one prefix and width (what main allowed)",
			prefixSequence("invoice", "INV-", 5), prefixSequence("proforma_invoice", "INV-", 5), true},
		{"two document types with one template",
			templateSequence("invoice", "INV-{yyyy}{mm}-{seq:5}"), templateSequence("proforma_invoice", "INV-{yyyy}{mm}-{seq:5}"), true},
		{"a prefix sequence and the template that says the same, of another type",
			prefixSequence("invoice", "INV-", 5), templateSequence("packing_list", "INV-{yyyy}-{seq:5}"), true},
		{"a year and a month where the other has six digits of a counter",
			templateSequence("invoice", "S{yyyy}{mm}{seq:4}"), templateSequence("invoice", "S{seq:10}"), true},
		// Cautious: these two share a counter, so their counter digits never repeat; they are kept
		// apart all the same, since a number that checks one way or the other cannot be verified.
		{"one template, two check algorithms", mod11, luhn, true},
		{"yearly and monthly of one length: 2026-10 is a month and a counter",
			templateSequence("quote", "Q{yyyy}{seq:6}"), templateSequence("quote", "Q{yyyy}{mm}{seq:4}"), true},

		{"the same sequence in another time zone (a new revision)", prefixSequence("quote", "QT-", 5), shanghai, false},
		{"one type, the prefix shape and the template that says the same",
			prefixSequence("quote", "QT-", 5), templateSequence("quote", "QT-{yyyy}-{seq:5}"), false},
		{"one type, one template, side by side", templateSequence("order", "SC-{yy}{mm}-{seq36:4}"), templateSequence("order", "SC-{yy}{mm}-{seq36:4}"), false},
		{"another width", prefixSequence("quote", "QT-", 5), prefixSequence("quote", "QT-", 6), false},
		{"another width of base 36", templateSequence("purchase_order", "PO-{seq:4}"), templateSequence("purchase_order", "PO-{seq36:5}"), false},
		{"another literal", prefixSequence("invoice", "INV-", 5), prefixSequence("proforma_invoice", "PI-", 6), false},
		{"another literal of the same length", prefixSequence("invoice", "CI-", 5), prefixSequence("proforma_invoice", "PI-", 5), false},
		{"a hyphen where the other has a digit", templateSequence("invoice", "S{yyyy}-{seq:4}"), templateSequence("invoice", "S{yyyy}{seq:5}"), false},
		{"a letter where the other has a digit", templateSequence("invoice", "S{yyyy}M{seq:4}"), templateSequence("invoice", "S{yyyy}{seq:5}"), false},
		{"a quarter is 1 to 4", templateSequence("invoice", "S{yyyy}{q}{seq:4}"), templateSequence("packing_list", "S{yyyy}9{seq:4}"), false},
		{"a month begins with 0 or 1", templateSequence("invoice", "S{yyyy}{mm}{seq:4}"), templateSequence("packing_list", "S{yyyy}20{seq:4}"), false},
		{"a day begins with 0 to 3", templateSequence("invoice", "S{yy}{mm}{dd}{seq:4}"), templateSequence("packing_list", "S{yy}{mm}40{seq:4}"), false},
		{"X is a check character of mod 11 only", templateSequence("packing_list", "INV-{yyyy}-{seq:5}X"), luhn, false},
		{"a stored format POL would not admit collides with nothing", templateSequence("quote", "QT-{type}-{seq:4}"), templateSequence("order", "QT-{type}-{seq:4}"), false},
	} {
		if got := CanCollide(c.a, c.b); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if got := CanCollide(c.b, c.a); got != c.want {
			t.Errorf("%s, the other way round: %v, want %v", c.name, got, c.want)
		}
	}
	if !CanCollide(templateSequence("packing_list", "INV-{yyyy}-{seq:5}X"), mod11) {
		t.Error("mod 11 can end in X")
	}
	if prefixSequence("quote", "QT-", 5).FormatMember() != "prefix" || mod11.FormatMember() != "template" {
		t.Error("the member that states the format")
	}
	for text, want := range map[string]bool{"QT-2026-00001": true, "QT-9999-99999": true, "QT-2026-0001": false, "QT-2026-0000A": false,
		"QX-2026-00001": false, "QT-2026+00001": false} {
		if got := prefixSequence("quote", "QT-", 5).CanForm(text); got != want {
			t.Errorf("CanForm(%s) = %v", text, got)
		}
	}
}

// The content hash of a published prefix sequence is what the code before templates computed: the
// three revisions the code of main 3361089 stored (internal/bootstrap/testdata/
// pol_numbers_before_s710.sql holds their rows with these hashes), hashed again from their content
// by today's code. A snapshot or a downstream document that binds a sequence by its hash still
// finds it.
func TestPublishedPrefixSequencesHashAsStored(t *testing.T) {
	from := time.Date(2026, 12, 2, 8, 16, 49, 0, time.UTC)
	for want, c := range map[string]struct {
		n    NumberSequence
		data string
	}{
		"79a61404814e42672decb89de542d15b6789e6a2daf6f64e248a1ba70e81192a": {
			NumberSequence{DocumentType: "quote", Prefix: "QT-", Width: 6, Reset: "annual", TimeZone: "Asia/Shanghai"},
			`{"reset": "annual", "width": 6, "prefix": "QT-", "time_zone": "Asia/Shanghai", "document_type": "quote"}`},
		"b375e61f34de6deb4108ca748dbc589c0f9d20a29402d4beabc8cfbd82d3823d": {
			NumberSequence{DocumentType: "invoice", Prefix: "CI-", Width: 4, Reset: "annual", TimeZone: "UTC"},
			`{"reset": "annual", "width": 4, "prefix": "CI-", "time_zone": "UTC", "document_type": "invoice"}`},
		"8a883902fe276fefb89aa8d35c380c37bbde1e74541af92d30467c9c2d930073": {
			NumberSequence{DocumentType: "purchase_order", Prefix: "PO-2-", Width: 12, Reset: "annual", TimeZone: "America/Los_Angeles"},
			`{"reset": "annual", "width": 12, "prefix": "PO-2-", "time_zone": "America/Los_Angeles", "document_type": "purchase_order"}`},
	} {
		content := Content{Kind: KindNumberSequence, ValidFrom: from, NumberSequence: &c.n}
		if got, err := content.Hash(); err != nil || got != want {
			t.Errorf("%s hashes to %s (%v), stored as %s", c.n.Prefix, got, err, want)
		}
		// The stored jsonb, as PostgreSQL prints it, decodes to the same content and hash.
		back := Content{Kind: KindNumberSequence, ValidFrom: from}
		if err := back.DecodeData([]byte(c.data)); err != nil || *back.NumberSequence != c.n {
			t.Errorf("%s decodes to %+v (%v)", c.data, back.NumberSequence, err)
		}
		if got, _ := back.Hash(); got != want {
			t.Errorf("%s read back hashes to %s", c.n.Prefix, got)
		}
	}
}

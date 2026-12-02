package application

import (
	"context"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/docnumber"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
)

// The standard rule of every document type in the catalogue is one a company can save and publish:
// the contract admits it, the domain and the numbering library accept it with the reset the
// catalogue states, and no two standards can form the same number (config.CanCollide, the rule a
// publication is judged by), so a company that adopts the whole scheme publishes all of it.
func TestEveryStandardRuleIsPublishableAndNoTwoCollide(t *testing.T) {
	var all []*config.NumberSequence
	for _, d := range api.DocumentTypes() {
		data := api.NumberSequence{DocumentType: d.Code, Template: d.StandardTemplate, Reset: d.StandardReset, TimeZone: "Asia/Shanghai"}
		cmd := api.SaveDraft{IdempotencyKey: "k1", Kind: api.KindNumberSequence, ConfigID: "number." + d.Code, ValidFrom: "2026-12-02T00:00:00Z",
			Data: api.ConfigData{NumberSequence: &data}}
		if err := cmd.Validate(); err != nil {
			t.Errorf("%s: the contract refuses its standard: %v", d.Code, err)
		}
		n := config.NumberSequence(data)
		c := config.Content{Kind: config.KindNumberSequence, ValidFrom: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), NumberSequence: &n}
		if err := config.Validate(cmd.ConfigID, c); err != nil {
			t.Errorf("%s: %v", d.Code, err)
		}
		if err := docnumber.Check(context.Background(), &n); err != nil {
			t.Errorf("%s: the library refuses its standard: %v", d.Code, err)
		}
		all = append(all, &n)
	}
	pairs := 0
	for i, a := range all {
		for _, b := range all[i+1:] {
			if pairs++; config.CanCollide(a, b) {
				t.Errorf("the standards of %s and %s can form the same number", a.DocumentType, b.DocumentType)
			}
		}
	}
	if pairs != 325 {
		t.Fatalf("%d pairs", pairs)
	}
}

// The catalogue joined with a company's sequences: a sequence belongs to the type of its active
// revision and to the type of its draft; a type without one gets the standard draft, saved as
// number.<code> — a new configuration, the one whose revisions all ended at its root version, or
// the next free ID when that one holds something else — in the company's time zone; and without a
// time zone nothing is proposed.
func TestDocumentTypeStates(t *testing.T) {
	now := time.Date(2026, 12, 2, 4, 5, 6, 789000000, time.UTC)
	at := func(day int) *time.Time {
		v := time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC)
		return &v
	}
	rows := []postgres.SequenceRow{
		{ID: "legacy.po", RootVersion: 4},      // every revision ended: not a sequence of any type
		{ID: "number.invoice", RootVersion: 3}, // retired: the standard of invoice is saved on it again
		{ID: "number.packing_list", RootVersion: 2, Revision: 1, Status: "active", DocumentType: "claim", ValidFrom: at(1)}, // holds another type
		{ID: "quote.seq", RootVersion: 5, Revision: 2, Status: "active", DocumentType: "quote", ValidFrom: at(1)},
		{ID: "quote.seq", RootVersion: 5, Revision: 3, Status: "working", DocumentType: "quote", ValidFrom: at(9)},
		{ID: "quote.seq.2", RootVersion: 2, Revision: 1, Status: "active", DocumentType: "quote", ValidFrom: at(3)},                    // published, valid from tomorrow
		{ID: "quote.seq.3", RootVersion: 2, Revision: 1, Status: "active", DocumentType: "quote", ValidFrom: at(1), ValidUntil: at(2)}, // expired
		{ID: "rfq.seq", RootVersion: 1, Revision: 1, Status: "working", DocumentType: "rfq", ValidFrom: at(1)},
		{ID: "x.seq", RootVersion: 7, Revision: 4, Status: "active", DocumentType: "order", ValidFrom: at(1)},
		{ID: "x.seq", RootVersion: 7, Revision: 5, Status: "working", DocumentType: "proforma_invoice", ValidFrom: at(1)}, // a draft that changes the type
	}
	states := map[string]api.DocumentTypeState{}
	var order []string
	for _, s := range documentTypeStates(rows, "Asia/Shanghai", now) {
		states[s.Code] = s
		order = append(order, s.Code)
	}
	if len(order) != 26 || order[0] != "quote" || order[25] != "claim" {
		t.Fatalf("%v", order)
	}
	for code, want := range map[string][]api.SequenceState{
		"quote": {{ConfigID: "quote.seq", RootVersion: 5, ActiveRevision: 2, InForce: true, WorkingRevision: 3},
			{ConfigID: "quote.seq.2", RootVersion: 2, ActiveRevision: 1}, {ConfigID: "quote.seq.3", RootVersion: 2, ActiveRevision: 1}},
		"rfq":              {{ConfigID: "rfq.seq", RootVersion: 1, WorkingRevision: 1}},
		"order":            {{ConfigID: "x.seq", RootVersion: 7, ActiveRevision: 4, InForce: true}},
		"proforma_invoice": {{ConfigID: "x.seq", RootVersion: 7, WorkingRevision: 5}},
		"claim":            {{ConfigID: "number.packing_list", RootVersion: 2, ActiveRevision: 1, InForce: true}},
		"invoice":          nil,
	} {
		if got := states[code]; !slices.Equal(got.Sequences, want) || (got.StandardDraft != nil) != (want == nil) {
			t.Errorf("%s: %+v, standard draft %+v", code, got.Sequences, got.StandardDraft)
		}
	}
	if q := states["quote"]; !q.Numbered || !slices.Equal(q.NumberedBy, []string{"quote.activate", "quote.replace"}) || q.Name != "报价" || q.Context != "trd" ||
		q.StandardTemplate != "QT-{yyyy}-{seq:6}" || q.StandardReset != api.ResetAnnual || states["claim"].Numbered {
		t.Errorf("%+v", q)
	}
	drafts := 0
	for code, s := range states {
		d := s.StandardDraft
		if d == nil {
			continue
		}
		drafts++
		id, expected := "number."+code, int64(0)
		switch code {
		case "invoice":
			expected = 3
		case "packing_list":
			id = "number.packing_list.2"
		}
		want := api.StandardDraft{Kind: api.KindNumberSequence, ID: id, ExpectedVersion: expected, ValidFrom: time.Date(2026, 12, 2, 4, 5, 6, 0, time.UTC),
			Data: api.NumberSequence{DocumentType: code, Template: s.StandardTemplate, Reset: s.StandardReset, TimeZone: "Asia/Shanghai"}}
		if *d != want {
			t.Errorf("%s: %+v, want %+v", code, *d, want)
		}
	}
	if drafts != 21 {
		t.Fatalf("%d standard drafts", drafts)
	}
	// Without the company's time zone nothing is proposed: a standard counts its periods in it.
	for _, s := range documentTypeStates(rows, "", now) {
		if s.StandardDraft != nil {
			t.Fatalf("%s is proposed without a time zone", s.Code)
		}
	}
}

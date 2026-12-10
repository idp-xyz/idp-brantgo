package application

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/docnumber"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
	"go.idp.xyz/idp-brant/internal/kernel"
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
// revision and to the type of its draft, and one whose revisions all ended to the type of its
// latest revision; within a type the one in force comes first, then one published and not in
// force, then drafts, then the ended; the sequence in force carries what it produces. A type with
// no sequence in force, published or drafted gets the standard draft, saved as number.<code> — a new
// configuration, the one whose revisions all ended at its root version, or the next free ID when
// that one holds something else — in the company's time zone; and without a time zone nothing is
// proposed.
func TestDocumentTypeStates(t *testing.T) {
	now := time.Date(2026, 12, 2, 4, 5, 6, 789000000, time.UTC)
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	rev := func(number int64, status config.Status, documentType string, from, until time.Time) *config.Revision {
		r := &config.Revision{Number: number, Status: status, Content: config.Content{Kind: config.KindNumberSequence, ValidFrom: from, ValidUntil: until,
			NumberSequence: &config.NumberSequence{DocumentType: documentType, Prefix: "X-", Width: 5, Reset: config.ResetAnnual, TimeZone: "UTC"}}}
		if status != config.Working && status != config.Discarded {
			r.Publication = &config.Publication{At: from}
		}
		return r
	}
	root := func(id string, version, last int64, revisions ...*config.Revision) postgres.SequenceRoot {
		r := postgres.SequenceRoot{ID: id, RootVersion: version, LastRevision: last}
		for _, v := range revisions {
			switch v.Status {
			case config.Active:
				r.Active = v
			case config.Working:
				r.Working = v
			}
			if v.Number == last {
				r.Last = v
			}
		}
		return r
	}
	var none time.Time
	roots := []postgres.SequenceRoot{
		root("legacy.po", 4, 2, rev(2, config.Retired, "purchase_order", day(1), none)),                                             // ended
		root("number.invoice", 3, 1, rev(1, config.Retired, "invoice", day(1), none)),                                               // ended: its ID takes the standard again
		root("number.packing_list", 2, 1, rev(1, config.Active, "claim", day(1), none)),                                             // holds another type
		root("quote.old", 3, 1, rev(1, config.Discarded, "quote", day(1), none)),                                                    // a draft that was discarded
		root("quote.seq", 5, 3, rev(2, config.Active, "quote", day(1), none), rev(3, config.Working, "quote", day(9), none)),        // in force, with a draft
		root("quote.seq.2", 2, 1, rev(1, config.Active, "quote", day(3), none)),                                                     // published, valid from tomorrow
		root("quote.seq.3", 2, 1, rev(1, config.Active, "quote", day(1), day(2))),                                                   // published, expired
		root("quote.seq.4", 1, 1, rev(1, config.Working, "quote", day(1), none)),                                                    // a draft
		root("rfq.seq", 1, 1, rev(1, config.Working, "rfq", day(1), none)),                                                          // a draft only
		root("x.seq", 7, 5, rev(4, config.Active, "order", day(1), none), rev(5, config.Working, "proforma_invoice", day(1), none)), // a draft that changes the type
	}
	produced := &api.CurrentRule{Revision: 2, Template: "X-{yyyy}-{seq:5}", Reset: api.ResetAnnual, TimeZone: "UTC", Period: "2026", LastValue: 7,
		Next: &api.NextNumber{Number: "X-2026-00008", Value: 8}}
	current := map[string]*api.CurrentRule{"quote.seq": produced, "quote.seq.2": {Revision: 1}} // one not in force is never shown as current
	// The verdict of a draft's publication goes to the row of the type the draft is of.
	refused := &api.DraftPublication{Revision: 5, PublicationRefusal: &api.Refusal{Code: api.CodeConfigExpired, Path: "/args/revision"}}
	verdicts := map[string]*api.DraftPublication{"x.seq": refused, "rfq.seq": {Revision: 1}}
	states := map[string]api.DocumentTypeState{}
	var order []string
	for _, s := range documentTypeStates(roots, current, verdicts, "Asia/Shanghai", now) {
		states[s.Code] = s
		order = append(order, s.Code)
	}
	if len(order) != 26 || order[0] != "quote" || order[25] != "claim" {
		t.Fatalf("%v", order)
	}
	for code, want := range map[string][]api.SequenceState{
		"quote": {
			{ConfigID: "quote.seq", RootVersion: 5, State: api.SequenceInForce, ActiveRevision: 2, InForce: true, WorkingRevision: 3, LastRevision: 3, LastStatus: "working", Current: produced},
			{ConfigID: "quote.seq.2", RootVersion: 2, State: api.SequenceActive, ActiveRevision: 1, LastRevision: 1, LastStatus: "active"},
			{ConfigID: "quote.seq.3", RootVersion: 2, State: api.SequenceActive, ActiveRevision: 1, LastRevision: 1, LastStatus: "active"},
			{ConfigID: "quote.seq.4", RootVersion: 1, State: api.SequenceDraft, WorkingRevision: 1, LastRevision: 1, LastStatus: "working"},
			{ConfigID: "quote.old", RootVersion: 3, State: api.SequenceEnded, LastRevision: 1, LastStatus: "discarded"}},
		"rfq":              {{ConfigID: "rfq.seq", RootVersion: 1, State: api.SequenceDraft, WorkingRevision: 1, LastRevision: 1, LastStatus: "working", Draft: verdicts["rfq.seq"]}},
		"order":            {{ConfigID: "x.seq", RootVersion: 7, State: api.SequenceInForce, ActiveRevision: 4, InForce: true, LastRevision: 5, LastStatus: "working"}},
		"proforma_invoice": {{ConfigID: "x.seq", RootVersion: 7, State: api.SequenceDraft, WorkingRevision: 5, LastRevision: 5, LastStatus: "working", Draft: refused}},
		"claim":            {{ConfigID: "number.packing_list", RootVersion: 2, State: api.SequenceInForce, ActiveRevision: 1, InForce: true, LastRevision: 1, LastStatus: "active"}},
		"invoice":          {{ConfigID: "number.invoice", RootVersion: 3, State: api.SequenceEnded, LastRevision: 1, LastStatus: "retired"}},
		"purchase_order":   {{ConfigID: "legacy.po", RootVersion: 4, State: api.SequenceEnded, LastRevision: 2, LastStatus: "retired"}},
		"packing_list":     nil,
	} {
		if got := states[code]; !slices.Equal(got.Sequences, want) {
			t.Errorf("%s: %+v", code, got.Sequences)
		}
	}
	if q := states["quote"]; !q.Numbered || !slices.Equal(q.NumberedBy, []string{"quote.activate", "quote.replace"}) || q.Name != "报价" || q.Context != "trd" ||
		q.StandardTemplate != "QT-{yyyy}-{seq:6}" || q.StandardReset != api.ResetAnnual ||
		!slices.Equal(states["sales_statement"].NumberedBy, []string{"settlement.confirm"}) || !states["sales_statement"].Numbered {
		t.Errorf("%+v", q)
	}
	// The sequence a number.issue that names none uses (S7-12) is the one the catalogue states as in
	// force for the type: one for order and claim here; none for a type whose sequences are drafts,
	// ended, expired or not yet valid; and a refusal that names them when there are several.
	for documentType, want := range map[string]string{"order": "x.seq 4", "claim": "number.packing_list 1", "quote": "quote.seq 2",
		"rfq": api.CodeConfigNotActive, "invoice": api.CodeConfigNotActive, "purchase_order": api.CodeConfigNotActive, "proforma_invoice": api.CodeConfigNotActive} {
		key, found, err := sequenceInForce(roots, documentType, now)
		got := key.ConfigID + " " + strconv.FormatInt(key.Revision, 10)
		if rej, ok := kernel.AsRejection(err); ok {
			if got = rej.Code; found != nil || rej.Fields[0].Path != "/args/document_type" || !strings.Contains(rej.Fields[0].Reason, "document type "+documentType) {
				t.Errorf("%s: %+v", documentType, rej)
			}
		} else if found == nil || found.Number != key.Revision || key.Kind != api.KindNumberSequence {
			t.Errorf("%s: %+v, %+v", documentType, key, found)
		}
		if got != want {
			t.Errorf("the sequence in force for %s: %s, want %s", documentType, got, want)
		}
		var listed []string
		for _, q := range states[documentType].Sequences {
			if q.InForce {
				listed = append(listed, q.ConfigID+" "+strconv.FormatInt(q.ActiveRevision, 10))
			}
		}
		if (len(listed) == 1) != (err == nil) || (err == nil && listed[0] != got) {
			t.Errorf("%s: the catalogue states %v in force, the issue would use %s", documentType, listed, got)
		}
	}
	two := append(slices.Clone(roots), root("quote.seq.9", 2, 1, rev(1, config.Active, "quote", day(1), none)))
	_, _, err := sequenceInForce(two, "quote", now)
	if rej, _ := kernel.AsRejection(err); rej == nil || rej.Code != api.CodeBusinessKeyConflict || rej.Fields[0].Path != "/args/document_type" ||
		rej.Fields[0].Reason != "This company has 2 numbering rules in force for 报价 (document type quote); retire all but one in 设置 › 单据编号: quote.seq revision 2, quote.seq.9 revision 1" {
		t.Fatalf("two sequences in force: %+v", rej)
	}
	// A document type has one rule: a candidate is refused while another configuration holds a
	// published revision of its type, in force or not; its own configuration's revisions, drafts,
	// ended revisions and other types' rules do not count.
	var published []postgres.Stored
	for _, r := range two {
		for _, v := range []*config.Revision{r.Active, r.Last} {
			if v != nil && v.Status != config.Working && v.Status != config.Discarded {
				published = append(published, postgres.Stored{Key: postgres.Key{Kind: api.KindNumberSequence, ConfigID: r.ID, Revision: v.Number}, Rev: v})
			}
		}
	}
	for want, c := range map[string]struct{ id, documentType string }{
		"quote.seq 2":           {"quote.new", "quote"},
		"quote.seq.2 1":         {"quote.seq", "quote"},     // its own revisions do not count; another's, published and not yet valid, does
		"number.packing_list 1": {"claim.new", "claim"},     // a rule under an ID that names another type
		"":                      {"invoice.new", "invoice"}, // only a retired rule
		" ":                     {"rfq.seq", "rfq"},         // only its own draft
		"x.seq 4":               {"order.new", "order"},
		"  ":                    {"x.seq", "order"},
	} {
		key, err := soleRule(published, &config.NumberSequence{DocumentType: c.documentType}, c.id)
		got := ""
		if key != nil {
			got = key.ConfigID + " " + strconv.FormatInt(key.Revision, 10)
		}
		rej, refused := kernel.AsRejection(err)
		if got != strings.TrimSpace(want) || refused != (key != nil) || (refused && (rej.Code != api.CodeBusinessKeyConflict || rej.Fields[0].Path != "/args/data/document_type" ||
			!strings.Contains(rej.Fields[0].Reason, "is numbered by "+key.ConfigID+" revision "))) {
			t.Errorf("a rule of %s published as %s: stands %q (%v), want %q", c.documentType, c.id, got, err, want)
		}
	}
	// A standard is offered where no sequence is in force, published or drafted: also where the only
	// ones ended.
	drafts := 0
	for code, s := range states {
		d := s.StandardDraft
		if waits := slices.ContainsFunc(s.Sequences, func(q api.SequenceState) bool { return q.State != api.SequenceEnded }); waits == (d != nil) {
			t.Errorf("%s: sequences %+v, standard draft %+v", code, s.Sequences, d)
		}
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
	for _, s := range documentTypeStates(roots, current, nil, "", now) {
		if s.StandardDraft != nil {
			t.Fatalf("%s is proposed without a time zone", s.Code)
		}
	}
}

// The instant a revision's preview forms its numbers for: now while it is valid, the start of its
// validity when that has not begun, and none when it will never issue again.
func TestNumbersInstant(t *testing.T) {
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	march := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		status      config.Status
		from, until time.Time
		want        time.Time
	}{
		"a draft valid now":             {config.Working, now.Add(-time.Hour), time.Time{}, now},
		"a draft valid from now":        {config.Working, now, time.Time{}, now},
		"a draft valid from March":      {config.Working, march, time.Time{}, march},
		"published, valid from March":   {config.Active, march, march.AddDate(1, 0, 0), march},
		"published, valid until now":    {config.Active, now.Add(-time.Hour), now, time.Time{}},
		"a draft whose validity ended":  {config.Working, now.AddDate(-1, 0, 0), now.Add(-time.Hour), time.Time{}},
		"retired":                       {config.Retired, now.Add(-time.Hour), time.Time{}, time.Time{}},
		"superseded":                    {config.Superseded, now.Add(-time.Hour), time.Time{}, time.Time{}},
		"discarded, valid from March":   {config.Discarded, march, time.Time{}, time.Time{}},
		"published, valid a second ago": {config.Active, now.Add(-time.Second), time.Time{}, now},
	} {
		got, ok := numbersInstant(&config.Revision{Status: c.status, Content: config.Content{ValidFrom: c.from, ValidUntil: c.until}}, now)
		if ok != !c.want.IsZero() || !got.Equal(c.want) {
			t.Errorf("%s: %s, %v; want %s", name, got, ok, c.want)
		}
	}
}

package application

import (
	"context"
	"errors"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/docnumber"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of the workbench's 单据编号 page (api/numbering.go), each audited under pol.read. They
// decide nothing of their own: what a rule would issue is nextNumber's answer, what number.issue
// asks of a revision is issuable's, and whether a publication would be refused is formatCollision's,
// the functions the commands decide with.
const (
	CommandListDocumentTypes = "document_type.list"
	CommandPreviewNumber     = "number_sequence.preview"
	CommandListCounters      = "number_counter.list"
	CommandListIssuedNumbers = "issued_number.list"
)

// refusal states a rejection as a read's member; nil for no rejection.
func refusal(err error) *api.Refusal {
	rej, ok := kernel.AsRejection(err)
	if !ok {
		return nil
	}
	return &api.Refusal{Code: rej.Code, Path: rej.Fields[0].Path, Reason: rej.Fields[0].Reason}
}

// DocumentTypeScheme returns the catalogue of document types with the company's sequences of each
// and, for a type that has none, the draft that adopts the standard rule.
func (s Service) DocumentTypeScheme(ctx context.Context) (api.DocumentTypeScheme, error) {
	var out api.DocumentTypeScheme
	err := s.Ledger.Read(ctx, CommandListDocumentTypes, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		zone, err := companyTimeZone(ctx, exec, sc, now)
		if err != nil {
			return err
		}
		rows, err := postgres.NumberSequences(ctx, exec, sc)
		if err != nil {
			return err
		}
		out = api.DocumentTypeScheme{At: now, TimeZone: zone, DocumentTypes: documentTypeStates(rows, zone, now)}
		return nil
	})
	return out, err
}

// companyTimeZone returns the time zone of the company's profile in force at now: the
// company_profile whose ID is the company's (as CNX reads the company's profile), or "".
func companyTimeZone(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, now time.Time) (string, error) {
	root, err := postgres.LoadRoot(ctx, exec, sc, api.KindCompanyProfile, string(sc.Company), false)
	if err != nil || root == nil || config.InForce(root.Active, now) != nil {
		return "", err
	}
	return root.Active.Content.CompanyProfile.TimeZone, nil
}

// documentTypeStates joins the catalogue with the company's number sequences (rows, in ID order).
// A sequence belongs to the type of its active revision and to the type of its draft. A type none
// belongs to gets the standard draft, when the company's time zone is known.
func documentTypeStates(rows []postgres.SequenceRow, zone string, now time.Time) []api.DocumentTypeState {
	versions, held := map[string]int64{}, map[string]bool{}
	sequences := map[string][]api.SequenceState{}
	for _, r := range rows {
		versions[r.ID] = r.RootVersion
		if r.Revision == 0 {
			continue
		}
		held[r.ID] = true
		of := sequences[r.DocumentType]
		if n := len(of); n == 0 || of[n-1].ConfigID != r.ID {
			of = append(of, api.SequenceState{ConfigID: r.ID, RootVersion: r.RootVersion})
		}
		state := &of[len(of)-1]
		switch config.Status(r.Status) {
		case config.Active:
			state.ActiveRevision = r.Revision
			state.InForce = r.ValidFrom != nil && kernel.ValidityInterval{From: *r.ValidFrom, Until: until(r.ValidUntil)}.Contains(now)
		case config.Working:
			state.WorkingRevision = r.Revision
		}
		sequences[r.DocumentType] = of
	}
	out := make([]api.DocumentTypeState, 0, len(api.DocumentTypes()))
	for _, t := range api.DocumentTypes() {
		state := api.DocumentTypeState{Code: t.Code, Name: t.Name, Context: t.Context, Commands: t.Commands, NumberedBy: t.NumberedBy,
			Numbered: len(t.NumberedBy) > 0, StandardTemplate: t.StandardTemplate, StandardReset: t.StandardReset,
			Sequences: sequences[t.Code]}
		if len(state.Sequences) == 0 && zone != "" {
			id, expected := standardID(t.Code, versions, held)
			state.StandardDraft = &api.StandardDraft{Kind: api.KindNumberSequence, ID: id, ExpectedVersion: expected, ValidFrom: now.Truncate(time.Second),
				Data: api.NumberSequence{DocumentType: t.Code, Template: t.StandardTemplate, Reset: t.StandardReset, TimeZone: zone}}
		}
		out = append(out, state)
	}
	return out
}

func until(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// standardID chooses the configuration the standard rule of a document type is saved as:
// number.<code>, at expected version 0 when it does not exist and at its root version when all its
// revisions ended (a sequence that was retired, or a draft that was discarded); when it holds an
// active revision or a draft, of another document type or it would be listed, number.<code>.2 and
// so on.
func standardID(code string, versions map[string]int64, held map[string]bool) (string, int64) {
	id := "number." + code
	for n := 2; held[id]; n++ {
		id = "number." + code + "." + strconv.Itoa(n)
	}
	return id, versions[id]
}

// PreviewNumber returns what a stored revision of a number sequence produces at the instant of the
// read, and whether its publication would be refused for a collision.
func (s Service) PreviewNumber(ctx context.Context, id string, revision int64) (api.NumberPreview, error) {
	var out api.NumberPreview
	err := s.Ledger.Read(ctx, CommandPreviewNumber, api.ObjectID(api.KindNumberSequence, id), func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		if !api.ValidConfigID(id) || revision < 1 {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		key := postgres.Key{Kind: api.KindNumberSequence, ConfigID: id, Revision: revision}
		rev, err := postgres.LoadRevision(ctx, exec, sc, key)
		if err != nil {
			return err
		}
		if rev == nil {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		n := rev.Content.NumberSequence
		format, err := docnumber.Compile(n)
		if err != nil {
			return err
		}
		template, check := format.Template()
		out = api.NumberPreview{Sequence: api.ConfigRef(key), Status: string(rev.Status), DocumentType: n.DocumentType, Template: template,
			CheckAlgorithm: check, Reset: format.Reset(), TimeZone: n.TimeZone, Capacity: format.Capacity(), At: now, Period: format.Period(now),
			SequenceRefusal: refusal(issuable(rev, now))}
		// What the next issue forms, from the counter as it stands.
		if out.Next, out.NextRefusal, out.LastValue, err = s.previewNext(ctx, exec, sc, format, n.DocumentType, now); err != nil {
			return err
		}
		if out.LastNumber, err = format.Number(ctx, sc, now, func(context.Context, string) (int64, error) { return format.Capacity(), nil }); err != nil {
			return err
		}
		if begins, ok := format.NextPeriod(now); ok {
			next := &api.NextPeriod{Period: format.Period(begins), BeginsAt: begins, BeginsAtLocal: begins.In(format.Zone()).Format(time.RFC3339)}
			if next.First, next.FirstRefusal, _, err = s.previewNext(ctx, exec, sc, format, n.DocumentType, begins); err != nil {
				return err
			}
			out.NextPeriod = next
		}
		// Whether config.publish would refuse the draft for another format's numbers.
		if rev.Status == config.Working {
			other, err := formatCollision(ctx, exec, sc, n, id, revision)
			if other == nil && err != nil {
				return err
			}
			if other != nil {
				ref := api.ConfigRef(*other)
				out.PublicationRefusal, out.CollidesWith = refusal(err), &ref
			}
		}
		return nil
	})
	return out, err
}

// previewNext is what number.issue would form at the instant at for a sequence of documentType:
// nextNumber on the counter of at's period, read without a lock and stored nowhere. It returns the
// number, or the refusal for want of one, and the counter's value before.
func (s Service) previewNext(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, format *docnumber.Sequence, documentType string,
	at time.Time) (*api.NextNumber, *api.Refusal, int64, error) {
	counter, err := postgres.ReadCounter(ctx, exec, sc, documentType, format.Period(at))
	if err != nil {
		return nil, nil, 0, err
	}
	last := counter.Last
	number, skipped, err := nextNumber(ctx, exec, sc, format, counter, at, s.NumberSkips)
	if r := refusal(err); r != nil {
		return nil, r, last, nil
	}
	if err != nil {
		return nil, nil, last, err
	}
	next := &api.NextNumber{Number: number, Value: counter.Last}
	if skipped != nil {
		next.SkippedValues, next.SkippedForSequence = skipped.values, skipped.holder
	}
	return next, nil, last, nil
}

// refuseQuery audits a list query that failed validation under command and returns its rejection.
func (s Service) refuseQuery(ctx context.Context, command string, validation error) error {
	if rej, ok := kernel.AsRejection(validation); ok {
		if err := s.Ledger.AuditRejected(ctx, command, "", rej.Code); err != nil {
			return errors.Join(validation, err)
		}
	}
	return validation
}

// ListCounters returns a page of the company's counters, most recently used first.
func (s Service) ListCounters(ctx context.Context, q api.CounterQuery) (api.CounterPage, error) {
	if err := q.Validate(); err != nil {
		return api.CounterPage{}, s.refuseQuery(ctx, CommandListCounters, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	var rows []postgres.CounterRow
	err := s.Ledger.Read(ctx, CommandListCounters, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		var err error
		rows, err = postgres.ListCounters(ctx, exec, scope(ctx), q.DocumentType, listquery.Sight{After: pos, Limit: size + 1})
		return err
	})
	if err != nil {
		return api.CounterPage{}, err
	}
	out := api.CounterPage{Counters: []api.CounterState{}}
	if len(rows) > size {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].DocumentType + ":" + rows[size-1].Period}.String()
	}
	for _, r := range rows {
		out.Counters = append(out.Counters, api.CounterState(r))
	}
	return out, nil
}

// ListIssuedNumbers returns a page of the company's issued numbers, most recently issued first.
func (s Service) ListIssuedNumbers(ctx context.Context, q api.IssuedNumberQuery) (api.IssuedNumberPage, error) {
	if err := q.Validate(); err != nil {
		return api.IssuedNumberPage{}, s.refuseQuery(ctx, CommandListIssuedNumbers, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	var rows []postgres.IssuedRow
	err := s.Ledger.Read(ctx, CommandListIssuedNumbers, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		var err error
		rows, err = postgres.ListIssued(ctx, exec, scope(ctx), postgres.IssuedFilter{Number: q.Number, DocumentType: q.DocumentType,
			BusinessRef: q.BusinessRef, Period: q.Period, SequenceID: q.SequenceID}, listquery.Sight{After: pos, Limit: size + 1})
		return err
	})
	if err != nil {
		return api.IssuedNumberPage{}, err
	}
	out := api.IssuedNumberPage{Numbers: []api.IssuedNumber{}}
	if len(rows) > size {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].IssuedAt, ID: rows[size-1].Number}.String()
	}
	for _, r := range rows {
		out.Numbers = append(out.Numbers, api.IssuedNumber{Number: r.Number, DocumentType: r.DocumentType, Period: r.Period, Value: r.Value,
			BusinessRef: r.BusinessRef, Sequence: api.ConfigRef{Kind: api.KindNumberSequence, ConfigID: r.SequenceID, Revision: r.SequenceRevision},
			IssuedBy: kernel.ActorRef{Kind: kernel.ActorKind(r.IssuedByKind), ID: r.IssuedByID}, AuthorityEpoch: r.AuthorityEpoch, IssuedAt: r.IssuedAt})
	}
	return out, nil
}

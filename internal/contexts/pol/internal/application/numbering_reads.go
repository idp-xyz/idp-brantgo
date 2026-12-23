package application

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/docnumber"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/numbering"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of the workbench's 单据编号 page (api/numbering.go), each audited under pol.read. They
// decide nothing of their own: what a rule would issue is nextNumber's answer, what number.issue
// asks of a revision is issuable's, and whether a publication would be refused is soleRule's and collision's,
// the functions the commands decide with.
const (
	CommandListDocumentTypes   = "document_type.list"
	CommandPreviewNumber       = "number_sequence.preview"
	CommandListCounters        = "number_counter.list"
	CommandListIssuedNumbers   = "issued_number.list"
	CommandListDocumentNumbers = "document_number.list"
	CommandCheckNumberIssue    = "number.check"
)

// refusal states a rejection as a read's member; nil for no rejection.
func refusal(err error) *api.Refusal {
	rej, ok := kernel.AsRejection(err)
	if !ok {
		return nil
	}
	return &api.Refusal{Code: rej.Code, Path: rej.Fields[0].Path, Reason: rej.Fields[0].Reason}
}

// DocumentTypeScheme returns the catalogue of document types with the company's sequences of each,
// what each sequence in force produces now, and, for a type that has no sequence in force, published
// or drafted, the draft that adopts the standard rule. However many sequences the company has, it
// reads them with one statement, their counters with one and the numbers their next issues would
// form with one (currentRules).
func (s Service) DocumentTypeScheme(ctx context.Context) (api.DocumentTypeScheme, error) {
	var out api.DocumentTypeScheme
	err := s.Ledger.Read(ctx, CommandListDocumentTypes, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		zone, err := companyTimeZone(ctx, exec, sc, now)
		if err != nil {
			return err
		}
		roots, err := postgres.NumberSequences(ctx, exec, sc)
		if err != nil {
			return err
		}
		current, err := s.currentRules(ctx, exec, sc, roots, now)
		if err != nil {
			return err
		}
		drafts, err := draftVerdicts(ctx, exec, sc, roots, now)
		if err != nil {
			return err
		}
		out = api.DocumentTypeScheme{At: now, TimeZone: zone, DocumentTypes: documentTypeStates(roots, current, drafts, zone, now)}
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

// currentRules returns, by sequence ID, what each sequence whose active revision is in force
// produces at now: the rule as the library reads it, the counter it counts on and its next number,
// each from the function the preview of that revision uses (produced), so that the catalogue's row
// and the preview cannot disagree. The counters are read with one statement. Whether a number
// exists is asked once for all sequences: the numbers their next issues would form first are
// collected by running produced against a lookup that only notes what it is asked, read with one
// statement, and produced is run again against what was read; only a sequence whose first number
// exists, which then looks further, asks the database again.
func (s Service) currentRules(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, roots []postgres.SequenceRoot, now time.Time) (map[string]*api.CurrentRule, error) {
	type inForce struct {
		id      string
		rev     *config.Revision
		format  *docnumber.Sequence
		counter postgres.CounterKey
	}
	var sequences []inForce
	var keys []postgres.CounterKey
	for _, r := range roots {
		if config.InForce(r.Active, now) != nil {
			continue
		}
		format, err := docnumber.Compile(r.Active.Content.NumberSequence)
		if err != nil {
			return nil, err
		}
		key := postgres.CounterKey{DocumentType: r.Active.Content.NumberSequence.DocumentType, Period: format.Period(now)}
		sequences, keys = append(sequences, inForce{r.ID, r.Active, format, key}), append(keys, key)
	}
	counters, err := postgres.CounterValues(ctx, exec, sc, keys)
	if err != nil {
		return nil, err
	}
	counter := func(q inForce) *numbering.Counter {
		last, stored := counters[q.counter]
		return &numbering.Counter{DocumentType: q.counter.DocumentType, Period: q.counter.Period, Last: last, Stored: stored}
	}
	var asked []string
	note := func(_ context.Context, number string) (*numbering.Issued, error) {
		asked = append(asked, number)
		return nil, nil
	}
	for _, q := range sequences {
		if _, _, err := s.produced(ctx, note, sc, q.format, counter(q), now); err != nil {
			return nil, err
		}
	}
	found, err := postgres.IssuedNumbers(ctx, exec, sc, asked)
	if err != nil {
		return nil, err
	}
	read := func(ctx context.Context, number string) (*numbering.Issued, error) {
		if slices.Contains(asked, number) {
			return found[number], nil
		}
		return postgres.IssuedNumber(ctx, exec, sc, number)
	}
	out := map[string]*api.CurrentRule{}
	for _, q := range sequences {
		c := counter(q)
		template, check := q.format.Template()
		rule := &api.CurrentRule{Revision: q.rev.Number, Template: template, CheckAlgorithm: check, Reset: q.format.Reset(),
			TimeZone: q.rev.Content.NumberSequence.TimeZone, Period: c.Period, LastValue: c.Last}
		if rule.Next, rule.NextRefusal, err = s.produced(ctx, read, sc, q.format, c, now); err != nil {
			return nil, err
		}
		out[q.id] = rule
	}
	return out, nil
}

// produced is what number.issue would form at the instant at from counter, which the caller read
// without a lock and which is moved in memory only: nextNumber, the function of the command. It
// returns the number, or the refusal for want of one.
func (s Service) produced(ctx context.Context, issued issuedLookup, sc kernel.Scope, format *docnumber.Sequence, counter *numbering.Counter,
	at time.Time) (*api.NextNumber, *api.Refusal, error) {
	number, skipped, err := nextNumber(ctx, issued, sc, format, counter, at, s.NumberSkips)
	if r := refusal(err); r != nil {
		return nil, r, nil
	}
	if err != nil {
		return nil, nil, err
	}
	next := &api.NextNumber{Number: number, Value: counter.Last}
	if skipped != nil {
		holder := api.ConfigRef(skipped.holder)
		next.SkippedValues, next.SkippedFor = skipped.values, &holder
	}
	return next, nil, nil
}

// documentTypeStates joins the catalogue with the company's number sequences (roots, in ID order)
// and what those in force produce (current, by sequence ID). A sequence belongs to the type of its
// active revision and to the type of its draft, and one with neither to the type of its latest
// revision, as ended. Within a type the sequence in force comes first, then one published and not
// in force, then drafts, then the ended. A type with no sequence in force, published or drafted
// gets the standard draft, when the company's time zone is known.
func documentTypeStates(roots []postgres.SequenceRoot, current map[string]*api.CurrentRule, drafts map[string]*api.DraftPublication, zone string,
	now time.Time) []api.DocumentTypeState {
	versions, held := map[string]int64{}, map[string]bool{}
	sequences := map[string][]api.SequenceState{}
	entry := func(documentType string, r postgres.SequenceRoot) *api.SequenceState {
		of := sequences[documentType]
		if n := len(of); n == 0 || of[n-1].ConfigID != r.ID {
			of = append(of, api.SequenceState{ConfigID: r.ID, RootVersion: r.RootVersion, LastRevision: r.LastRevision})
			if r.Last != nil {
				of[len(of)-1].LastStatus = string(r.Last.Status)
			}
			sequences[documentType] = of
		}
		return &sequences[documentType][len(sequences[documentType])-1]
	}
	for _, r := range roots {
		versions[r.ID] = r.RootVersion
		held[r.ID] = r.Active != nil || r.Working != nil
		if a := r.Active; a != nil {
			e := entry(a.Content.NumberSequence.DocumentType, r)
			e.ActiveRevision, e.State = a.Number, api.SequenceActive
			if config.InForce(a, now) == nil {
				e.State, e.InForce, e.Current = api.SequenceInForce, true, current[r.ID]
			}
		}
		if w := r.Working; w != nil {
			e := entry(w.Content.NumberSequence.DocumentType, r)
			e.Draft = drafts[r.ID]
			if e.WorkingRevision = w.Number; e.State == "" {
				e.State = api.SequenceDraft
			}
		}
		if !held[r.ID] && r.Last != nil {
			entry(r.Last.Content.NumberSequence.DocumentType, r).State = api.SequenceEnded
		}
	}
	order := []string{api.SequenceInForce, api.SequenceActive, api.SequenceDraft, api.SequenceEnded}
	out := make([]api.DocumentTypeState, 0, len(api.DocumentTypes()))
	for _, t := range api.DocumentTypes() {
		of := sequences[t.Code]
		slices.SortStableFunc(of, func(a, b api.SequenceState) int { return slices.Index(order, a.State) - slices.Index(order, b.State) })
		state := api.DocumentTypeState{Code: t.Code, Name: t.Name, Context: t.Context, Commands: t.Commands, NumberedBy: t.NumberedBy,
			Numbered: len(t.NumberedBy) > 0, StandardTemplate: t.StandardTemplate, StandardReset: t.StandardReset, Sequences: of}
		waiting := slices.ContainsFunc(of, func(q api.SequenceState) bool { return q.State != api.SequenceEnded })
		if !waiting && zone != "" {
			id, expected := standardID(t.Code, versions, held)
			state.StandardDraft = &api.StandardDraft{Kind: api.KindNumberSequence, ID: id, ExpectedVersion: expected, ValidFrom: now.Truncate(time.Second),
				Data: api.NumberSequence{DocumentType: t.Code, Template: t.StandardTemplate, Reset: t.StandardReset, TimeZone: zone}}
		}
		out = append(out, state)
	}
	return out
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

// numbersInstant returns the instant the numbers of a revision's preview are formed for: now while
// its validity contains now, the first instant of its validity when that has not begun, and none
// for a revision that will never issue again (ended, or valid until an instant that has passed).
func numbersInstant(rev *config.Revision, now time.Time) (time.Time, bool) {
	validity := rev.Content.Validity()
	switch {
	case rev.Status != config.Working && rev.Status != config.Active:
		return time.Time{}, false
	case validity.Contains(now):
		return now, true
	case now.Before(validity.From):
		return validity.From, true
	}
	return time.Time{}, false
}

// PreviewNumber returns what a stored revision of a number sequence produces, and for a draft what
// its publication would be refused for.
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
			CheckAlgorithm: check, Reset: format.Reset(), TimeZone: n.TimeZone, Capacity: format.Capacity(), At: now,
			SequenceRefusal: refusal(issuable(rev, now))}
		if at, ok := numbersInstant(rev, now); ok {
			if err = s.previewNumbers(ctx, exec, sc, format, n.DocumentType, at, &out); err != nil {
				return err
			}
		}
		if rev.Status == config.Working {
			return s.previewPublication(ctx, exec, sc, id, revision, now, &out)
		}
		return nil
	})
	return out, err
}

// previewNumbers states what the sequence issues as of the instant at: the period and its counter,
// the next number, the period's last number and the next period with its first number.
func (s Service) previewNumbers(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, format *docnumber.Sequence, documentType string,
	at time.Time, out *api.NumberPreview) error {
	counter, err := postgres.ReadCounter(ctx, exec, sc, documentType, format.Period(at))
	if err != nil {
		return err
	}
	last := counter.Last
	out.NumbersAt, out.NumbersAtLocal, out.Period, out.LastValue = at, at.In(format.Zone()).Format(time.RFC3339), counter.Period, &last
	if out.Next, out.NextRefusal, err = s.produced(ctx, storedNumbers(exec, sc), sc, format, counter, at); err != nil {
		return err
	}
	if out.LastNumber, err = format.Number(ctx, sc, at, func(context.Context, string) (int64, error) { return format.Capacity(), nil }); err != nil {
		return err
	}
	begins, ok := format.NextPeriod(at)
	if !ok {
		return nil
	}
	next := &api.NextPeriod{Period: format.Period(begins), BeginsAt: begins, BeginsAtLocal: begins.In(format.Zone()).Format(time.RFC3339)}
	if counter, err = postgres.ReadCounter(ctx, exec, sc, documentType, next.Period); err != nil {
		return err
	}
	if next.First, next.FirstRefusal, err = s.produced(ctx, storedNumbers(exec, sc), sc, format, counter, begins); err != nil {
		return err
	}
	out.NextPeriod = next
	return nil
}

// previewPublication states what config.publish would answer for the draft revision of the number
// sequence id at now, whoever published it (publicationVerdict).
func (s Service) previewPublication(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, revision int64, now time.Time,
	out *api.NumberPreview) error {
	root, err := postgres.LoadRoot(ctx, exec, sc, api.KindNumberSequence, id, false)
	if err != nil || root == nil || root.Working == nil || root.Working.Number != revision {
		return err // the draft was published or discarded since it was read: nothing to say of its publication
	}
	published, err := postgres.PublishedNumberSequences(ctx, exec, sc)
	if err != nil {
		return err
	}
	v, err := publicationVerdict(ctx, exec, root, published, now)
	out.PublicationRefusal, out.RuleOfType, out.CollidesWith = v.refusal, v.rule, v.collides
	return err
}

// verdict is what a publication of a draft would answer: the rejection, the other sequence that is
// the rule of the draft's document type and the revision its format collides with.
type verdict struct {
	refusal  *api.Refusal
	rule     *api.ConfigRef
	collides *api.ConfigRef
}

// publicationVerdict is what config.publish would answer for root's working revision at now,
// whoever published it: the judgement of the command itself, in its order — config.Root.Publishable,
// which is Root.Publish without the two checks that need the publisher, on the facts the command
// reads (workingFacts), and then, against published, every number sequence revision the company ever
// published, that no other sequence is the rule of its document type (soleRule) and that its format
// collides with none (collision). The other rule and the collision are stated also when an earlier
// rejection is the one the publication answers today. The preview of a draft and the catalogue's
// row of a sequence with a draft both state this.
func publicationVerdict(ctx context.Context, exec bentopg.Executor, root *config.Root, published []postgres.Stored, now time.Time) (verdict, error) {
	f, err := workingFacts(ctx, exec, root, now)
	if err != nil {
		return verdict{}, err
	}
	judged := root.Publishable(root.Working.Number, f, now)
	if judged != nil && refusal(judged) == nil {
		return verdict{}, judged
	}
	var v verdict
	ref := func(k *postgres.Key) *api.ConfigRef {
		if k == nil {
			return nil
		}
		r := api.ConfigRef(*k)
		return &r
	}
	candidate := root.Working.Content.NumberSequence
	rule, taken := soleRule(published, candidate, root.ID)
	other, collides := collision(published, candidate, root.ID, root.Working.Number)
	v.rule, v.collides = ref(rule), ref(other)
	for _, next := range []error{taken, collides} {
		if judged == nil {
			judged = next
		}
	}
	v.refusal = refusal(judged)
	return v, nil
}

// draftVerdicts returns, by sequence ID, the publication verdict of every working revision among
// roots. It reads the published sequences once, and only when there is a draft to judge. The root
// a verdict is judged on is built from what the catalogue read: for a number sequence it holds
// everything Publishable reads (the root's last revision number and its working revision; a number
// sequence has no immutable definition).
func draftVerdicts(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, roots []postgres.SequenceRoot, now time.Time) (map[string]*api.DraftPublication, error) {
	out := map[string]*api.DraftPublication{}
	var published []postgres.Stored
	for _, r := range roots {
		if r.Working == nil {
			continue
		}
		if published == nil {
			var err error
			if published, err = postgres.PublishedNumberSequences(ctx, exec, sc); err != nil {
				return nil, err
			}
			if published == nil {
				published = []postgres.Stored{}
			}
		}
		root := &config.Root{Kind: config.Kind(api.KindNumberSequence), ID: r.ID, Version: r.RootVersion, LastRevision: r.LastRevision, Working: r.Working,
			Active: r.Active, Definition: r.Active}
		v, err := publicationVerdict(ctx, exec, root, published, now)
		if err != nil {
			return nil, err
		}
		out[r.ID] = &api.DraftPublication{Revision: r.Working.Number, PublicationRefusal: v.refusal, RuleOfType: v.rule, CollidesWith: v.collides}
	}
	return out, nil
}

// CheckNumberIssue returns what a number.issue that names documentType and no sequence would
// answer now for businessRef, issuing nothing: settle and judgeIssue, the two functions the command
// decides with, on the counter read without a lock.
func (s Service) CheckNumberIssue(ctx context.Context, documentType, businessRef string) (api.NumberIssueCheck, error) {
	cmd := api.IssueNumber{IdempotencyKey: "check", DocumentType: documentType, BusinessRef: businessRef}
	if err := cmd.Validate(); err != nil {
		return api.NumberIssueCheck{}, s.refuseQuery(ctx, CommandCheckNumberIssue, err)
	}
	var out api.NumberIssueCheck
	err := s.Ledger.Read(ctx, CommandCheckNumberIssue, businessRef, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		out = api.NumberIssueCheck{DocumentType: documentType, BusinessRef: businessRef, At: now}
		st, err := settle(ctx, exec, sc, cmd, now)
		if err != nil {
			return err
		}
		var format *docnumber.Sequence
		var counter *numbering.Counter
		if st.seq != nil {
			n := st.seq.Content.NumberSequence
			if format, err = docnumber.Compile(n); err != nil {
				return err
			}
			if counter, err = postgres.ReadCounter(ctx, exec, sc, n.DocumentType, format.Period(now)); err != nil {
				return err
			}
		}
		existing, next, _, err := s.judgeIssue(ctx, exec, sc, cmd, st, format, counter, now)
		switch {
		case err != nil:
			if out.Refusal = refusal(err); out.Refusal == nil {
				return err
			}
		case existing != nil:
			out.Number = existing.Number
			out.Sequence = &api.ConfigRef{Kind: api.KindNumberSequence, ConfigID: existing.SequenceID, Revision: existing.SequenceRevision}
		default:
			ref := api.ConfigRef(st.key)
			out.Next, out.Sequence = next, &ref
		}
		return nil
	})
	return out, err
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

// ListDocumentNumbers returns the numbers the company issued for the asked documents.
func (s Service) ListDocumentNumbers(ctx context.Context, q api.DocumentNumberQuery) (api.DocumentNumbers, error) {
	docs, err := q.Documents()
	if err != nil {
		return api.DocumentNumbers{}, s.refuseQuery(ctx, CommandListDocumentNumbers, err)
	}
	var out api.DocumentNumbers
	err = s.Ledger.Read(ctx, CommandListDocumentNumbers, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		var err error
		out.Numbers, err = postgres.DocumentNumbers(ctx, exec, scope(ctx), docs)
		return err
	})
	if err != nil {
		return api.DocumentNumbers{}, err
	}
	return out, nil
}

// ResolveNumbers returns what those of numbers the company issued were issued for.
func (s Service) ResolveNumbers(ctx context.Context, numbers []string) (map[string]api.NumberedDocument, error) {
	out := map[string]api.NumberedDocument{}
	switch {
	case len(numbers) == 0:
		return out, nil
	case len(numbers) > api.MaxResolvedNumbers:
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/numbers", "")
	}
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		found, err := postgres.IssuedNumbers(ctx, exec, scope(ctx), numbers)
		for number, n := range found {
			out[number] = api.NumberedDocument{DocumentType: n.DocumentType, BusinessRef: n.BusinessRef}
		}
		return err
	})
	return out, err
}

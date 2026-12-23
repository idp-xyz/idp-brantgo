// Package application runs POL's commands and queries on the command ledger. Configuration rules
// live in domain/config, numbering in domain/numbering and snapshots in domain/snapshot; SQL lives
// in adapters/postgres, and adapters/docnumber has the platform library form document numbers.
// POL's only upstream is EVD (Context Map R63: a publication's evidence must be readable), read
// before POL's transaction; the queries serve POL's downstream contexts, which re-check adopted
// revisions inside their own transactions through ConfigGuard v1 (package api).
package application

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-bento-go/application"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/docnumber"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/numbering"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/snapshot"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Read commands and permissions.
const (
	CommandGetConfig        = "config.get"
	CommandLookupConfig     = "config.lookup"
	CommandGetSnapshot      = "snapshot.get"
	CommandAudit            = "pol.audit"
	CommandReadSensitive    = "config.read_sensitive"
	PermissionRead          = "pol.read"
	PermissionAudit         = "pol.audit"
	PermissionReadSensitive = "pol.read_sensitive"
)

var (
	anyActor       = []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI, kernel.ActorSystem}
	humanOrAgent   = []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI}
	humanOrProcess = []kernel.ActorKind{kernel.ActorHuman, kernel.ActorSystem}
	systemOnly     = []kernel.ActorKind{kernel.ActorSystem}
)

// Rules is POL's authorization policy (05 stage humanOnlyCommands: config.publish, config.retire,
// config.discard_draft). Drafts, numbers and snapshots are open to AI agents with the grant. Whole
// bank account numbers need pol.read_sensitive besides the read permission (Python
// foundation.sensitive.read), and an AI agent never sees them.
func Rules() []authorization.Rule {
	return []authorization.Rule{
		{Command: api.CommandSaveDraft, Permission: api.CommandSaveDraft, ActorKinds: humanOrAgent},
		authorization.HumanOnly(api.CommandDiscardDraft, api.CommandDiscardDraft),
		authorization.HumanOnly(api.CommandPublish, api.CommandPublish),
		authorization.HumanOnly(api.CommandRetire, api.CommandRetire),
		{Command: api.CommandIssueNumber, Permission: api.CommandIssueNumber, ActorKinds: humanOrAgent},
		{Command: api.CommandCaptureSnapshot, Permission: api.CommandCaptureSnapshot, ActorKinds: humanOrAgent},
		{Command: api.CommandAdvanceCounter, Permission: api.CommandAdvanceCounter, ActorKinds: systemOnly},
		{Command: CommandGetConfig, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandLookupConfig, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListConfigs, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListDocumentTypes, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandPreviewNumber, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListCounters, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListIssuedNumbers, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListDocumentNumbers, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandCheckNumberIssue, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandCheckCounterAdvance, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandGetSnapshot, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandAudit, Permission: PermissionAudit, ActorKinds: anyActor},
		{Command: CommandReadSensitive, Permission: PermissionReadSensitive, ActorKinds: humanOrProcess},
	}
}

// Visible reports whether d's actor sees the object a stored result names. Configurations, issued
// numbers and snapshots belong to the company, not to an owner (Python foundation_root has none),
// so the read permission the ledger checks before a replay is the only restriction.
func Visible(context.Context, bentopg.Executor, authorization.Decision, string, string) (bool, error) {
	return true, nil
}

// Service runs POL's use cases.
type Service struct {
	Ledger  *action.Ledger
	Clock   application.Clock
	Sources evdapi.Queries // the evidence a publication cites (Context Map R63)
	// NumberSkips bounds how many counter values one number.issue passes over because their numbers
	// exist; zero means DefaultNumberSkips.
	NumberSkips int
}

func (s Service) run(ctx context.Context, cmd action.Command, args any, validation error, h action.Handler) (api.Receipt, error) {
	if validation != nil {
		if rej, ok := kernel.AsRejection(validation); ok {
			if err := s.Ledger.AuditRejected(ctx, cmd.Name, cmd.ObjectID, rej.Code); err != nil {
				return api.Receipt{}, errors.Join(validation, err)
			}
		}
		return api.Receipt{}, validation
	}
	hash, err := action.RequestHash(args)
	if err != nil {
		return api.Receipt{}, err
	}
	cmd.RequestHash = hash
	res, err := s.Ledger.Execute(ctx, cmd, h)
	return api.Receipt(res), err
}

func scope(ctx context.Context) kernel.Scope {
	s, _ := bento.ScopeFromContext(ctx)
	return s
}

// SaveDraft saves the whole working revision of a configuration (Python foundation.save).
func (s Service) SaveDraft(ctx context.Context, cmd api.SaveDraft) (api.Receipt, error) {
	validation := cmd.Validate()
	var c config.Content
	if validation == nil {
		c = content(cmd)
	}
	args := draftArgs(cmd)
	h := &configCommand{kind: cmd.Kind, id: cmd.ConfigID}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := config.CheckSave(h.root, cmd.ExpectedVersion); err != nil {
			return action.Outcome{}, err
		}
		if err := config.Validate(cmd.ConfigID, c); err != nil {
			return action.Outcome{}, err
		}
		if c.Kind == config.KindNumberSequence {
			// The numbering library judges what the domain may not import it to judge.
			if err := docnumber.Check(ctx, c.NumberSequence); err != nil {
				return action.Outcome{}, err
			}
		}
		now := s.Clock.Now()
		f, err := facts(ctx, exec, c, now)
		if err != nil {
			return action.Outcome{}, err
		}
		if err = config.CheckReferences(cmd.ConfigID, c, f); err != nil {
			return action.Outcome{}, err
		}
		created := h.root == nil
		if created {
			h.root = config.New(config.Kind(cmd.Kind), cmd.ConfigID)
		}
		rev, fresh, err := h.root.Save(c, d.Actor, d.Epoch, now)
		if err != nil {
			return action.Outcome{}, err
		}
		sc := scope(ctx)
		if created {
			err = postgres.InsertRoot(ctx, exec, sc, h.root, now)
		} else {
			err = postgres.UpdateRoot(ctx, exec, sc, h.root, h.from, now)
		}
		if err == nil && fresh {
			err = postgres.InsertRevision(ctx, exec, sc, h.root, rev)
		} else if err == nil {
			err = postgres.UpdateRevision(ctx, exec, sc, h.root, rev)
		}
		return h.outcome(rev), err
	}
	return s.run(ctx, action.Command{Name: api.CommandSaveDraft, IdempotencyKey: cmd.IdempotencyKey, ObjectID: api.ObjectID(cmd.Kind, cmd.ConfigID)},
		args, validation, h)
}

// draftArgs is what a config.save_draft request is hashed as: the command without its key and its
// expected version. A member added to a kind's data is left out of it when empty (its json tag in
// package api), so a request that does not state it hashes as it did before the member existed.
func draftArgs(cmd api.SaveDraft) api.SaveDraft {
	cmd.IdempotencyKey, cmd.ExpectedVersion = "", 0
	return cmd
}

// Publish makes the working revision active and supersedes the active one (Python
// foundation.publish).
func (s Service) Publish(ctx context.Context, cmd api.Publish) (api.Receipt, error) {
	args := cmd
	args.IdempotencyKey, args.ExpectedVersion = "", 0
	var evidence map[string]evdapi.SourceRef
	h := &configCommand{kind: cmd.Kind, id: cmd.ConfigID, prepare: func(ctx context.Context) (err error) {
		evidence, err = s.Sources.ResolveSources(ctx, cmd.EvidenceIDs)
		return err
	}}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := s.mayPublish(ctx, exec, d, cmd.Kind); err != nil {
			return action.Outcome{}, err
		}
		if err := config.Check(h.root, cmd.ExpectedVersion); err != nil {
			return action.Outcome{}, err
		}
		now := s.Clock.Now()
		f, err := workingFacts(ctx, exec, h.root, now)
		if err != nil {
			return action.Outcome{}, err
		}
		superseded, err := h.root.Publish(cmd.Revision, f, d.Actor, d.Epoch, cmd.EvidenceIDs, now)
		if err != nil {
			return action.Outcome{}, err
		}
		if err = singleSalesPrice(ctx, exec, h.root); err != nil {
			return action.Outcome{}, err
		}
		if err = distinctNumberFormat(ctx, exec, h.root); err != nil {
			return action.Outcome{}, err
		}
		// The publisher must be able to read every source it cites (Python publish: _sources after
		// the state, independence and validity checks).
		for i, id := range cmd.EvidenceIDs {
			if _, ok := evidence[id]; !ok {
				return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/evidence_ids/"+strconv.Itoa(i), "Source is not accessible")
			}
		}
		sc, active := scope(ctx), h.root.Active
		events := []action.Event{h.event(api.EventConfigPublished, active, nil)}
		if superseded != nil {
			// The superseded revision is written first: there is one active revision at a time.
			err = postgres.UpdateRevision(ctx, exec, sc, h.root, superseded)
			events = append(events, h.event(api.EventConfigSuperseded, superseded, map[string]any{"superseded_by_revision": active.Number}))
		}
		if err == nil {
			err = postgres.UpdateRevision(ctx, exec, sc, h.root, active)
		}
		if err == nil {
			err = postgres.UpdateRoot(ctx, exec, sc, h.root, h.from, now)
		}
		return h.outcome(active, events...), err
	}
	return s.run(ctx, action.Command{Name: api.CommandPublish, IdempotencyKey: cmd.IdempotencyKey, ObjectID: api.ObjectID(cmd.Kind, cmd.ConfigID),
		Reason: cmd.Reason}, args, cmd.Validate(), &preparedConfig{h})
}

// workingFacts reads what the references of root's working revision resolve to at now, for the
// judgement of its publication (config.Root.Publish, and Publishable in the preview of a draft).
func workingFacts(ctx context.Context, exec bentopg.Executor, root *config.Root, now time.Time) (config.Facts, error) {
	if root.Working == nil {
		return config.Facts{}, nil
	}
	return facts(ctx, exec, root.Working.Content, now)
}

// mayPublish requires the publisher to hold the capability kind names besides config.publish, which
// the ledger checked (S5R-D30, POL-INV-001; api.PublishCapability): config.publish never lets a
// specialist publish another kind, and only a specialist publishes credit, export tax and screening
// configuration. The grant is read in POL's transaction after the ledger's authority guard, which
// holds it FOR SHARE until the command commits.
func (s Service) mayPublish(ctx context.Context, exec bentopg.Executor, d authorization.Decision, kind string) error {
	capability := api.PublishCapability(kind)
	h, err := s.Ledger.Authorizer.Qualify(ctx, exec, d.Actor.ID)
	if err != nil {
		return err
	}
	if capability == "" || !h.Holds(capability) {
		return kernel.Reject(kernel.CodePermissionDenied, "/args/kind", "Publishing "+kind+" needs "+capability)
	}
	return nil
}

// preparedConfig reads upstream contexts before POL's transaction (the ledger's Preparer).
type preparedConfig struct{ *configCommand }

func (p *preparedConfig) Prepare(ctx context.Context) error { return p.prepare(ctx) }

// Retire ends the active revision (Python foundation.retire).
func (s Service) Retire(ctx context.Context, cmd api.Retire) (api.Receipt, error) {
	return s.end(ctx, api.CommandRetire, cmd.IdempotencyKey, cmd.Kind, cmd.ConfigID, cmd.ExpectedVersion, cmd.Reason, cmd.Validate(),
		api.EventConfigRetired, (*config.Root).Retire)
}

// DiscardDraft ends the working revision.
func (s Service) DiscardDraft(ctx context.Context, cmd api.DiscardDraft) (api.Receipt, error) {
	return s.end(ctx, api.CommandDiscardDraft, cmd.IdempotencyKey, cmd.Kind, cmd.ConfigID, cmd.ExpectedVersion, cmd.Reason, cmd.Validate(),
		"", (*config.Root).Discard)
}

func (s Service) end(ctx context.Context, command, key, kind, id string, expected int64, reason string, validation error, event string,
	move func(*config.Root, time.Time) (*config.Revision, error)) (api.Receipt, error) {
	h := &configCommand{kind: kind, id: id}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := config.Check(h.root, expected); err != nil {
			return action.Outcome{}, err
		}
		now := s.Clock.Now()
		rev, err := move(h.root, now)
		if err != nil {
			return action.Outcome{}, err
		}
		sc := scope(ctx)
		if err = postgres.UpdateRevision(ctx, exec, sc, h.root, rev); err == nil {
			err = postgres.UpdateRoot(ctx, exec, sc, h.root, h.from, now)
		}
		var events []action.Event
		if event != "" {
			events = append(events, h.event(event, rev, nil))
		}
		return h.outcome(rev, events...), err
	}
	return s.run(ctx, action.Command{Name: command, IdempotencyKey: key, ObjectID: api.ObjectID(kind, id), Reason: reason},
		struct{ Kind, ID, Reason string }{kind, id, reason}, validation, h)
}

// configCommand locks a configuration root and applies one command.
type configCommand struct {
	kind    string
	id      string
	root    *config.Root
	from    int64
	prepare func(ctx context.Context) error
	apply   func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error)
}

func (h *configCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	var err error
	h.root, err = postgres.LoadRoot(ctx, exec, scope(ctx), h.kind, h.id, true)
	h.from = 0
	if h.root != nil {
		h.from = h.root.Version
	}
	return err
}

func (h *configCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	return h.apply(ctx, exec, d)
}

func (h *configCommand) outcome(rev *config.Revision, events ...action.Event) action.Outcome {
	return action.Outcome{ObjectID: api.ObjectID(h.kind, h.id), RowVersion: h.root.Version, Status: string(rev.Status), Events: events}
}

// event carries identifiers, versions and the content hash of rev, never its content.
func (h *configCommand) event(typ string, rev *config.Revision, fields map[string]any) action.Event {
	f := map[string]any{"kind": h.kind, "config_id": h.id, "revision": rev.Number, "root_version": h.root.Version, "content_hash": rev.Hash}
	maps.Copy(f, fields)
	return action.Event{Type: typ, AggregateType: "ConfigurationRoot", AggregateID: api.ObjectID(h.kind, h.id),
		AggregateVersion: h.root.Version, Fields: f}
}

// IssueNumber issues the next document number of a sequence (Python foundation.number.issue). Its
// receipt states the sequence revision that issued the number, from the record of the issued
// number: for a number the business reference already had, the revision that issued it then,
// whatever the request names now.
func (s Service) IssueNumber(ctx context.Context, cmd api.IssueNumber) (api.NumberReceipt, error) {
	args := cmd
	args.IdempotencyKey = ""
	r, err := s.run(ctx, action.Command{Name: api.CommandIssueNumber, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.BusinessRef},
		args, cmd.Validate(), &numberCommand{s: s, cmd: cmd})
	if err != nil {
		return api.NumberReceipt{}, err
	}
	out := api.NumberReceipt{Receipt: r}
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		issued, err := postgres.IssuedNumber(ctx, exec, scope(ctx), r.ObjectID)
		if err != nil {
			return err
		}
		if issued == nil {
			return errors.New("pol: the issued number has no record")
		}
		out.Sequence = api.ConfigRef{Kind: api.KindNumberSequence, ConfigID: issued.SequenceID, Revision: issued.SequenceRevision}
		return nil
	})
	return out, err
}

// numberCommand locks the counter of the sequence's document type and period, then issues. The
// numbering library forms the number (adapters/docnumber); POL keeps the counter, the capacity and
// the record of what was issued.
//
// What the command decides is in two functions that take no lock and write nothing, so that the
// read that says what an issue would answer (CheckNumberIssue) decides with them too: settle, which
// finds the number the business reference has or the sequence that issues, and judgeIssue, which
// judges that sequence and forms the number. Lock runs settle and locks the counter; Apply runs
// judgeIssue on the locked counter and stores what it formed.
type numberCommand struct {
	s       Service
	cmd     api.IssueNumber
	now     time.Time
	st      settled
	format  *docnumber.Sequence
	counter *numbering.Counter
	from    int64
}

// settled is how a request for a number stands before a counter is touched: the number its
// business reference has (a request that names no sequence), or the sequence revision that issues
// — the one named, or the document type's rule in force — or why there is none.
type settled struct {
	key      postgres.Key
	seq      *config.Revision  // nil: no such revision, or refusal
	existing *numbering.Issued // no sequence named: the number the business reference has
	refusal  error             // no sequence named: no rule in force, or several
}

// settle decides which sequence a request is numbered by (api.IssueNumber). A request that names no
// sequence (S7-12) is numbered by the company's one rule in force for the document type — never
// anything in its place — unless its business reference has its number already.
func settle(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, cmd api.IssueNumber, now time.Time) (settled, error) {
	st := settled{key: postgres.Key(cmd.Sequence)}
	var err error
	if cmd.Sequence != (api.ConfigRef{}) {
		st.seq, err = postgres.LoadRevision(ctx, exec, sc, st.key)
		return st, err
	}
	if st.existing, err = postgres.IssuedFor(ctx, exec, sc, cmd.DocumentType, cmd.BusinessRef); err != nil || st.existing != nil {
		return st, err
	}
	roots, err := postgres.NumberSequences(ctx, exec, sc)
	if err != nil {
		return st, err
	}
	st.key, st.seq, st.refusal = sequenceInForce(roots, cmd.DocumentType, now)
	return st, nil
}

// Lock locks the counter of the period the library names for now in the sequence's time zone: the
// command's own root, before the ledger's authority guard (ADR-BR-011). A business reference that
// has its number needs no counter, and what settle finds wrong is answered in Apply, once the
// ledger authorized the actor.
func (h *numberCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.now, h.st, h.format, h.counter, h.from = h.s.Clock.Now(), settled{}, nil, nil, 0
	sc := scope(ctx)
	st, err := settle(ctx, exec, sc, h.cmd, h.now)
	h.st = st
	if err != nil || st.seq == nil {
		return err
	}
	n := st.seq.Content.NumberSequence
	if h.format, err = docnumber.Compile(n); err != nil {
		return err
	}
	h.counter, err = postgres.LockCounter(ctx, exec, sc, n.DocumentType, h.format.Period(h.now))
	if h.counter != nil {
		h.from = h.counter.Last
	}
	return err
}

// sequenceInForce returns the document type's numbering rule: the one number sequence in force at
// now for documentType among the company's sequences (roots, as the catalogue of document types
// reads them and by the catalogue's own test, config.InForce on the active revision), or the
// refusal of a request that named none. There is no falling back (the owner's decision of
// 2026-12-02): with no rule in force the request is CONFIG_NOT_ACTIVE — not the standard template,
// not a retired or expired revision, not another type's rule — and with several, which only a
// company from before soleRule can have, BUSINESS_KEY_CONFLICT naming them: POL does not choose.
// Both are at /args/document_type and say what a person does about it, and where.
func sequenceInForce(roots []postgres.SequenceRoot, documentType string, now time.Time) (postgres.Key, *config.Revision, error) {
	var found []postgres.SequenceRoot
	for _, r := range roots {
		if a := r.Active; a != nil && a.Content.NumberSequence.DocumentType == documentType && config.InForce(a, now) == nil {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		// A rule that is published but whose validity does not contain now is no rule in force; it
		// is named, since what the administrator does about it is another thing than publishing one.
		// A reason holds 200 characters: what to do comes first, the names last.
		var waiting []string
		for _, r := range roots {
			if a := r.Active; a != nil && a.Content.NumberSequence.DocumentType == documentType {
				at := "valid from " + kernel.FormatTimestamp(a.Content.ValidFrom)
				if until := a.Content.ValidUntil; !until.IsZero() && !until.After(now) {
					at = "valid until " + kernel.FormatTimestamp(until)
				}
				waiting = append(waiting, r.ID+" revision "+strconv.FormatInt(a.Number, 10)+" is "+at)
			}
		}
		reason := "This company has no numbering rule in force for " + documentName(documentType) + "; publish one in 设置 › 单据编号"
		if len(waiting) > 0 {
			reason = "This company has no numbering rule in force for " + documentName(documentType) + "; publish a revision valid now in 设置 › 单据编号: " +
				strings.Join(waiting, ", ")
		}
		return postgres.Key{}, nil, kernel.RejectAs(api.CodeConfigNotActive, config.Categories[api.CodeConfigNotActive], "/args/document_type", reason)
	case 1:
		r := found[0]
		return postgres.Key{Kind: api.KindNumberSequence, ConfigID: r.ID, Revision: r.Active.Number}, r.Active, nil
	}
	names := make([]string, len(found))
	for i, r := range found {
		names[i] = r.ID + " revision " + strconv.FormatInt(r.Active.Number, 10)
	}
	return postgres.Key{}, nil, kernel.RejectAs(numbering.CodeBusinessKeyConflict, numbering.Categories[numbering.CodeBusinessKeyConflict], "/args/document_type",
		"This company has "+strconv.Itoa(len(found))+" numbering rules in force for "+documentName(documentType)+
			"; retire all but one in 设置 › 单据编号: "+strings.Join(names, ", "))
}

// documentName names a document type for a person: its name in the catalogue and its code.
func documentName(documentType string) string {
	for _, d := range api.DocumentTypes() {
		if d.Code == documentType {
			return d.Name + " (document type " + documentType + ")"
		}
	}
	return "document type " + documentType
}

// judgeIssue decides a settled request on counter, which the caller locked (number.issue) or read
// without a lock (CheckNumberIssue), and moves it in memory only: the number the business reference
// has (existing), or the number formed for it, or the refusal. A refusal of a request that names no
// sequence is at /args/document_type and says what a person does about it (forType).
func (s Service) judgeIssue(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, cmd api.IssueNumber, st settled, format *docnumber.Sequence,
	counter *numbering.Counter, now time.Time) (existing *numbering.Issued, number string, skipped *skippedNumbers, err error) {
	if st.existing != nil {
		return st.existing, "", nil, nil
	}
	if st.refusal != nil {
		return nil, "", nil, st.refusal
	}
	if st.seq == nil {
		return nil, "", nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/sequence", "")
	}
	n := st.seq.Content.NumberSequence
	if t := cmd.DocumentType; t != "" && n.DocumentType != t {
		return nil, "", nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/sequence", "The sequence numbers document type "+n.DocumentType+", not "+t)
	}
	if existing, err = postgres.IssuedFor(ctx, exec, sc, n.DocumentType, cmd.BusinessRef); err != nil {
		return nil, "", nil, err
	}
	if existing != nil {
		// The number a document took stays its number whatever happens to the rule afterwards: a
		// request that states the document type gets it back whichever sequence issued it (the rule
		// may have been retired and replaced since). A request that names a sequence alone is judged
		// as it always was: the same sequence, or BUSINESS_KEY_CONFLICT.
		if cmd.DocumentType == "" {
			if err = numbering.Reuse(*existing, st.key.ConfigID); err != nil {
				return nil, "", nil, err
			}
		}
		return existing, "", nil, nil
	}
	if err = issuable(st.seq, now); err != nil {
		return nil, "", nil, forType(cmd, st, counter, err)
	}
	number, skipped, err = nextNumber(ctx, storedNumbers(exec, sc), sc, format, counter, now, s.NumberSkips)
	return nil, number, skipped, forType(cmd, st, counter, err)
}

// forType returns the refusal of the rule in force as a request that named no sequence is told it:
// at /args/document_type, the member such a request has, with what a person does about it and
// where. A request that named its sequence keeps the refusal as it is, at /args/sequence.
func forType(cmd api.IssueNumber, st settled, counter *numbering.Counter, err error) error {
	rej, ok := kernel.AsRejection(err)
	if !ok || cmd.Sequence != (api.ConfigRef{}) || len(rej.Fields) == 0 || !strings.HasPrefix(rej.Fields[0].Path, "/args/sequence") {
		return err
	}
	// A reason holds 200 characters: what to do comes first, the rule's name last. A reason POL
	// gave already (the numbers of another format stand in the way) says what to do and is kept.
	rule := "The numbering rule in force for " + documentName(cmd.DocumentType)
	name := ": " + st.key.ConfigID + " revision " + strconv.FormatInt(st.key.Revision, 10)
	reason := rej.Fields[0].Reason
	switch {
	case reason != "" && reason != rej.Code: // a rejection without a reason states its code there
	case rej.Code == numbering.CodeSequenceExhausted:
		reason = rule + " has issued the last number of period " + counter.Period + "; widen it or change its reset in 设置 › 单据编号" + name
	default:
		reason = rule + " cannot issue now (" + rej.Code + "); publish a revision of it that can in 设置 › 单据编号" + name
	}
	return kernel.RejectAs(rej.Code, rej.Category, "/args/document_type", reason)
}

func (h *numberCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc := scope(ctx)
	existing, number, skipped, err := h.s.judgeIssue(ctx, exec, sc, h.cmd, h.st, h.format, h.counter, h.now)
	if err != nil {
		return action.Outcome{}, err
	}
	if existing != nil {
		return action.Outcome{ObjectID: existing.Number, RowVersion: 1, Status: api.StatusIssued}, nil
	}
	n := h.st.seq.Content.NumberSequence
	if err = postgres.SaveCounter(ctx, exec, sc, h.counter, h.from, h.now); err != nil {
		return action.Outcome{}, err
	}
	issued := numbering.Issued{Number: number, DocumentType: n.DocumentType, Period: h.counter.Period, Value: h.counter.Last,
		BusinessRef: h.cmd.BusinessRef, SequenceID: h.st.key.ConfigID, SequenceRevision: h.st.key.Revision}
	err = postgres.InsertIssued(ctx, exec, sc, issued, d.Actor, d.Epoch, h.now)
	// year is the calendar year of the issue in the sequence's time zone, as it always was; period is
	// the counter's, which is the same year for a sequence that resets annually.
	fields := map[string]any{"document_number": issued.Number, "document_type": issued.DocumentType,
		"year": h.format.Local(h.now).Year(), "period": issued.Period, "sequence_value": issued.Value, "business_ref": issued.BusinessRef,
		"sequence_config_id": issued.SequenceID, "sequence_revision": issued.SequenceRevision}
	if skipped != nil {
		fields["skipped_values"], fields["skipped_for_sequence"] = skipped.values, skipped.sentence()
	}
	return action.Outcome{ObjectID: issued.Number, RowVersion: 1, Status: api.StatusIssued, Events: []action.Event{{
		Type: api.EventNumberIssued, AggregateType: "DocumentNumberSequence", AggregateID: issued.DocumentType + ":" + issued.Period,
		AggregateVersion: issued.Value, Fields: fields}}}, err
}

// DefaultNumberSkips is how many counter values one number.issue passes over at most because
// their numbers exist (Service.NumberSkips).
const DefaultNumberSkips = 10000

// skippedNumbers says how many counter values an issue passed over and which sequence revision
// holds the last of their numbers.
type skippedNumbers struct {
	values int64
	holder postgres.Key
}

// sentence names the holder as the event of an issue and the reason of a refusal do.
func (k skippedNumbers) sentence() string {
	return k.holder.ConfigID + " revision " + strconv.FormatInt(k.holder.Revision, 10)
}

// issuedLookup answers which issued number has a text, or nil.
type issuedLookup func(ctx context.Context, number string) (*numbering.Issued, error)

// storedNumbers looks a number up in the company's issued numbers.
func storedNumbers(exec bentopg.Executor, sc kernel.Scope) issuedLookup {
	return func(ctx context.Context, number string) (*numbering.Issued, error) {
		return postgres.IssuedNumber(ctx, exec, sc, number)
	}
}

// issuable is what number.issue asks of the sequence revision itself before it takes a value: in
// force at now (CONFIG_NOT_ACTIVE, CONFIG_EXPIRED) and of a registered document type. The register
// of document types is package api's list alone since the counter's table holds none
// (migrations/pol/000010): a revision of a type that is not registered numbers nothing. The
// preview of a revision (PreviewNumber) states the same refusal.
func issuable(seq *config.Revision, now time.Time) error {
	if err := config.InForce(seq, now); err != nil {
		return config.Repath(err, "/args/sequence")
	}
	if !api.DocumentTypeKnown(seq.Content.NumberSequence.DocumentType) {
		return kernel.Reject(kernel.CodeReferenceInvalid, "/args/sequence", "The sequence's document type is not one POL numbers")
	}
	return nil
}

// nextNumber takes counter's next value whose number does not exist yet and has the library form
// it, as issued at the instant at. It moves the counter in memory only: number.issue stores it,
// and the reads that show what a rule produces (PreviewNumber, and the catalogue's row of a
// sequence in force) call this same function on a counter they read without a lock and store
// nothing, so what a read shows is what the next issue does. issued says whether a number exists.
//
// A number is unique in the company, across document types and formats. A number is unique in the company, across document types and formats. A format is published
// only when it cannot form another format's numbers (distinctNumberFormat), but formats published
// before that rule can: two document types with one prefix and width. When the next value's number
// exists, it is not issued twice and the sequence does not stop: the value is passed over, which
// leaves a gap like the gap a downstream rollback leaves, and the next one is tried. The values
// passed over are counted in the event. The search ends at the sequence's capacity
// (SEQUENCE_EXHAUSTED) or after NumberSkips values (BUSINESS_KEY_CONFLICT at the sequence), with a
// reason that names the sequence holding those numbers: publishing a revision with a distinct
// format is what ends it, and neither reads as "try again". A refusal takes nothing.
func nextNumber(ctx context.Context, issued issuedLookup, sc kernel.Scope, format *docnumber.Sequence, counter *numbering.Counter,
	at time.Time, skips int) (string, *skippedNumbers, error) {
	limit := int64(skips)
	if limit < 1 {
		limit = DefaultNumberSkips
	}
	var skipped *skippedNumbers
	taken := func(code string) error {
		return kernel.RejectAs(code, numbering.Categories[code], "/args/sequence", "The next "+strconv.FormatInt(skipped.values, 10)+
			" numbers of this format are numbers of "+skipped.sentence()+"; publish a revision with a distinct format")
	}
	for {
		// The library asks for the value of the period it computes from the same instant; it is the
		// period of the counter the caller locked or read.
		number, err := format.Number(ctx, sc, at, func(_ context.Context, period string) (int64, error) {
			if period != counter.Period {
				return 0, fmt.Errorf("pol: the number is of period %q and the counter of %q", period, counter.Period)
			}
			return counter.Take(format.Capacity())
		})
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == numbering.CodeSequenceExhausted && skipped != nil {
			return "", nil, taken(numbering.CodeSequenceExhausted)
		}
		if err != nil {
			return "", nil, err
		}
		holder, err := issued(ctx, number)
		if err != nil {
			return "", nil, err
		}
		if holder == nil {
			return number, skipped, nil
		}
		if skipped == nil {
			skipped = &skippedNumbers{}
		}
		skipped.values, skipped.holder = skipped.values+1, postgres.Key{Kind: api.KindNumberSequence, ConfigID: holder.SequenceID, Revision: holder.SequenceRevision}
		if skipped.values > limit {
			return "", nil, taken(numbering.CodeBusinessKeyConflict)
		}
	}
}

// distinctNumberFormat refuses the publication that made root's working revision active when the
// company's other number sequences forbid it, read under one lock:
//
//   - another sequence is the rule of its document type (soleRule; the owner's decision of
//     2026-12-02: which rule numbers a document is determinate): BUSINESS_KEY_CONFLICT at the
//     document type, with that sequence in the reason;
//   - its numbers can equal those of another number_sequence revision the company ever published, in
//     force or not (numbers issued under a retired format exist for good): BUSINESS_KEY_CONFLICT at
//     the member that states the format, with the other sequence in the reason. The rule is
//     config.CanCollide: equally long numbers with a common character at every position, unless
//     both are of one document type with the same template and check algorithm, which share a
//     counter and render alike. An earlier revision of the same sequence is another format like any
//     other: base 10 to base 36 at one width is refused, a new width or literal is not.
//
// Publications of number sequences of one company wait for each other (postgres.LockNumberFormats),
// so two rules of one type, or two formats that collide, are never both admitted for want of seeing
// the other. This is the check for colliding prefixes, for templates and for the formats of all
// document types at once.
func distinctNumberFormat(ctx context.Context, exec bentopg.Executor, root *config.Root) error {
	if root.Kind != config.KindNumberSequence || root.Active == nil {
		return nil
	}
	sc := scope(ctx)
	if err := postgres.LockNumberFormats(ctx, exec, sc); err != nil {
		return err
	}
	published, err := postgres.PublishedNumberSequences(ctx, exec, sc)
	if err != nil {
		return err
	}
	if _, err = soleRule(published, root.Active.Content.NumberSequence, root.ID); err != nil {
		return err
	}
	_, err = collision(published, root.Active.Content.NumberSequence, root.ID, root.Active.Number)
	return err
}

// soleRule judges candidate, a revision of the number sequence id, against published, every
// number_sequence revision the company ever published: a document type has one numbering rule in a
// company (the owner's decision of 2026-12-02), so while another configuration holds a published
// revision of candidate's document type — in force, or active with a validity that has not begun or
// has ended — candidate is not published. It returns that revision's key with the rejection
// config.publish answers, BUSINESS_KEY_CONFLICT at the document type, or neither. A rule is changed
// by a new revision of its own configuration, or replaced after it is retired. The publication
// refuses with it, and the reads that state what a publication would answer state it before.
func soleRule(published []postgres.Stored, candidate *config.NumberSequence, id string) (*postgres.Key, error) {
	for _, other := range published {
		if other.Key.ConfigID == id || other.Rev.Status != config.Active || other.Rev.Content.NumberSequence.DocumentType != candidate.DocumentType {
			continue
		}
		// What to do comes first and the name last: a reason holds 200 characters.
		return &other.Key, kernel.RejectAs(api.CodeBusinessKeyConflict, kernel.CategoryConflict, "/args/data/document_type",
			"Document type "+candidate.DocumentType+" has one numbering rule; change it by a new revision of it, or retire it first: it is numbered by "+
				other.Key.ConfigID+" revision "+strconv.FormatInt(other.Key.Revision, 10))
	}
	return nil, nil
}

// collision judges the format of revision of the number sequence id against published, every
// number_sequence revision the company ever published: the key of the first one whose numbers it
// can form, with the rejection config.publish answers for it, or neither. It is the one judgement
// of a collision: the publication refuses with it, and the reads that state what a publication
// would answer (the preview of a draft, the catalogue's row of a sequence with a draft) state it
// before a second person is asked to publish.
func collision(published []postgres.Stored, candidate *config.NumberSequence, id string, revision int64) (*postgres.Key, error) {
	for _, other := range published {
		if other.Key.ConfigID == id && other.Key.Revision == revision {
			continue
		}
		if config.CanCollide(candidate, other.Rev.Content.NumberSequence) {
			return &other.Key, kernel.RejectAs(api.CodeBusinessKeyConflict, kernel.CategoryConflict, "/args/data/"+candidate.FormatMember(),
				"Numbers of this format can equal numbers of "+other.Key.ConfigID+" revision "+strconv.FormatInt(other.Key.Revision, 10)+
					"; change the width or a literal character")
		}
	}
	return nil, nil
}

// CaptureSnapshot records the exact revisions a calculation adopts (Python foundation.snapshot).
func (s Service) CaptureSnapshot(ctx context.Context, cmd api.CaptureSnapshot) (api.Receipt, error) {
	args := cmd
	args.IdempotencyKey = ""
	return s.run(ctx, action.Command{Name: api.CommandCaptureSnapshot, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.SnapshotID},
		args, cmd.Validate(), &snapshotCommand{s: s, cmd: cmd})
}

// snapshotCommand creates a new FoundationSnapshot; there is no root to lock, and two captures of
// one ID collide on its key.
type snapshotCommand struct {
	s   Service
	cmd api.CaptureSnapshot
}

func (h *snapshotCommand) Lock(context.Context, bentopg.Executor) error { return nil }

// Apply adopts every reference in force now with every revision it depends on (Python
// foundation.capture): never a bank account; an exchange rate only for the snapshot's purpose and
// while it is not stale (POL-INV-003); then the rules of a pricing foundation
// (snapshot.CheckFoundation). A dependency that is not in force is refused at the path of the
// reference that brought it.
func (h *snapshotCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc := scope(ctx)
	taken, err := postgres.SnapshotExists(ctx, exec, sc, h.cmd.SnapshotID)
	if err != nil {
		return action.Outcome{}, err
	}
	if err = snapshot.CheckNew(taken); err != nil {
		return action.Outcome{}, err
	}
	now := h.s.Clock.Now()
	keys := make([]postgres.Key, len(h.cmd.Refs))
	for i, r := range h.cmd.Refs {
		keys[i] = postgres.Key(r)
	}
	found, err := postgres.RevisionsByKey(ctx, exec, sc, keys)
	if err != nil {
		return action.Outcome{}, err
	}
	adopted := newAdoption(now, func(rev *config.Revision, path string) error {
		if x := rev.Content.FXRate; x != nil {
			use := config.FXUse{From: x.FromCurrency, To: x.ToCurrency, Purpose: h.cmd.Purpose, At: now}
			if _, err := config.DecideFX(use, rev); err != nil {
				return config.Repath(err, path)
			}
		}
		return nil
	})
	for i, ref := range h.cmd.Refs {
		path := "/args/refs/" + strconv.Itoa(i)
		if err = snapshot.CheckAdoptable(ref.Kind, path); err != nil {
			return action.Outcome{}, err
		}
		if err = adopted.adoptRef(ctx, exec, keys[i], found[keys[i]], path); err != nil {
			return action.Outcome{}, err
		}
	}
	if err = snapshot.CheckFoundation(adopted.list, now); err != nil {
		return action.Outcome{}, err
	}
	entries := make([]snapshot.Entry, len(adopted.list))
	for i, a := range adopted.list {
		entries[i] = a.Entry
	}
	snap, err := snapshot.Capture(h.cmd.SnapshotID, h.cmd.Purpose, now, d.Actor, d.Epoch, entries)
	if err != nil {
		return action.Outcome{}, err
	}
	err = postgres.InsertSnapshot(ctx, exec, sc, snap)
	return action.Outcome{ObjectID: snap.ID, RowVersion: 1, Status: api.StatusCaptured, Events: []action.Event{{
		Type: api.EventSnapshotCaptured, AggregateType: "FoundationSnapshot", AggregateID: snap.ID, AggregateVersion: 1,
		Fields: map[string]any{"snapshot_id": snap.ID, "purpose": snap.Purpose, "content_hash": snap.Hash, "entries": len(snap.Entries)}}}}, err
}

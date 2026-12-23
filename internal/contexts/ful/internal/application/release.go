package application

import (
	"context"
	"slices"
	"strconv"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/release"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	docs "go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipmentdocumentset"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// releaseRootsOf is the Lock of every release command: the shipment FOR UPDATE, then — for a
// shipment that is not cancelled — the order's fulfilment root FOR UPDATE, what the order's
// confirmed shipments consumed, and the shipment's release of scope FOR UPDATE. For the documents
// scope of a confirmed shipment it also reads, without a lock, the shipment release the
// confirmation consumed (terminal: it never changes), whose verdicts the documents release reuses
// (S5 C1b, judgeRelease).
type releaseRootsOf struct {
	existing     *shipment.Shipment
	consumed     shipment.Consumed
	release      *release.Release
	confirmation *release.Release
}

func (r *releaseRootsOf) lock(ctx context.Context, exec bentopg.Executor, shipmentID, releaseScope string) error {
	r.existing, r.consumed, r.release, r.confirmation = nil, shipment.Consumed{}, nil, nil
	s, err := postgres.LoadShipment(ctx, exec, scope(ctx), shipmentID, postgres.ForUpdate)
	r.existing = s
	if err != nil || s == nil || s.Status == shipment.StatusCancelled {
		return err
	}
	if r.consumed, r.release, err = releaseRoots(ctx, exec, s, releaseScope); err != nil {
		return err
	}
	if releaseScope == release.ScopeDocuments && s.Status == shipment.StatusConfirmed {
		r.confirmation, err = postgres.LoadRelease(ctx, exec, scope(ctx), s.ID, release.ScopeShipment, postgres.NoLock)
	}
	return err
}

// visible refuses a shipment the actor does not see (NOT_FOUND).
func (r *releaseRootsOf) visible(d authorization.Decision) error {
	if s := r.existing; s == nil || !d.Sees(s.OwnerActor, s.OwnerTeam) {
		return kernel.Reject(kernel.CodeNotFound, "/args/shipment_id", "")
	}
	return nil
}

// grantedEvent is CommercialReleaseGranted: the release with the order its shipment binds, and the
// order revision the payment condition was judged on (paid: the order's current revision for the
// documents release of a confirmed shipment, S5 C1b).
func grantedEvent(r *release.Release, paid shipment.OrderBinding, evaluation, exception int64, sha string, at string) action.Event {
	return action.Event{Type: api.EventCommercialReleaseGranted, AggregateType: "CommercialRelease", AggregateID: r.ID, AggregateVersion: r.RowVersion,
		Fields: map[string]any{"release_id": r.ID, "shipment_id": r.ShipmentID, "scope": r.Scope, "order_id": r.Order.OrderID,
			"order_revision": r.Order.OrderRevision, "order_hash": r.Order.OrderHash, "payment_order_revision": paid.OrderRevision,
			"payment_order_hash": paid.OrderHash, "evaluation_seq": evaluation, "exception_seq": exception, "guards_sha256": sha, "granted_at": at}}
}

// evaluateCommand runs commercial_release.evaluate (human or AI, S5R-D29): it locks the shipment, the
// order's fulfilment root and the release, runs every guard (judgeRelease: judge, or judgeDocuments
// for the documents release of a confirmed shipment) and records the evaluation — granted, or blocked
// with the first unmet guard, and how every guard answered — creating the release with its first
// evaluation.
type evaluateCommand struct {
	s   Service
	cmd api.EvaluateRelease
	releaseRootsOf
}

func (h *evaluateCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	return h.lock(ctx, exec, h.cmd.ShipmentID, h.cmd.Scope)
}

func (h *evaluateCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.visible(d); err != nil {
		return action.Outcome{}, err
	}
	s, rel := h.existing, h.release
	switch {
	case s.Status == shipment.StatusCancelled:
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/shipment_id", "The shipment is cancelled")
	case h.cmd.Scope == release.ScopeShipment && s.Status == shipment.StatusConfirmed:
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/scope", "The shipment is confirmed: its shipment release is consumed")
	}
	if rel != nil {
		if err := rel.Evaluable(); err != nil {
			return action.Outcome{}, err
		}
	}
	now := kernel.Instant(h.s.Clock.Now())
	j, err := h.s.judgeRelease(ctx, exec, &h.releaseRootsOf, h.cmd.Scope, now)
	if err != nil {
		return action.Outcome{}, err
	}
	act := shipment.Act{By: d.Actor, Epoch: d.Epoch, At: now}
	fresh := rel == nil
	if fresh {
		rel = release.New(action.NewID("rls", now), s.ID, h.cmd.Scope, s.Order, act)
	}
	from := rel.RowVersion
	granted := rel.Evaluate(release.Verdict{Entries: j.entries, Bindings: j.bindings, Gates: j.gates, Failure: j.failure, Guard: j.guard,
		ExceptionSeq: j.exception}, act)
	if fresh {
		err = postgres.InsertRelease(ctx, exec, scope(ctx), rel)
	} else {
		err = postgres.SaveEvaluation(ctx, exec, scope(ctx), rel, from)
	}
	if err != nil {
		return action.Outcome{}, conflict(err)
	}
	out := action.Outcome{ObjectID: rel.ID, RowVersion: rel.RowVersion, Status: rel.Status}
	if granted {
		e := rel.Latest()
		out.Events = []action.Event{grantedEvent(rel, j.order, e.Seq, e.ExceptionSeq, e.EntriesSHA256, kernel.FormatTimestamp(now))}
	}
	return out, nil
}

// EvaluateRelease evaluates the release of a shipment for a scope (commercial_release.evaluate;
// SM-FUL-RELEASE, FUL-INV-002, D-11, WF-07).
func (s Service) EvaluateRelease(ctx context.Context, cmd api.EvaluateRelease) (api.ReleaseReceipt, error) {
	h := &evaluateCommand{s: s, cmd: cmd}
	res, err := s.run(ctx, action.Command{Name: api.CommandEvaluateRelease, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID}, cmd,
		cmd.Validate(), h)
	if err != nil {
		return api.ReleaseReceipt{}, err
	}
	return s.releaseReceipt(ctx, res)
}

// exceptionCommand runs commercial_release.grant_exception (human only): with the same locks as an
// evaluation it runs every guard and grants the blocked release by an exception when only the
// payment condition is unmet, for one unpaid stage (release.GrantException). Before the transaction
// it asks POL for the credit_policy revision the exception names (ConfigRef v1, R49, no guard lock;
// S5R-D09): its decision_validity_days bound the exception's validity.
type exceptionCommand struct {
	s       Service
	cmd     api.GrantReleaseException
	sources map[string]bool
	policy  *polapi.ResolvedConfig // nil: POL shows no such revision to the actor
	releaseRootsOf
}

func (h *exceptionCommand) Prepare(ctx context.Context) error {
	var err error
	if h.sources, err = h.s.sources(ctx, h.cmd.EvidenceIDs); err != nil {
		return err
	}
	h.policy = nil
	ref := polRef(*h.cmd.CreditPolicy)
	got, err := h.s.Upstream.Documents.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{ref}, h.s.Clock.Now())
	if r, ok := got[ref]; ok {
		h.policy = &r
	}
	return err
}

// creditPolicy is what bounds an exception's validity (S5R-D09, R49): the credit_policy revision POL
// showed before the transaction, in force now for the company (POL's CONFIG_NOT_ACTIVE or
// CONFIG_EXPIRED otherwise), with a decision validity — a revision that states none, saved before
// S5, or one POL does not show is REFERENCE_INVALID: no policy, no exception (fail closed, as STL
// judges its own credit decisions). It also returns the guard evidence entry naming it.
func creditPolicy(rc *polapi.ResolvedConfig, path string) (*release.CreditPolicy, shipment.Entry, error) {
	if rc == nil {
		return nil, shipment.Entry{}, kernel.Reject(kernel.CodeReferenceInvalid, path, "POL shows no such credit_policy revision")
	}
	if err := rc.Check(path); err != nil {
		return nil, shipment.Entry{}, err
	}
	p := rc.Data.CreditPolicy
	if p == nil || p.DecisionValidityDays < 1 {
		return nil, shipment.Entry{}, kernel.Reject(kernel.CodeReferenceInvalid, path, "The credit policy states no decision validity")
	}
	out := &release.CreditPolicy{ID: rc.Ref.ConfigID, Revision: rc.Ref.Revision, Hash: rc.ContentHash, DecisionValidityDays: p.DecisionValidityDays}
	return out, shipment.Entry{Name: "pol:" + polapi.KindCreditPolicy + ":" + out.ID + "@" + strconv.FormatInt(out.Revision, 10),
		Value: "in_force/" + out.Hash + "/decision_validity_days=" + strconv.Itoa(out.DecisionValidityDays)}, nil
}

func (h *exceptionCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	return h.lock(ctx, exec, h.cmd.ShipmentID, h.cmd.Scope)
}

func (h *exceptionCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.visible(d); err != nil {
		return action.Outcome{}, err
	}
	rel := h.release
	if rel == nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/scope", "The shipment has no "+h.cmd.Scope+" release: evaluate it")
	}
	if err := rel.Exceptable(h.cmd.ExpectedVersion); err != nil {
		return action.Outcome{}, err
	}
	if err := shipment.Readable(h.cmd.EvidenceIDs, h.sources, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	policy, policyEntry, err := creditPolicy(h.policy, "/args/credit_policy")
	if err != nil {
		return action.Outcome{}, err
	}
	now := kernel.Instant(h.s.Clock.Now())
	j, err := h.s.judgeRelease(ctx, exec, &h.releaseRootsOf, h.cmd.Scope, now)
	if err != nil {
		return action.Outcome{}, err
	}
	until, _ := kernel.ParseTimestamp(h.cmd.ValidUntil)
	from := rel.RowVersion
	x, err := rel.GrantException(release.ExceptionRequest{Order: j.order, ExpectedVersion: h.cmd.ExpectedVersion, StageID: h.cmd.StageID, Currency: h.cmd.Currency,
		ShortfallMinor: h.cmd.ShortfallMinor, ValidUntil: until, Reason: h.cmd.Reason, Evidence: slices.Clone(h.cmd.EvidenceIDs), Policy: policy},
		j.other, j.payment, append(j.entries, policyEntry), shipment.Act{By: d.Actor, Epoch: d.Epoch, At: now})
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.SaveException(ctx, exec, scope(ctx), rel, from); err != nil {
		return action.Outcome{}, conflict(err)
	}
	return action.Outcome{ObjectID: rel.ID, RowVersion: rel.RowVersion, Status: rel.Status,
		Events: []action.Event{grantedEvent(rel, j.order, 0, x.Seq, x.EntriesSHA256, kernel.FormatTimestamp(now))}}, nil
}

// GrantReleaseException grants a blocked release by a payment-condition exception
// (commercial_release.grant_exception, human only; SM-FUL-RELEASE blocked → granted, FUL-INV-002,
// UL-INV-28, BT13; S5R-D09 validity bounded by the named credit policy, S5R-D28 independent of the
// release's evaluators).
func (s Service) GrantReleaseException(ctx context.Context, cmd api.GrantReleaseException) (api.ReleaseReceipt, error) {
	h := &exceptionCommand{s: s, cmd: cmd}
	res, err := s.run(ctx, action.Command{Name: api.CommandGrantReleaseException, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), h)
	if err != nil {
		return api.ReleaseReceipt{}, err
	}
	return s.releaseReceipt(ctx, res)
}

// documentReleaseCommand runs document_release.record (human only): with the same locks as an
// evaluation (scope documents) and then the shipment's document set FOR SHARE it needs a confirmed
// shipment, judges the release again in its own transaction (D-11; judgeDocuments since S5 C1b:
// the payment condition and the order on the order's current revision, the goods as the
// confirmation judged them), needs the documents release granted and the set's issued bill of
// lading record (S5-08), and consumes the release with how the documents were released and on which
// B/L record; its guard evidence names the revision the payment condition was judged on and the
// confirmation reused.
type documentReleaseCommand struct {
	s       Service
	cmd     api.RecordDocumentRelease
	sources map[string]bool
	releaseRootsOf
	set *docs.Set // the shipment's document set, FOR SHARE (S5-08, release_documents.go)
}

func (h *documentReleaseCommand) Prepare(ctx context.Context) error {
	var err error
	h.sources, err = h.s.sources(ctx, h.cmd.EvidenceIDs)
	return err
}

func (h *documentReleaseCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.set = nil
	if err := h.lock(ctx, exec, h.cmd.ShipmentID, release.ScopeDocuments); err != nil || h.existing == nil {
		return err
	}
	var err error
	h.set, err = lockDocumentSetOf(ctx, exec, h.existing.ID)
	return err
}

func (h *documentReleaseCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if err := h.visible(d); err != nil {
		return action.Outcome{}, err
	}
	s, rel := h.existing, h.release
	if s.Status != shipment.StatusConfirmed {
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/shipment_id",
			"The shipment is "+s.Status+": its documents are released after its confirmation")
	}
	if rel != nil && rel.RowVersion != h.cmd.ExpectedVersion {
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	if err := shipment.Readable(h.cmd.EvidenceIDs, h.sources, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	now := kernel.Instant(h.s.Clock.Now())
	j, err := h.s.judgeRelease(ctx, exec, &h.releaseRootsOf, release.ScopeDocuments, now)
	if err != nil {
		return action.Outcome{}, err
	}
	if j.failure != nil {
		return action.Outcome{}, j.failure
	}
	if err = rel.Consumable(release.ScopeDocuments, "/args/shipment_id"); err != nil {
		return action.Outcome{}, err
	}
	if err = j.payment.CheckKind(h.cmd.ReleaseKind); err != nil {
		return action.Outcome{}, err
	}
	bl, blEntry, err := billOfLadingOf(h.set)
	if err != nil {
		return action.Outcome{}, err
	}
	if err = j.payment.CheckLading(bl.Version); err != nil {
		return action.Outcome{}, err
	}
	entries := append(j.entries, rel.Entry(j.exception), blEntry)
	from := rel.RowVersion
	if err = rel.Consume(h.cmd.ReleaseKind, slices.Clone(h.cmd.EvidenceIDs), entries, shipment.Act{By: d.Actor, Epoch: d.Epoch, At: now}); err != nil {
		return action.Outcome{}, err
	}
	rel.Consumption.BillOfLading = bl
	if err = postgres.ConsumeRelease(ctx, exec, scope(ctx), rel, from); err != nil {
		return action.Outcome{}, conflict(err)
	}
	c := rel.Consumption
	event := action.Event{Type: api.EventDocumentsReleased, AggregateType: "CommercialRelease", AggregateID: rel.ID, AggregateVersion: rel.RowVersion,
		Fields: map[string]any{"release_id": rel.ID, "shipment_id": s.ID, "order_id": s.Order.OrderID, "order_revision": s.Order.OrderRevision,
			"order_hash": s.Order.OrderHash, "payment_order_revision": j.order.OrderRevision, "payment_order_hash": j.order.OrderHash,
			"release_kind": c.ReleaseKind, "evidence_ids": c.Evidence, "guards_sha256": c.EntriesSHA256,
			"released_at": kernel.FormatTimestamp(c.Consumed.At), "document_set_id": bl.DocumentSetID, "bill_of_lading_version": bl.Version,
			"bill_of_lading_number": bl.Number}}
	return action.Outcome{ObjectID: rel.ID, RowVersion: rel.RowVersion, Status: rel.Status, Events: []action.Event{event}}, nil
}

// RecordDocumentRelease records the release of a confirmed shipment's documents
// (document_release.record, human only; SM-FUL-RELEASE granted → consumed, FUL-INV-002, D-11).
func (s Service) RecordDocumentRelease(ctx context.Context, cmd api.RecordDocumentRelease) (api.ReleaseReceipt, error) {
	h := &documentReleaseCommand{s: s, cmd: cmd}
	res, err := s.run(ctx, action.Command{Name: api.CommandRecordDocumentRelease, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID},
		cmd, cmd.Validate(), h)
	if err != nil {
		return api.ReleaseReceipt{}, err
	}
	return s.releaseReceipt(ctx, res)
}

// releaseReceipt completes res with the stored release: its shipment and scope and, when the
// evaluation that gave it res's version blocked it, the first unmet guard, its code and why.
func (s Service) releaseReceipt(ctx context.Context, res api.Receipt) (api.ReleaseReceipt, error) {
	out := api.ReleaseReceipt{Receipt: res, ReleaseID: res.ObjectID}
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		r, err := postgres.LoadReleaseByID(ctx, exec, scope(ctx), res.ObjectID)
		if err != nil || r == nil {
			return err
		}
		out.ShipmentID, out.Scope = r.ShipmentID, r.Scope
		for _, e := range r.Evaluations {
			if e.ReleaseVersion == res.RowVersion && e.Outcome == release.OutcomeBlocked {
				out.Guard, out.Code, out.Reason = e.Guard, e.Code, e.Reason
			}
		}
		return nil
	})
	return out, err
}

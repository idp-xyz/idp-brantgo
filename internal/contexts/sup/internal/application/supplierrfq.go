package application

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/contexts/sup/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/sup/internal/domain/supplierrfq"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// rfqCommand locks a supplier RFQ and applies one command.
type rfqCommand struct {
	s     Service
	id    string
	rfq   *supplierrfq.SupplierRfq
	from  int64
	apply func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error)
}

func (h *rfqCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	var err error
	h.rfq, err = postgres.LoadSupplierRfq(ctx, exec, scope(ctx), h.id, true)
	h.from = 0
	if h.rfq != nil {
		h.from = h.rfq.RowVersion
	}
	return err
}

func (h *rfqCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	return h.apply(ctx, exec, d)
}

func (h *rfqCommand) visible(d authorization.Decision) bool {
	return h.rfq != nil && d.Sees(h.rfq.OwnerActor, h.rfq.OwnerTeam)
}

func (h *rfqCommand) outcome(event string) action.Outcome {
	r := h.rfq
	out := action.Outcome{ObjectID: r.ID, RowVersion: r.RowVersion, Status: string(r.Status)}
	if event == "" {
		return out
	}
	var content api.SupplierRfq
	_ = json.Unmarshal(r.Data, &content) // stored by SUP
	fields := map[string]any{"supplier_rfq_id": r.ID, "row_version": r.RowVersion, "issued_version": r.IssuedVersion,
		"content_hash": r.Hash, "rfq_line_ids": content.RfqLineIDs}
	if p := content.Supplier; p != nil {
		fields["supplier_party_id"], fields["supplier_row_version"] = p.PartyID, p.RowVersion
	}
	if q := content.Rfq; q != nil {
		fields["rfq_id"], fields["rfq_row_version"] = q.RfqID, q.RowVersion
	}
	if r.Number != "" {
		// The supplier RFQ's formal number (S7-12), absent for one saved last before supplier RFQs
		// were numbered.
		fields["number"] = r.Number
	}
	out.Events = []action.Event{{Type: event, AggregateType: "SupplierRfq", AggregateID: r.ID, AggregateVersion: r.RowVersion, Fields: fields}}
	return out
}

// supplierRfqHash returns the canonical content of a supplier RFQ and its SHA-256.
func supplierRfqHash(d api.SupplierRfq) ([]byte, string, error) {
	data, err := json.Marshal(d)
	if err != nil {
		return nil, "", err
	}
	_, hash, err := hashJSON(struct {
		Kind string          `json:"kind"`
		Data json.RawMessage `json:"data"`
	}{"supplier_rfq", data})
	return data, hash, err
}

// errNumberNotPrepared is how the transaction of supplier_rfq.save_draft says that the save takes a
// number and its preparation took none, because the request as read was one the save would refuse
// (or had its number) and a command that committed meanwhile changed that. It never leaves
// SaveSupplierRfq: the command is prepared again on what was committed.
var errNumberNotPrepared = errors.New("sup: the save takes a number its preparation did not take")

// SaveSupplierRfq saves a whole draft supplier RFQ (T02 §13.2 supplier_rfq.save_draft) and gives a
// draft that has none its formal number (S7-12; POL document type supplier_rfq).
//
// Before SUP's transaction — after the ledger authorized the command and found no stored result for
// its key — Prepare reads what PTY, INQ and EVD say of the draft's references, reads the request as
// stored and judges the save on it with the function the transaction judges with (save: who sees
// it, the expected version, the state, the references). When the save would pass and the request
// has no number — a new request, or a draft saved before supplier RFQs were numbered — POL issues
// the number (number.issue as the saving actor, NumberIssue v1, R07; no sequence is named: the
// company's numbering rule in force for supplier RFQs numbers it, and with none, or several, the
// save is refused at /args/id and nothing is taken; business reference the supplier RFQ ID, so a
// save that does not commit and is sent again gets the same number). A save the request as read
// refuses takes no number and is refused by the transaction, as before.
//
// In the transaction the request is locked and judged again, and stored with the number. When it
// takes a number its preparation did not take (a command that committed meanwhile made the save
// pass), nothing is written and the command is prepared again.
func (s Service) SaveSupplierRfq(ctx context.Context, cmd api.SaveSupplierRfq) (api.Receipt, error) {
	var f facts
	var number string
	h := &rfqCommand{s: s, id: cmd.SupplierRfqID}
	// save judges the save on r, the request as read or as locked, at now: every check of the command,
	// in its order.
	save := func(r *supplierrfq.SupplierRfq, visible bool, now time.Time) error {
		if err := supplierrfq.CheckSave(r, visible, cmd.ExpectedVersion); err != nil {
			return err
		}
		data := cmd.Data
		return (judge{f: f, at: now}).supplierRfq(&data)
	}
	prepare := func(ctx context.Context) (err error) {
		number = ""
		var r refs
		r.supplierRfq(cmd.Data)
		if f, err = s.gather(ctx, r, s.Clock.Now()); err != nil {
			return err
		}
		var stored *supplierrfq.SupplierRfq
		visible := false
		err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			var err error
			stored, err = postgres.LoadSupplierRfq(ctx, exec, scope(ctx), cmd.SupplierRfqID, false)
			visible = stored != nil && d.Sees(stored.OwnerActor, stored.OwnerTeam)
			return err
		})
		if err != nil {
			return err
		}
		if err = save(stored, visible, s.Clock.Now()); err != nil || !supplierrfq.Unnumbered(stored) {
			return passed(err) // the transaction decides, and takes no number
		}
		// No sequence is named: POL numbers the request by the company's rule in force for the type.
		number, err = s.issueNumber(ctx, api.CommandSaveSupplierRfq, cmd.IdempotencyKey, cmd.SupplierRfqID, "/args/id")
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		now := s.Clock.Now()
		if err := save(h.rfq, h.visible(d), now); err != nil {
			return action.Outcome{}, err
		}
		if supplierrfq.Unnumbered(h.rfq) && number == "" {
			return action.Outcome{}, errNumberNotPrepared
		}
		data, hash, err := supplierRfqHash(cmd.Data)
		if err != nil {
			return action.Outcome{}, err
		}
		sc := scope(ctx)
		if h.rfq == nil {
			h.rfq = supplierrfq.New(cmd.SupplierRfqID, d.Actor.ID, d.Team)
			h.rfq.Replace(data, hash, d.Actor, d.Epoch, now)
			if err = h.rfq.TakeNumber(number); err != nil {
				return action.Outcome{}, err
			}
			return h.outcome(""), postgres.InsertSupplierRfq(ctx, exec, sc, h.rfq, now)
		}
		takes := supplierrfq.Unnumbered(h.rfq) // a draft saved before supplier RFQs were numbered
		h.rfq.Replace(data, hash, d.Actor, d.Epoch, now)
		if takes {
			if err = h.rfq.TakeNumber(number); err != nil {
				return action.Outcome{}, err
			}
		}
		return h.outcome(""), postgres.UpdateSupplierRfq(ctx, exec, sc, h.rfq, h.from, now)
	}
	_, _, args := request(cmd)
	// Prepared again when the transaction took a number its preparation had not: the command that
	// made the save pass has committed by then — the transaction read the request after it — so the
	// next preparation reads it. A third finding is not expected; it is answered as the conflict a
	// caller retries on.
	for attempt := 1; ; attempt++ {
		r, err := s.run(ctx, action.Command{Name: api.CommandSaveSupplierRfq, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.SupplierRfqID},
			args, cmd.Validate(), prepared{h, prepare})
		if !errors.Is(err, errNumberNotPrepared) {
			return r, err
		}
		if attempt == 3 {
			conflict := kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
			if auditErr := s.Ledger.AuditRejected(ctx, api.CommandSaveSupplierRfq, cmd.SupplierRfqID, kernel.CodeVersionConflict); auditErr != nil {
				return api.Receipt{}, errors.Join(conflict, auditErr)
			}
			return api.Receipt{}, conflict
		}
	}
}

// RecordSupplierRfqIssued records the human sending of a complete draft and seals it (T02 §13.1,
// §17.1: the supplier, the current ready RFQ and its lines are checked).
func (s Service) RecordSupplierRfqIssued(ctx context.Context, cmd api.RecordSupplierRfqIssued) (api.Receipt, error) {
	var f facts
	var seen int64
	h := &rfqCommand{s: s, id: cmd.SupplierRfqID}
	prepare := func(ctx context.Context) error {
		var r refs
		r.evidence(cmd.Evidence)
		err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			stored, err := postgres.LoadSupplierRfq(ctx, exec, scope(ctx), cmd.SupplierRfqID, false)
			if err != nil || stored == nil || !d.Sees(stored.OwnerActor, stored.OwnerTeam) {
				return err
			}
			var content api.SupplierRfq
			if err = json.Unmarshal(stored.Data, &content); err != nil {
				return err
			}
			seen = stored.RowVersion
			r.supplierRfq(content)
			return nil
		})
		if err != nil {
			return err
		}
		f, err = s.gather(ctx, r, s.Clock.Now())
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := supplierrfq.Check(h.rfq, h.visible(d), cmd.ExpectedVersion, supplierrfq.Draft); err != nil {
			return action.Outcome{}, err
		}
		if h.rfq.RowVersion != seen {
			// The draft changed after its references were read; issuing would judge stale facts.
			return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
		}
		var content api.SupplierRfq
		if err := json.Unmarshal(h.rfq.Data, &content); err != nil {
			return action.Outcome{}, err
		}
		now := s.Clock.Now()
		j := judge{f: f, at: now, seal: true}
		if err := j.supplierRfq(&content); err != nil {
			return action.Outcome{}, err
		}
		if err := j.sources(cmd.Evidence, "/args/evidence"); err != nil {
			return action.Outcome{}, err
		}
		h.rfq.RecordIssued(d.Actor, d.Epoch, cmd.Reason, toEvidence(cmd.Evidence), now)
		return h.outcome(api.EventSupplierRfqIssued), postgres.UpdateSupplierRfq(ctx, exec, scope(ctx), h.rfq, h.from, now)
	}
	_, _, args := request(cmd)
	return s.run(ctx, action.Command{Name: api.CommandIssueSupplierRfq, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.SupplierRfqID,
		Reason: cmd.Reason}, args, cmd.Validate(), prepared{h, prepare})
}

// CloseSupplierRfq closes an issued supplier RFQ; its issued content and version stay.
func (s Service) CloseSupplierRfq(ctx context.Context, cmd api.CloseSupplierRfq) (api.Receipt, error) {
	var f facts
	h := &rfqCommand{s: s, id: cmd.SupplierRfqID}
	prepare := func(ctx context.Context) (err error) {
		var r refs
		r.evidence(cmd.Evidence)
		f, err = s.gather(ctx, r, s.Clock.Now())
		return err
	}
	h.apply = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := supplierrfq.Check(h.rfq, h.visible(d), cmd.ExpectedVersion, supplierrfq.Issued); err != nil {
			return action.Outcome{}, err
		}
		if err := (judge{f: f}).sources(cmd.Evidence, "/args/evidence"); err != nil {
			return action.Outcome{}, err
		}
		now := s.Clock.Now()
		h.rfq.Close(d.Actor, d.Epoch, cmd.Reason, toEvidence(cmd.Evidence), now)
		return h.outcome(""), postgres.UpdateSupplierRfq(ctx, exec, scope(ctx), h.rfq, h.from, now)
	}
	_, _, args := request(cmd)
	return s.run(ctx, action.Command{Name: api.CommandCloseSupplierRfq, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.SupplierRfqID,
		Reason: cmd.Reason}, args, cmd.Validate(), prepared{h, prepare})
}

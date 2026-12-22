package application

import (
	"context"
	"strconv"

	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// registered is a registration as a receipt names it: its version counts what was changed of it, not the messages.
type registered struct{ *postgres.Counterpart }

func (r registered) outcome() action.Outcome {
	return action.Outcome{ObjectID: r.Company, RowVersion: r.Version, Status: r.State}
}

// evidence reads the sources ids of this company, whose list is at /args/evidence_ids.
func (s Service) evidence(ctx context.Context, ids []string) ([]agreement.Evidence, error) {
	found, err := s.Upstream.Sources.ResolveSources(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]agreement.Evidence, len(ids))
	for i, id := range ids {
		ref, ok := found[id]
		if !ok {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/evidence_ids/"+strconv.Itoa(i), "Evidence is not accessible")
		}
		out[i] = agreement.Evidence{SourceID: id, ContentSHA256: ref.ContentSHA256}
	}
	return out, nil
}

// party reads party id of this company.
func (s Service) party(ctx context.Context, id string) (ptyapi.PartyRef, error) {
	found, err := s.Upstream.Parties.ResolveParties(ctx, ptyapi.Resolve{PartyIDs: []string{id}})
	if err != nil {
		return ptyapi.PartyRef{}, err
	}
	p, ok := found.Parties[id]
	if !ok {
		return p, kernel.Reject(kernel.CodeReferenceInvalid, "/args/party_id", "No such party")
	}
	return p, nil
}

// guardParty keeps party p as it was read, confirmed and with the roles side needs, until the transaction ends (R97).
func (w *work) guardParty(ctx context.Context, p ptyapi.PartyRef, side string) error {
	const path = "/args/party_id"
	b := ptyapi.PartyBinding{PartyID: p.PartyID, RowVersion: p.RowVersion}
	v, err := ptyapi.ScanPartyGuard(b, w.exec.QueryRow(ctx, ptyapi.PartyGuardSQL, ptyapi.PartyGuardArgs(b)...).Scan)
	if err != nil {
		return err
	}
	if err = v.Check(path); err != nil {
		return err
	}
	if registration.Does(side, registration.Sells) && !v.HasRole(ptyapi.RoleCustomer) {
		return kernel.Reject(kernel.CodeReferenceInvalid, path, "The party is not a customer, and this company sells to it")
	}
	if registration.Does(side, registration.Buys) && !v.HasRole(ptyapi.RoleSupplier) {
		return kernel.Reject(kernel.CodeReferenceInvalid, path, "The party is not a supplier, and this company buys from it")
	}
	return nil
}

// register records root's registration as r and tells the other company.
func (w *work) register(ctx context.Context, root *postgres.Counterpart, kind string, r postgres.Registration) (object, error) {
	root.Version++
	root.State, root.PartyID, root.Side = r.State, r.PartyID, r.Side
	r.Version, r.ByKind, r.ByID, r.Epoch, r.At = root.Version, string(w.by.Kind), w.by.ID, w.epoch, w.now
	w.history = append(w.history, change{company: root.Company, Registration: r})
	return registered{root}, w.say(ctx, root.Company, kind, root.Company, registration.Said{Version: root.Version, Side: root.Side}, nil)
}

// RegisterCounterpart runs counterpart.register. The registration stands whether the other company is there or not: the
// channel tells this company no more than that nothing crosses yet (ICO-INV-001).
func (s Service) RegisterCounterpart(ctx context.Context, cmd api.RegisterCounterpart) (api.Receipt, error) {
	var party ptyapi.PartyRef
	var refusal error
	return s.run(ctx, cmd, cmd.CounterpartCompanyID, "", cmd.Validate(), &act{
		prepare: func(ctx context.Context) error {
			if party, refusal = s.party(ctx, cmd.PartyID); refusal == nil {
				_, refusal = s.evidence(ctx, cmd.EvidenceIDs)
			}
			return passed(refusal)
		},
		lock: func(ctx context.Context, w *work) error { return w.lock(ctx, "", cmd.CounterpartCompanyID) },
		do: func(ctx context.Context, w *work) (object, error) {
			root := w.roots[cmd.CounterpartCompanyID]
			switch {
			case cmd.CounterpartCompanyID == w.self():
				return nil, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/counterpart_company_id", "A company is not its own counterpart")
			case root == nil && cmd.ExpectedVersion != 0, root != nil && root.Version != cmd.ExpectedVersion:
				return nil, staleVersion()
			case refusal != nil:
				return nil, refusal
			case root == nil:
				root = &postgres.Counterpart{Company: cmd.CounterpartCompanyID}
				w.roots[root.Company] = root
			}
			if err := w.guardParty(ctx, party, cmd.Side); err != nil {
				return nil, err
			}
			return w.register(ctx, root, registration.KindRegistered, postgres.Registration{State: registration.Open, PartyID: party.PartyID,
				PartyVersion: party.RowVersion, Side: cmd.Side, EvidenceIDs: cmd.EvidenceIDs})
		},
	})
}

// CloseCounterpart runs counterpart.close.
func (s Service) CloseCounterpart(ctx context.Context, cmd api.CloseCounterpart) (api.Receipt, error) {
	return s.run(ctx, cmd, cmd.CounterpartCompanyID, cmd.Reason, cmd.Validate(), &act{of: "counterpart_company_id",
		lock: func(ctx context.Context, w *work) error { return w.lock(ctx, "", cmd.CounterpartCompanyID) },
		do: func(ctx context.Context, w *work) (object, error) {
			root := w.roots[cmd.CounterpartCompanyID]
			switch {
			case root == nil:
				return nil, notFound("counterpart_company_id")
			case root.Version != cmd.ExpectedVersion:
				return nil, staleVersion()
			case root.State == registration.Closed:
				return nil, refuse("/args/counterpart_company_id", "The registration is closed")
			}
			history, err := postgres.Registrations(ctx, w.exec, w.scope, root.Company)
			if err != nil {
				return nil, err
			}
			last := history[len(history)-1]
			return w.register(ctx, root, registration.KindClosed, postgres.Registration{State: registration.Closed, PartyID: last.PartyID,
				PartyVersion: last.PartyVersion, Side: last.Side, EvidenceIDs: []string{}, Reason: cmd.Reason})
		},
	})
}

package application

import (
	"context"

	"go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/pty/internal/domain/profile"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// request is the ledger identity of cmd: its name, its idempotency key and the business arguments
// its request hash covers. Executing a command and reconciling it both take it from here. The
// arguments of a trading profile are its canonical content; without permitted payers they are those
// of the same request before payers existed (S5R-D21).
func request(cmd api.Command) (name, key string, args any) {
	switch c := cmd.(type) {
	case api.SaveParty:
		return api.CommandSaveParty, c.IdempotencyKey, saveArgs(c.PartyID, c.Name, c.Roles, addressesOf(c))
	case api.ConfirmParty:
		return api.CommandConfirmParty, c.IdempotencyKey, struct {
			ID       string
			Evidence []string
		}{c.PartyID, c.EvidenceIDs}
	case api.ReviseParty:
		return api.CommandReviseParty, c.IdempotencyKey, struct{ ID, Reason string }{c.PartyID, c.Reason}
	case api.DeactivateParty:
		return api.CommandDeactivateParty, c.IdempotencyKey, struct{ ID, Reason string }{c.PartyID, c.Reason}
	case api.SaveContact:
		return api.CommandSaveContact, c.IdempotencyKey, struct {
			ID, Name, Party string
			Emails          []string `json:",omitempty"`
		}{c.ContactID, c.Name, c.PartyID, c.Emails}
	case api.ConfirmContact:
		return api.CommandConfirmContact, c.IdempotencyKey, struct {
			ID       string
			Evidence []string
		}{c.ContactID, c.EvidenceIDs}
	case api.ReviseContact:
		return api.CommandReviseContact, c.IdempotencyKey, struct{ ID, Reason string }{c.ContactID, c.Reason}
	case api.VerifyServiceRole:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandVerifyServiceRole, key, c
	case api.SaveTradingProfile:
		return api.CommandSaveTradingProfile, c.IdempotencyKey, struct {
			ID      string
			Content profile.Content
		}{c.PartyID, profileContent(c).Canonical()}
	case api.PublishTradingProfile:
		return api.CommandPublishTradingProfile, c.IdempotencyKey, struct {
			ID       string
			Revision int64
			Evidence []string
			Reason   string
		}{c.PartyID, c.Revision, c.EvidenceIDs, c.Reason}
	case api.RecordScreening:
		return api.CommandRecordScreening, c.IdempotencyKey, struct {
			ID, Regulation string
			Revision       int64
		}{c.PartyID, c.RegulationID, c.RegulationRevision}
	case api.DecideScreening:
		return api.CommandDecideScreening, c.IdempotencyKey, struct {
			ID, Screening, Decision, Reason string
			Register                        bool
		}{c.PartyID, c.ScreeningID, c.Decision, c.Reason, c.RegisterPositive}
	case api.BlockParty:
		return api.CommandBlockParty, c.IdempotencyKey, struct{ ID, Reason string }{c.PartyID, c.Reason}
	}
	return "", "", nil
}

// Reconcile reports what became of cmd, sent earlier with its idempotency key, without executing
// it (api.Reconciler; contract 06, 动作对账).
func (s Service) Reconcile(ctx context.Context, cmd api.Command) (api.Reconciliation, error) {
	name, key, args := request(cmd)
	if name == "" {
		return api.Reconciliation{}, kernel.Reject(kernel.CodeSchemaInvalid, "/command", "")
	}
	hash, err := action.RequestHash(args)
	if err != nil {
		return api.Reconciliation{}, err
	}
	r, err := s.Ledger.Reconcile(ctx, name, key, hash)
	if err != nil {
		return api.Reconciliation{}, err
	}
	out := api.Reconciliation{State: r.State, ActionID: r.ActionID, ObjectID: r.ObjectID}
	if r.Result != nil {
		receipt := api.Receipt(*r.Result)
		out.Receipt = &receipt
	}
	return out, nil
}

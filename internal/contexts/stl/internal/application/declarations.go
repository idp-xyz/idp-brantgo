package application

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/insurance"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The declarations of insured shipments (WBS S8-01; api/creditinsurance.go; SM-STL-INSURANCE-DECLARATION, STL-INV-025).
// CreditInsuranceGuard v1 wrote what a shipment left on credit in the transaction it was confirmed in; FUL's
// ShipmentConfirmed (R30) then has its declaration opened, one for a shipment however often the event comes.

// declared is the outcome of a command on declaration x; its event carries fields besides the shipment and the order.
func declared(x *insurance.Declaration, event string, fields map[string]any) action.Outcome {
	fields["shipment_id"], fields["order_id"] = x.Shipment.ID, x.Shipment.OrderID
	return action.Outcome{ObjectID: x.Shipment.ID, RowVersion: x.Version, Status: x.Status, Events: []action.Event{{Type: event,
		AggregateType: "InsuranceDeclaration", AggregateID: x.Shipment.ID, AggregateVersion: x.Version, Fields: fields}}}
}

// openDeclaration runs insurance_declaration.open. zone, the company's, is read before the transaction.
type openDeclaration struct {
	s           Service
	shipmentID  string
	zone        *time.Location
	shipment    *insurance.Shipment
	declaration *insurance.Declaration
	replay      bool
}

func (h *openDeclaration) Prepare(ctx context.Context) (err error) {
	h.zone, err = h.s.companyZone(ctx, "/args/shipment_id")
	return err
}

func (h *openDeclaration) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.replay = false
	if h.declaration, err = postgres.LoadDeclaration(ctx, exec, scope(ctx), h.shipmentID, true); err != nil {
		return err
	}
	h.shipment, err = postgres.LoadInsuredShipment(ctx, exec, scope(ctx), h.shipmentID)
	return err
}

func (h *openDeclaration) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if x := h.declaration; x != nil {
		h.replay = true
		return action.Outcome{ObjectID: x.Shipment.ID, RowVersion: x.Version, Status: x.Status}, nil
	}
	if h.shipment == nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/shipment_id", "")
	}
	sc, s := scope(ctx), *h.shipment
	p, l, err := postgres.LoadInsured(ctx, exec, sc, s.LimitID, postgres.NoLock)
	if err != nil {
		return action.Outcome{}, err
	}
	x := insurance.Open(s, *p.Entries.Of(s.PolicyVersion).Terms, l, h.zone, fundAct(d, kernel.Instant(h.s.Clock.Now()), ""))
	if err = postgres.InsertDeclaration(ctx, exec, sc, x); err != nil {
		return action.Outcome{}, err
	}
	return declared(x, api.EventDeclarationOpened, map[string]any{"insured_limit_id": s.LimitID, "policy_id": s.PolicyID,
		"declare_by": api.FormatDate(x.DeclareBy)}), nil
}

func (s Service) openDeclaration(ctx context.Context, cmd api.OpenDeclaration, h *openDeclaration, run action.Handler) (api.Receipt, error) {
	res, err := s.run(ctx, action.Command{Name: api.CommandOpenDeclaration, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID}, cmd,
		cmd.Validate(), run)
	res.Replayed = res.Replayed || h.replay
	return res, err
}

// OpenDeclaration opens the declaration of an insured shipment (insurance_declaration.open). System only.
func (s Service) OpenDeclaration(ctx context.Context, cmd api.OpenDeclaration) (api.Receipt, error) {
	h := &openDeclaration{s: s, shipmentID: cmd.ShipmentID}
	return s.openDeclaration(ctx, cmd, h, h)
}

// DeclarationBasis is what PrepareDeclaration read before the consumer's transaction: the company's time zone, nil for a
// shipment that left on no insured credit, which nobody declares.
type DeclarationBasis struct{ Zone *time.Location }

// PrepareDeclaration reads what a confirmed shipment's declaration needs. A company without a profile in POL fails the
// delivery, which comes again.
func (s Service) PrepareDeclaration(ctx context.Context, shipmentID string) (DeclarationBasis, error) {
	insured := false
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		x, err := postgres.LoadInsuredShipment(ctx, exec, scope(ctx), shipmentID)
		insured = x != nil
		return err
	})
	if err != nil || !insured {
		return DeclarationBasis{}, err
	}
	zone, err := s.companyZone(ctx, "/args/shipment_id")
	return DeclarationBasis{Zone: zone}, err
}

// DeclareOnConfirmation applies FUL's ShipmentConfirmed eventID of shipmentID with b, read before the transaction: it opens
// the declaration of an insured shipment, under the event ID as idempotency key.
func (s Service) DeclareOnConfirmation(ctx context.Context, eventID, shipmentID string, b DeclarationBasis) error {
	if b.Zone == nil {
		return nil
	}
	h := &openDeclaration{s: s, shipmentID: shipmentID, zone: b.Zone}
	_, err := s.openDeclaration(ctx, api.OpenDeclaration{IdempotencyKey: CommandKey(eventID, ""), ShipmentID: shipmentID}, h, prepared{h})
	return err
}

// declarationChange is a command on the declaration of shipment id as change runs it.
func (s Service) declarationChange(id string, version int64, evidence []string, reason string,
	apply func(ctx context.Context, exec bentopg.Executor, x *insurance.Declaration, by fr.Act) (action.Outcome, error)) *change[insurance.Declaration] {
	return &change[insurance.Declaration]{s: s, path: "/args/shipment_id", version: version, evidence: evidence, reason: reason,
		load: func(ctx context.Context, exec bentopg.Executor) (*insurance.Declaration, error) {
			return postgres.LoadDeclaration(ctx, exec, scope(ctx), id, true)
		},
		stands: func(d authorization.Decision, x *insurance.Declaration) (bool, int64) {
			return d.Sees(x.OwnerActor, x.OwnerTeam), x.Version
		},
		apply: apply}
}

// declare is how a command states what was declared: step moves the declaration, which event reports.
func (s Service) declare(c api.RecordDeclaration, reason, event string,
	step func(*insurance.Declaration, insurance.Declared) error) *change[insurance.Declaration] {
	return s.declarationChange(c.ShipmentID, c.ExpectedVersion, c.EvidenceIDs, reason,
		func(ctx context.Context, exec bentopg.Executor, x *insurance.Declaration, by fr.Act) (action.Outcome, error) {
			amount, err := amountIn(x.Shipment.OnCredit.Currency(), c.Amount, "/args/amount")
			if err != nil {
				return action.Outcome{}, err
			}
			on, _ := api.Date(c.DeclaredOn)
			if err = step(x, insurance.Declared{On: on, Number: c.DeclarationNumber, Amount: amount, EvidenceIDs: c.EvidenceIDs, By: by}); err != nil {
				return action.Outcome{}, err
			}
			return declared(x, event, map[string]any{"declaration_number": c.DeclarationNumber, "declared_on": c.DeclaredOn}),
				postgres.SaveDeclaration(ctx, exec, scope(ctx), x)
		})
}

// RecordDeclaration states that a shipment was declared (insurance_declaration.record). Human only.
func (s Service) RecordDeclaration(ctx context.Context, cmd api.RecordDeclaration) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandRecordDeclaration, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID}, cmd,
		cmd.Validate(), s.declare(cmd, "", api.EventDeclarationRecorded, (*insurance.Declaration).Record))
}

// CorrectDeclaration states anew what was declared (insurance_declaration.correct). Human only.
func (s Service) CorrectDeclaration(ctx context.Context, cmd api.CorrectDeclaration) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandCorrectDeclaration, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), s.declare(cmd.Declared(), cmd.Reason, api.EventDeclarationCorrected, (*insurance.Declaration).Correct))
}

// DismissDeclaration states that a shipment is not to be declared (insurance_declaration.dismiss). Human only, not who
// recorded the terms of the buyer limit the goods left under.
func (s Service) DismissDeclaration(ctx context.Context, cmd api.DismissDeclaration) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandDismissDeclaration, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), s.declarationChange(cmd.ShipmentID, cmd.ExpectedVersion, cmd.EvidenceIDs, cmd.Reason,
		func(ctx context.Context, exec bentopg.Executor, x *insurance.Declaration, by fr.Act) (action.Outcome, error) {
			l, err := postgres.LoadBuyerLimit(ctx, exec, scope(ctx), x.Shipment.LimitID, postgres.NoLock)
			if err != nil {
				return action.Outcome{}, err
			}
			if err = x.Dismiss(l.Entries.Of(x.Shipment.LimitVersion).By.By.ID, cmd.EvidenceIDs, by); err != nil {
				return action.Outcome{}, err
			}
			return declared(x, api.EventDeclarationDismissed, map[string]any{}), postgres.SaveDeclaration(ctx, exec, scope(ctx), x)
		}))
}

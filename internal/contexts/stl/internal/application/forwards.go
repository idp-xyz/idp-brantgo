package application

import (
	"context"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fxforward"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Forward exchange contracts (WBS S8-01; api/forwards.go; the rules are domain package fxforward's). What a command names
// of POL (R33: the currencies, the bank account, the company's time zone), TRD (R32: the orders) and EVD (R75) it reads
// before STL's transaction. A delivery is fund.record's (fund.go), which locks the contract FOR UPDATE after the receipt it
// sells of, so that two deliveries never take the same rest.

func forwardOutcome(x *fxforward.Contract, status, event string, fields map[string]any) action.Outcome {
	fields["forward_id"] = x.ID
	return action.Outcome{ObjectID: x.ID, RowVersion: x.Version, Status: status, Events: []action.Event{{Type: event, AggregateType: "FxForward",
		AggregateID: x.ID, AggregateVersion: x.Version, Fields: fields}}}
}

func hedgedIDs(orders []fxforward.Hedge) []string {
	ids := make([]string, len(orders))
	for i, o := range orders {
		ids[i] = o.OrderID
	}
	return ids
}

// hedgedOrders asks TRD for the orders a command names.
func (s Service) hedgedOrders(ctx context.Context, orders []api.ForwardOrder) (map[string]Order, error) {
	if len(orders) == 0 {
		return nil, nil
	}
	ids := make([]string, len(orders))
	for i, o := range orders {
		ids[i] = o.OrderID
	}
	return s.Upstream.Orders.ResolveOrders(ctx, ids)
}

// hedges are the orders a command names with their amounts in the sold currency c, which is the orders' currency.
func hedges(orders []api.ForwardOrder, found map[string]Order, c kernel.Currency) ([]fxforward.Hedge, error) {
	out := make([]fxforward.Hedge, len(orders))
	for i, o := range orders {
		path := "/args/orders/" + strconv.Itoa(i)
		x, ok := found[o.OrderID]
		if !ok {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, path+"/order_id", "TRD shows no such order")
		}
		if code := orderCurrencyOf(x); code != c.Code() {
			return nil, api.Reject(api.CodeFXScopeMismatch, path+"/order_id", "The order is in "+code+", the contract sells "+c.Code())
		}
		m, err := amountIn(c, o.Amount, path+"/amount")
		if err != nil {
			return nil, err
		}
		out[i] = fxforward.Hedge{OrderID: o.OrderID, Amount: m}
	}
	return out, nil
}

// recordForward runs fx_forward.record.
type recordForward struct {
	s        Service
	cmd      api.RecordFXForward
	zone     *time.Location
	configs  map[string]polapi.ResolvedConfig
	sources  map[string]bool
	orders   map[string]Order
	existing *fxforward.Contract
}

func (h *recordForward) Prepare(ctx context.Context) (err error) {
	c := h.cmd
	if h.zone, err = h.s.companyZone(ctx, "/args/trade_date"); err != nil {
		return err
	}
	refs := map[string]polapi.ConfigRef{"/args/sold_currency": polRef(c.SoldCurrency), "/args/bought_currency": polRef(c.BoughtCurrency)}
	if a := c.Bank.BankAccount; a != nil {
		refs["/args/bank/bank_account"] = polRef(*a)
	}
	if h.configs, err = h.s.resolveConfigs(ctx, h.s.Clock.Now(), refs); err != nil {
		return err
	}
	if h.sources, err = h.s.resolveEvidence(ctx, c.EvidenceIDs); err != nil {
		return err
	}
	h.orders, err = h.s.hedgedOrders(ctx, c.Orders)
	return err
}

func (h *recordForward) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.existing, err = postgres.LoadForward(ctx, exec, scope(ctx), h.cmd.ForwardID, false)
	return err
}

func (h *recordForward) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, c, now := scope(ctx), h.cmd, kernel.Instant(h.s.Clock.Now())
	if h.existing != nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/forward_id", "The contract ID is taken: the terms of a contract never change")
	}
	if err := evidenceFound(h.sources, c.EvidenceIDs, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	x := fxforward.Contract{ID: c.ForwardID, Number: c.ContractNumber, Bank: fxforward.Bank{Name: c.Bank.Name}, SoldRevision: c.SoldCurrency.Revision,
		BoughtRevision: c.BoughtCurrency.Revision, Zone: h.zone, EvidenceIDs: c.EvidenceIDs, OwnerTeam: d.Team, Recorded: fundAct(d, now, "")}
	sold, err := currencyOf(h.configs["/args/sold_currency"], "/args/sold_currency")
	if err != nil {
		return action.Outcome{}, err
	}
	if x.Bought, err = currencyOf(h.configs["/args/bought_currency"], "/args/bought_currency"); err != nil {
		return action.Outcome{}, err
	}
	if a := c.Bank.BankAccount; a != nil {
		const path = "/args/bank/bank_account"
		rc := h.configs[path]
		if err = rc.Check(path); err != nil {
			return action.Outcome{}, err
		}
		switch b := rc.Data.BankAccount; {
		case b == nil:
			return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, path, "Not a bank account")
		case b.OwnerKind != fr.OwnerCompany || b.OwnerID != string(sc.Company):
			return action.Outcome{}, api.Reject(api.CodePartyEntityMismatch, path, "The bank account belongs to "+b.OwnerKind+" "+b.OwnerID+
				", not to this company")
		}
		x.Bank = fxforward.Bank{AccountID: a.ConfigID, AccountRevision: a.Revision}
	}
	for _, path := range []string{"/args/sold_currency", "/args/bought_currency", "/args/bank/bank_account"} {
		if rc, ok := h.configs[path]; ok {
			if err = guardConfig(ctx, exec, rc.Ref, rc.ContentHash, now, path); err != nil {
				return action.Outcome{}, err
			}
		}
	}
	if other, err := postgres.ForwardByNumber(ctx, exec, sc, x.Bank, c.ContractNumber); err != nil {
		return action.Outcome{}, err
	} else if other != "" {
		return action.Outcome{}, api.Reject(api.CodeBusinessKeyConflict, "/args/contract_number", "Contract "+other+" of this bank has this number")
	}
	if x.Sold, err = amountIn(sold, c.SoldAmount, "/args/sold_amount"); err != nil {
		return action.Outcome{}, err
	}
	orders, err := hedges(c.Orders, h.orders, sold)
	if err != nil {
		return action.Outcome{}, err
	}
	x.Rate, _ = kernel.ParseDecimal(c.Rate, api.RateFormat)
	x.Traded, _ = api.Date(c.TradeDate)
	x.From, _ = api.Date(c.DeliverFrom)
	x.Until, _ = api.Date(c.DeliverUntil)
	out, err := fxforward.New(x, orders)
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.InsertForward(ctx, exec, sc, out); err != nil {
		return action.Outcome{}, err
	}
	return forwardOutcome(out, api.ForwardRecorded, api.EventFXForwardRecorded, map[string]any{"contract_number": out.Number,
		"order_ids": hedgedIDs(orders)}), nil
}

// RecordFXForward records a forward exchange contract (fx_forward.record). Human only.
func (s Service) RecordFXForward(ctx context.Context, cmd api.RecordFXForward) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandRecordFXForward, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ForwardID}, cmd,
		cmd.Validate(), &recordForward{s: s, cmd: cmd})
}

// forwardChange is a command on contract id as change runs it.
func (s Service) forwardChange(id string, version int64, evidence []string, reason string,
	apply func(ctx context.Context, exec bentopg.Executor, x *fxforward.Contract, by fr.Act) (action.Outcome, error)) *change[fxforward.Contract] {
	return &change[fxforward.Contract]{s: s, path: "/args/forward_id", version: version, evidence: evidence, reason: reason,
		load: func(ctx context.Context, exec bentopg.Executor) (*fxforward.Contract, error) {
			return postgres.LoadForward(ctx, exec, scope(ctx), id, true)
		},
		stands: func(d authorization.Decision, x *fxforward.Contract) (bool, int64) {
			return d.Sees(x.Recorded.By.ID, x.OwnerTeam), x.Version
		},
		apply: apply}
}

// assignOrders runs fx_forward.assign_orders: change, with the orders read from TRD before the transaction.
type assignOrders struct {
	*change[fxforward.Contract]
	names []api.ForwardOrder
	found map[string]Order
}

func (h *assignOrders) Prepare(ctx context.Context) (err error) {
	h.found, err = h.s.hedgedOrders(ctx, h.names)
	return err
}

// AssignForwardOrders states anew the orders a contract hedges (fx_forward.assign_orders). Human only.
func (s Service) AssignForwardOrders(ctx context.Context, cmd api.AssignForwardOrders) (api.Receipt, error) {
	h := &assignOrders{names: cmd.Orders}
	h.change = s.forwardChange(cmd.ForwardID, cmd.ExpectedVersion, nil, cmd.Reason,
		func(ctx context.Context, exec bentopg.Executor, x *fxforward.Contract, by fr.Act) (action.Outcome, error) {
			orders, err := hedges(cmd.Orders, h.found, x.Sold.Currency())
			if err != nil {
				return action.Outcome{}, err
			}
			if err = x.Assign(orders, by); err != nil {
				return action.Outcome{}, err
			}
			return forwardOutcome(x, api.ForwardRecorded, api.EventFXForwardOrdersAssigned, map[string]any{"assignment_version": len(x.Assignments),
				"order_ids": hedgedIDs(orders)}), postgres.SaveAssignment(ctx, exec, scope(ctx), x)
		})
	return s.run(ctx, action.Command{Name: api.CommandAssignForwardOrders, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ForwardID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), h)
}

// CloseOutFXForward closes out what is left of a contract (fx_forward.close_out). Human only, not who recorded it.
func (s Service) CloseOutFXForward(ctx context.Context, cmd api.CloseOutFXForward) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandCloseOutFXForward, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ForwardID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), s.forwardChange(cmd.ForwardID, cmd.ExpectedVersion, cmd.EvidenceIDs, cmd.Reason,
		func(ctx context.Context, exec bentopg.Executor, x *fxforward.Contract, by fr.Act) (action.Outcome, error) {
			amount, err := amountIn(x.Sold.Currency(), cmd.Amount, "/args/amount")
			if err != nil {
				return action.Outcome{}, err
			}
			gain, err := signedAmountIn(x.Bought, cmd.GainLoss, "/args/gain_loss")
			if err != nil {
				return action.Outcome{}, err
			}
			if err = x.CloseOut(amount, gain, cmd.EvidenceIDs, by); err != nil {
				return action.Outcome{}, err
			}
			return forwardOutcome(x, api.ForwardClosedOut, api.EventFXForwardClosedOut, map[string]any{"seq": len(x.CloseOuts)}),
				postgres.SaveCloseOut(ctx, exec, scope(ctx), x)
		}))
}

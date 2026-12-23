package application

import (
	"context"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	bs "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/bankstatement"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fxforward"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Funds, applications and order accounts (unit B2a). Their upstreams are POL (R33: the currency and
// the company's bank_account, ConfigGuard v1 inside the transaction), PTY (R43: the counterparty),
// EVD (R75: the bank evidence) and TRD (R32: the order's payment stages, through Orders), all read
// before STL's transaction. Inside it STL locks its own roots FOR UPDATE — the fund record and the
// order account in ID order (tactical lockOrder), or the source a refund, return or conversion draws
// on — then the ledger locks the authority guard, then POL's ConfigGuard locks the revisions
// fund.record and order_account.open decide by FOR SHARE. STL publishes PaymentConditionGuard v1
// (R45, api/payment.go) for FUL and FundRecordRef v1 (R38) for CNX.

// fundEvent is an Outbox event of a FundRecord aggregate at its version.
func fundEvent(typ string, f *fr.FundRecord, fields map[string]any) action.Event {
	fields["fund_record_id"], fields["fund_record_version"] = f.ID, f.Version
	return action.Event{Type: typ, AggregateType: "FundRecord", AggregateID: f.ID, AggregateVersion: f.Version, Fields: fields}
}

func fundAct(d authorization.Decision, at time.Time, reason string) fr.Act {
	return fr.Act{By: d.Actor, Epoch: d.Epoch, At: at, Reason: reason}
}

// evidenceFound checks the EVD sources at path.
func evidenceFound(found map[string]bool, ids []string, path string) error {
	for j, e := range ids {
		if !found[e] {
			return kernel.Reject(kernel.CodeReferenceInvalid, path+"/"+strconv.Itoa(j), "EVD shows no such source")
		}
	}
	return nil
}

func (s Service) resolveEvidence(ctx context.Context, ids []string) (map[string]bool, error) {
	found, err := s.Upstream.Sources.ResolveSources(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for id := range found {
		out[id] = true
	}
	return out, nil
}

// currencyOf checks a resolved currency revision at path and returns its currency.
func currencyOf(rc polapi.ResolvedConfig, path string) (kernel.Currency, error) {
	if err := rc.Check(path); err != nil {
		return kernel.Currency{}, err
	}
	if rc.Data.Currency == nil {
		return kernel.Currency{}, kernel.Reject(kernel.CodeReferenceInvalid, path, "Not a currency")
	}
	return kernel.NewCurrency(rc.Data.Currency.Code, rc.Data.Currency.MinorUnits)
}

func amountIn(c kernel.Currency, s, path string) (kernel.Money, error) {
	m, err := kernel.ParseAmount(c, s)
	if err != nil {
		return kernel.Money{}, kernel.Reject(kernel.CodeInvalidKnownValue, path, "More fractional digits than "+c.Code()+" has")
	}
	return m, nil
}

// recordFund runs fund.record (D-16: human only, bank evidence). Before the transaction it reads the
// counterparty (PTY), the evidence (EVD), the currency and the bank account (POL); inside it, it
// locks the source a refund, return or conversion draws on FOR UPDATE, then the forward exchange
// contract a conversion delivers under (S8-01, STL-INV-026), re-checks both POL revisions with
// ConfigGuard and writes the record. A record made from a line of a bank statement (S8-03) also locks the
// statement, last, and is matched with the line (STL-INV-029).
//
// S7-12 batch 4: the record is written with its formal number, which POL issues in the preparation
// (numbers.go): of document type fund_receipt (收款单) when the money comes in, fund_payment (付款单) when it
// goes out — the direction the record's rules give it (fundrecord.Record: a receipt, a non-goods receipt and
// a conversion come in, a payment and a refund go out, a returned remittance goes the other way than its
// source), never another member.
type recordFund struct {
	s        Service
	cmd      api.RecordFund
	party    *ptyapi.PartyRef
	sources  map[string]bool
	currency polapi.ResolvedConfig
	account  polapi.ResolvedConfig
	rows     fundRows
	remedy   remedyCite
	number   string // the record's number POL issued in the preparation (S7-12 batch 4)
	numbered string // the direction of the money the number was taken for
}

// fundRows are STL's own rows fund.record is judged on: the record its ID names already, the one it draws on, the
// contract a conversion delivers under (S8-01) and the line of a bank statement it is made from (S8-03).
type fundRows struct {
	existing, source *fr.FundRecord
	forward          *fxforward.Contract
	statement        *postgres.BankStatement
	line             *postgres.BankLine
}

// read returns them. With forUpdate the source is locked, then the contract, then the statement.
func (h *recordFund) read(ctx context.Context, exec bentopg.Executor, forUpdate bool) (r fundRows, err error) {
	sc, c := scope(ctx), h.cmd
	if c.SourceFundRecordID != "" {
		if r.source, err = postgres.LoadFund(ctx, exec, sc, c.SourceFundRecordID, forUpdate); err != nil {
			return r, err
		}
	}
	if c.FX != nil && c.FX.ForwardID != "" {
		if r.forward, err = postgres.LoadForward(ctx, exec, sc, c.FX.ForwardID, forUpdate); err != nil {
			return r, err
		}
	}
	if l := c.StatementLine; l != nil {
		if r.statement, err = postgres.LoadBankStatement(ctx, exec, sc, l.StatementID, forUpdate); err != nil {
			return r, err
		}
		if r.line, err = postgres.LoadBankLine(ctx, exec, sc, l.StatementID, l.Line); err != nil {
			return r, err
		}
	}
	r.existing, err = postgres.LoadFund(ctx, exec, sc, c.FundRecordID, false)
	return r, err
}

// Prepare reads the counterparty (PTY), the evidence (EVD), the currency and bank account (POL) and the
// remedy a refund settles (CLM), refusing as before; then it judges the record with judge on STL's own rows
// as read — the fund record ID, the source a refund, return or conversion draws on and what is drawn on it,
// the bank reference — without a lock and without POL's ConfigGuard, which runs in the transaction only
// (design 3.8), and, when the command would record it, POL issues its number (S7-12 batch 4; number.issue as
// the recording human, NumberIssue v1, R33; document type by the record's direction and no sequence: the
// company's rule in force for the type, no other; business reference the fund record ID). A record the state
// as read refuses takes no number and is not refused here: the transaction decides, as before.
func (h *recordFund) Prepare(ctx context.Context) error {
	h.number, h.numbered = "", ""
	if err := h.prepareFacts(ctx); err != nil {
		return err
	}
	var f *fr.FundRecord
	err := h.s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		r, err := h.read(ctx, exec, false)
		if err != nil {
			return err
		}
		if f, err = h.judge(ctx, exec, d, r, kernel.Instant(h.s.Clock.Now()), false); err == nil {
			_, err = h.matched(r, f, d)
		}
		return err
	})
	if err != nil || f == nil {
		return passed(err) // the transaction decides, and takes no number
	}
	if f.Direction == fr.In {
		h.number, err = h.s.issueNumber(ctx, api.CommandRecordFund, h.cmd.IdempotencyKey, polapi.DocumentTypeFundReceipt, f.ID,
			"/args/fund_record_id")
	} else {
		h.number, err = h.s.issueNumber(ctx, api.CommandRecordFund, h.cmd.IdempotencyKey, polapi.DocumentTypeFundPayment, f.ID,
			"/args/fund_record_id")
	}
	h.numbered = f.Direction
	return err
}

// prepareFacts reads what fund.record names upstream, before its transaction.
func (h *recordFund) prepareFacts(ctx context.Context) error {
	c := h.cmd
	if c.CounterpartyID != "" {
		parties, err := h.s.Upstream.Parties.ResolveParties(ctx, ptyapi.Resolve{PartyIDs: []string{c.CounterpartyID}})
		if err != nil {
			return err
		}
		if p, ok := parties.Parties[c.CounterpartyID]; ok {
			h.party = &p
		}
	}
	var err error
	if h.sources, err = h.s.resolveEvidence(ctx, c.EvidenceIDs); err != nil {
		return err
	}
	configs, err := h.s.resolveConfigs(ctx, h.s.Clock.Now(), map[string]polapi.ConfigRef{"/args/currency": polRef(c.Currency),
		"/args/bank_account": polRef(c.BankAccount)})
	if err == nil {
		h.currency, h.account = configs["/args/currency"], configs["/args/bank_account"]
	}
	if err != nil {
		return err
	}
	h.remedy, err = h.s.readRemedy(ctx, c.ClaimID, c.RemedyID, clmapi.KindRefund)
	return err
}

func (h *recordFund) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.rows, err = h.read(ctx, exec, true)
	return err
}

// judge judges the record by d's actor at now on STL's own rows r — read under the transaction's
// locks, or as they are in the preparation — every check of the command in its order: the fund record ID not
// taken (existing), the counterparty, the source the record draws on (source) and the contract a conversion
// delivers under (forward) seen by the actor, the evidence, the currency and bank account, POL's ConfigGuard of both (guard: in the transaction only), the
// bank reference not recorded on the account, the amounts, the record's rules against its source and the
// contract, and the remedy a refund settles, not settled already. It returns the record the command writes, without its number.
func (h *recordFund) judge(ctx context.Context, exec bentopg.Executor, d authorization.Decision, r fundRows, now time.Time,
	guard bool) (*fr.FundRecord, error) {
	sc, c, existing, source, forward := scope(ctx), h.cmd, r.existing, r.source, r.forward
	switch {
	case existing != nil:
		return nil, kernel.Reject(kernel.CodeInvalidState, "/args/fund_record_id", "The fund record ID is taken")
	case c.CounterpartyID != "" && (h.party == nil || h.party.Status != ptyapi.StatusConfirmed):
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/counterparty_id", "PTY shows no such confirmed party")
	case c.SourceFundRecordID != "" && (source == nil || !d.Sees(source.OwnerActor, source.OwnerTeam)):
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/source_fund_record_id", "STL has no such fund record")
	case c.FX != nil && c.FX.ForwardID != "" && (forward == nil || !d.Sees(forward.Recorded.By.ID, forward.OwnerTeam)):
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/fx/forward_id", "STL has no such forward exchange contract")
	}
	if err := evidenceFound(h.sources, c.EvidenceIDs, "/args/evidence_ids"); err != nil {
		return nil, err
	}
	cur, err := currencyOf(h.currency, "/args/currency")
	if err != nil {
		return nil, err
	}
	if err = h.account.Check("/args/bank_account"); err != nil {
		return nil, err
	}
	bank := h.account.Data.BankAccount
	if bank == nil {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/bank_account", "Not a bank account")
	}
	if guard {
		if err = guardConfig(ctx, exec, polRef(c.Currency), h.currency.ContentHash, now, "/args/currency"); err != nil {
			return nil, err
		}
		if err = guardConfig(ctx, exec, polRef(c.BankAccount), h.account.ContentHash, now, "/args/bank_account"); err != nil {
			return nil, err
		}
	}
	if taken, err := postgres.FundByReference(ctx, exec, sc, c.BankAccount.ConfigID, c.BankReference); err != nil || taken != "" {
		if err == nil {
			err = api.Reject(api.CodeBusinessKeyConflict, "/args/bank_reference", "The bank reference is recorded on the account as "+taken)
		}
		return nil, err
	}
	in := fr.Input{ID: c.FundRecordID, Kind: c.FundKind, CounterpartyID: c.CounterpartyID, Currency: cur, CurrencyRevision: c.Currency.Revision,
		Account: fr.BankAccount{ID: c.BankAccount.ConfigID, Revision: c.BankAccount.Revision, OwnerKind: bank.OwnerKind, OwnerID: bank.OwnerID,
			Currency: bank.Currency, Purpose: bank.Purpose}, Company: string(sc.Company), BankReference: c.BankReference, EvidenceIDs: c.EvidenceIDs,
		By: fundAct(d, now, ""), Team: d.Team}
	if l := c.StatementLine; l != nil {
		in.Line = &fr.Line{StatementID: l.StatementID, No: l.Line}
	}
	in.ValueDate, _ = kernel.ParseTimestamp(c.ValueDate)
	if in.Received, err = amountIn(cur, c.ReceivedAmount, "/args/received_amount"); err != nil {
		return nil, err
	}
	for _, m := range []struct {
		s, path string
		to      **kernel.Money
	}{{c.RemittedAmount, "/args/remitted_amount", &in.Remitted}, {c.BankCharges, "/args/bank_charges", &in.BankCharges}} {
		if m.s != "" {
			v, err := amountIn(cur, m.s, m.path)
			if err != nil {
				return nil, err
			}
			*m.to = &v
		}
	}
	if source != nil {
		entries, err := postgres.FundEntries(ctx, exec, sc, source)
		if err != nil {
			return nil, err
		}
		in.Source = &fr.Source{Record: source, Entries: entries}
	}
	if x := c.FX; x != nil && source != nil {
		fx := &fr.FX{ForwardID: x.ForwardID}
		if fx.Sold, err = amountIn(source.Currency(), x.SoldAmount, "/args/fx/sold_amount"); err != nil {
			return nil, err
		}
		fee := x.Fee
		if fee == "" {
			fee = "0"
		}
		if fx.Fee, err = amountIn(cur, fee, "/args/fx/fee"); err != nil {
			return nil, err
		}
		fx.Rate, _ = kernel.ParseDecimal(x.BankRate, api.RateFormat)
		in.FX = fx
	}
	f, err := fr.Record(in)
	if err != nil {
		return nil, err
	}
	if forward != nil {
		if err = forward.Deliver(f.FX.Sold, f.Currency(), f.FX.Rate, f.ValueDate); err != nil {
			return nil, err
		}
	}
	if h.remedy.set {
		customer := ""
		if source != nil {
			customer = source.CounterpartyID
		}
		if err = matchRemedy(h.remedy, c.OrderID, customer, f.Received, "/args/received_amount"); err != nil {
			return nil, err
		}
		// The remedy settled already, by a refund or a credit note before (STL's own row, read without a lock: a
		// preparation takes no number for it; two settlements at once still meet at the primary key, settledRemedy).
		settled, err := postgres.RemedySettled(ctx, exec, sc, h.remedy.req.ClaimID, h.remedy.req.RemedyID)
		if err != nil {
			return nil, err
		}
		if settled {
			return nil, remedySettled()
		}
	}
	return f, nil
}

// matched ends the line of a bank statement that f is made from in f, which states what the line says (STL-INV-029); nil
// for a record made from none.
func (h *recordFund) matched(r fundRows, f *fr.FundRecord, d authorization.Decision) (*bs.Decision, error) {
	if h.cmd.StatementLine == nil {
		return nil, nil
	}
	if r.line == nil || d.DataScope != authorization.DataScopeCompany {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/statement_line", "STL has no such line of a bank statement")
	}
	dec, err := r.line.Record(&r.statement.Statement, bs.Movements(f, r.source)[0], f.ValueDate, f.BankReference, f.Recorded)
	return &dec, err
}

func (h *recordFund) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, c, now := scope(ctx), h.cmd, kernel.Instant(h.s.Clock.Now())
	f, err := h.judge(ctx, exec, d, h.rows, now, true)
	if err != nil {
		return action.Outcome{}, err
	}
	match, err := h.matched(h.rows, f, d)
	if err != nil {
		return action.Outcome{}, err
	}
	if err = checkPrepared(h.number, h.numbered, f.Direction); err != nil {
		return action.Outcome{}, err
	}
	f.Number = h.number
	if err = postgres.InsertFund(ctx, exec, sc, f); err != nil {
		return action.Outcome{}, err
	}
	if match != nil {
		if err = postgres.SaveBankDecision(ctx, exec, sc, f.Line.StatementID, &h.rows.line.Line, *match); err != nil {
			return action.Outcome{}, err
		}
	}
	if h.remedy.set {
		minor := f.Received.Minor().Int64()
		if err = postgres.InsertRemedySettlement(ctx, exec, sc, postgres.RemedySettlement{ClaimID: h.remedy.req.ClaimID, RemedyID: h.remedy.req.RemedyID,
			Kind: "refund", SettlementID: f.ID, OrderID: c.OrderID, AmountMinor: minor, Currency: f.Received.Currency().Code(), RecordedAt: now}); err != nil {
			return action.Outcome{}, settledRemedy(err)
		}
	}
	fields := map[string]any{"kind": f.Kind, "direction": f.Direction, "number": f.Number} // number: S7-12 batch 4
	if f.SourceID != "" {
		fields["source_fund_record_id"] = f.SourceID
	}
	return action.Outcome{ObjectID: f.ID, RowVersion: f.Version, Status: f.Status, Events: []action.Event{fundEvent(api.EventFundRecorded, f, fields)}}, nil
}

// RecordFund records a fund record (fund.record) with its formal number (S7-12 batch 4; POL document type
// fund_receipt or fund_payment by the money's direction). Human only. Prepared again when the transaction
// would record what its preparation took no number for (runNumbered).
func (s Service) RecordFund(ctx context.Context, cmd api.RecordFund) (api.FundRecordReceipt, error) {
	res, err := s.runNumbered(ctx, api.CommandRecordFund, cmd.FundRecordID, "/args/fund_record_id", func() (api.Receipt, error) {
		h := &recordFund{s: s, cmd: cmd}
		return s.run(ctx, action.Command{Name: api.CommandRecordFund, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.FundRecordID}, cmd,
			cmd.Validate(), h)
	})
	if err != nil {
		return api.FundRecordReceipt{}, err
	}
	return s.fundReceipt(ctx, res)
}

// resolveDifference runs fund.resolve_difference (SM-STL-FUND; D-16: human only, credit manager,
// independent of the recorder): before the transaction it reads the evidence (EVD); inside it, it
// locks the fund record FOR UPDATE, checks its version and appends the resolution.
type resolveDifference struct {
	s       Service
	cmd     api.ResolveFundDifference
	sources map[string]bool
	fund    *fr.FundRecord
}

func (h *resolveDifference) Prepare(ctx context.Context) error {
	var err error
	h.sources, err = h.s.resolveEvidence(ctx, h.cmd.EvidenceIDs)
	return err
}

func (h *resolveDifference) Lock(ctx context.Context, exec bentopg.Executor) error {
	var err error
	h.fund, err = postgres.LoadFund(ctx, exec, scope(ctx), h.cmd.FundRecordID, true)
	return err
}

func (h *resolveDifference) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	c, f, now := h.cmd, h.fund, kernel.Instant(h.s.Clock.Now())
	if f == nil || !d.Sees(f.OwnerActor, f.OwnerTeam) {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/fund_record_id", "")
	}
	if f.Version != c.ExpectedVersion {
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	if err := evidenceFound(h.sources, c.EvidenceIDs, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	amount, err := amountIn(f.Currency(), c.Amount, "/args/amount")
	if err != nil {
		return action.Outcome{}, err
	}
	from := f.Version
	if err = f.Resolve(c.Resolution, amount, c.EvidenceIDs, fundAct(d, now, c.Reason)); err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.SaveResolution(ctx, exec, scope(ctx), f, from); err != nil {
		return action.Outcome{}, err
	}
	e := fundEvent(api.EventFundDifferenceResolved, f, map[string]any{"resolution": c.Resolution, "seq": len(f.Resolutions)})
	return action.Outcome{ObjectID: f.ID, RowVersion: f.Version, Status: f.Status, Events: []action.Event{e}}, nil
}

// ResolveFundDifference resolves part or all of a receipt's unexplained difference
// (fund.resolve_difference). Human only, not the recorder.
func (s Service) ResolveFundDifference(ctx context.Context, cmd api.ResolveFundDifference) (api.FundRecordReceipt, error) {
	h := &resolveDifference{s: s, cmd: cmd}
	res, err := s.run(ctx, action.Command{Name: api.CommandResolveDifference, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.FundRecordID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), h)
	if err != nil {
		return api.FundRecordReceipt{}, err
	}
	return s.fundReceipt(ctx, res)
}

// fundReceipt completes res with the stored fund record's balances.
func (s Service) fundReceipt(ctx context.Context, res api.Receipt) (api.FundRecordReceipt, error) {
	out := api.FundRecordReceipt{Receipt: res}
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sc := scope(ctx)
		f, err := postgres.LoadFund(ctx, exec, sc, res.ObjectID, false)
		if err != nil || f == nil {
			return err
		}
		e, err := postgres.FundEntries(ctx, exec, sc, f)
		if err != nil {
			return err
		}
		out.FundKind, out.Currency, out.ReceivedMinor = f.Kind, f.Currency().Code(), f.Received.MinorString()
		out.DifferenceMinor, out.UnexplainedMinor, out.AvailableMinor = f.Difference().MinorString(), f.Unexplained().MinorString(),
			f.Available(e).MinorString()
		return nil
	})
	return out, err
}

package application

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Opening balances (S5 unit C10, WBS S5-20; STL-INV-012; MD-50; baseline 11.2; STL-OB-01, CN-AT16 STL half).
//
// opening_balance.record (human only, treasury) reads before STL's transaction the counterparty (PTY, R43), the
// evidence (EVD, R75: the source document's 期初来源) and the currency — and for a prepayment the company's bank
// account — (POL, R33). In the transaction it locks, for an opening receivable, the customer's CustomerCredit root
// FOR UPDATE when there is one (a credit.reserve of the customer reads the receivables under that lock: it either
// committed before and the exposure counted no opening receivable, or it waits and counts it); then the ledger
// locks the authority guard FOR SHARE, and for a prepayment POL's ConfigGuard v1 the currency and bank account
// revisions FOR SHARE (R33 guard lock, as fund.record). It writes one aggregate: the opening statement with its
// installments, or the opening fund record, and the opening item. Two records of one source document race on the
// opening item's partial unique indexes: the second waits and fails, and the ledger's retry finds the item
// standing (OPENING_BALANCE_DUPLICATE). STL locks no upstream row.

// recordOpening runs opening_balance.record.
type recordOpening struct {
	s        Service
	cmd      api.RecordOpening
	party    *ptyapi.PartyRef
	evidence map[string]bool
	currency polapi.ResolvedConfig
	account  polapi.ResolvedConfig

	standing *settlement.Opening
	taken    bool
}

func (h *recordOpening) Prepare(ctx context.Context) error {
	c := h.cmd
	parties, err := h.s.Upstream.Parties.ResolveParties(ctx, ptyapi.Resolve{PartyIDs: []string{c.CounterpartyID}})
	if err != nil {
		return err
	}
	h.party = nil
	if p, ok := parties.Parties[c.CounterpartyID]; ok {
		h.party = &p
	}
	if h.evidence, err = h.s.resolveEvidence(ctx, c.EvidenceIDs); err != nil {
		return err
	}
	refs := map[string]polapi.ConfigRef{"/args/currency": polRef(c.Currency)}
	if c.BankAccount != nil {
		refs["/args/bank_account"] = polRef(*c.BankAccount)
	}
	configs, err := h.s.resolveConfigs(ctx, h.s.Clock.Now(), refs)
	if err != nil {
		return err
	}
	h.currency, h.account = configs["/args/currency"], configs["/args/bank_account"]
	return nil
}

func (h *recordOpening) Lock(ctx context.Context, exec bentopg.Executor) error {
	sc, c := scope(ctx), h.cmd
	h.standing, h.taken = nil, false
	if c.OpeningKind == api.OpeningReceivable {
		if _, err := postgres.LoadRoot(ctx, exec, sc, c.CounterpartyID, true); err != nil {
			return err
		}
	}
	var err error
	if h.standing, err = postgres.StandingOpening(ctx, exec, sc, c.OpeningKind, c.CounterpartyID, c.Source.Document); err != nil {
		return err
	}
	o, err := postgres.LoadOpening(ctx, exec, sc, c.OpeningID, false)
	if err != nil || o != nil {
		h.taken = o != nil
		return err
	}
	st, err := postgres.LoadStatement(ctx, exec, sc, c.OpeningID, false)
	if err != nil || st != nil {
		h.taken = st != nil
		return err
	}
	f, err := postgres.LoadFund(ctx, exec, sc, c.OpeningID, false)
	h.taken = f != nil
	return err
}

// partyRole is the PTY role the counterparty of an opening item of kind holds.
func partyRole(kind string) string {
	if kind == api.OpeningPayable || kind == api.OpeningSupplierPrepayment {
		return ptyapi.RoleSupplier
	}
	return ptyapi.RoleCustomer
}

func (h *recordOpening) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	sc, c, now := scope(ctx), h.cmd, kernel.Instant(h.s.Clock.Now())
	if err := settlement.Duplicate(h.standing); err != nil {
		return action.Outcome{}, err
	}
	switch {
	case h.taken:
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/opening_id", "The ID is taken")
	case h.party == nil || h.party.Status != ptyapi.StatusConfirmed || !slices.Contains(h.party.Roles, partyRole(c.OpeningKind)):
		return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/counterparty_id", "PTY shows no such confirmed "+partyRole(c.OpeningKind))
	}
	if err := evidenceFound(h.evidence, c.EvidenceIDs, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	cur, err := currencyOf(h.currency, "/args/currency")
	if err != nil {
		return action.Outcome{}, err
	}
	in := settlement.OpeningInput{ID: c.OpeningID, Kind: c.OpeningKind, SourceDocument: c.Source.Document, CurrencyRevision: c.Currency.Revision,
		CounterpartyID: c.CounterpartyID, OrderReference: c.OrderReference, EvidenceIDs: c.EvidenceIDs, By: fundAct(d, now, ""), Team: d.Team}
	in.CutoffAt, _ = kernel.ParseTimestamp(c.CutoffAt)
	in.SourceIssuedAt, _ = kernel.ParseTimestamp(c.Source.IssuedAt)
	if in.SourceAmount, err = amountIn(cur, c.Source.Amount, "/args/source/amount"); err != nil {
		return action.Outcome{}, err
	}
	if in.Amount, err = amountIn(cur, c.Amount, "/args/amount"); err != nil {
		return action.Outcome{}, err
	}
	for i, x := range c.Installments {
		m, err := amountIn(cur, x.Amount, "/args/installments/"+strconv.Itoa(i)+"/amount")
		if err != nil {
			return action.Outcome{}, err
		}
		due, _ := kernel.ParseTimestamp(x.DueAt)
		in.Installments = append(in.Installments, settlement.Installment{Amount: m, DueAt: due})
	}
	in.ValueDate, _ = kernel.ParseTimestamp(c.ValueDate)
	o, st, err := settlement.RecordOpening(in)
	if err != nil {
		return action.Outcome{}, err
	}
	var f *fr.FundRecord
	if api.Prepayment(c.OpeningKind) {
		if f, err = h.fund(ctx, exec, d, cur, now); err != nil {
			return action.Outcome{}, err
		}
	}
	fields := map[string]any{"opening_id": o.ID, "kind": o.Kind, "cutoff_at": kernel.FormatTimestamp(o.CutoffAt),
		"source_document": o.SourceDocument, "counterparty_id": o.CounterpartyID}
	e := action.Event{Type: api.EventOpeningBalanceRecorded, Fields: fields}
	if st != nil {
		if err = postgres.InsertStatement(ctx, exec, sc, st); err != nil {
			return action.Outcome{}, err
		}
		fields["statement_id"], fields["statement_version"] = st.ID, st.Version
		e.AggregateType, e.AggregateID, e.AggregateVersion = "SettlementStatement", st.ID, st.Version
	} else {
		if err = guardConfig(ctx, exec, polRef(c.Currency), h.currency.ContentHash, now, "/args/currency"); err != nil {
			return action.Outcome{}, err
		}
		if err = guardConfig(ctx, exec, polRef(*c.BankAccount), h.account.ContentHash, now, "/args/bank_account"); err != nil {
			return action.Outcome{}, err
		}
		if err = postgres.InsertFund(ctx, exec, sc, f); err != nil {
			return action.Outcome{}, err
		}
		fields["fund_record_id"], fields["fund_record_version"] = f.ID, f.Version
		e.AggregateType, e.AggregateID, e.AggregateVersion = "FundRecord", f.ID, f.Version
	}
	if err = postgres.InsertOpening(ctx, exec, sc, o); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: o.ID, RowVersion: 1, Status: o.Status, Events: []action.Event{e}}, nil
}

// fund is the opening fund record of a prepayment: a receipt from the customer or a payment to the supplier of the
// amount on the company's bank account (fundrecord.Record's rules; PARTY_ENTITY_MISMATCH for an account that is not
// the company's), its bank reference recorded on the account by no fund record yet (BUSINESS_KEY_CONFLICT).
func (h *recordOpening) fund(ctx context.Context, exec bentopg.Executor, d authorization.Decision, cur kernel.Currency, now time.Time) (*fr.FundRecord, error) {
	c := h.cmd
	if err := h.account.Check("/args/bank_account"); err != nil {
		return nil, err
	}
	bank := h.account.Data.BankAccount
	if bank == nil {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/args/bank_account", "Not a bank account")
	}
	kind := fr.KindReceipt
	if c.OpeningKind == api.OpeningSupplierPrepayment {
		kind = fr.KindPayment
	}
	in := fr.Input{ID: c.OpeningID, Kind: kind, CounterpartyID: c.CounterpartyID, Currency: cur, CurrencyRevision: c.Currency.Revision,
		Account: fr.BankAccount{ID: c.BankAccount.ConfigID, Revision: c.BankAccount.Revision, OwnerKind: bank.OwnerKind, OwnerID: bank.OwnerID,
			Currency: bank.Currency, Purpose: bank.Purpose}, Company: string(scope(ctx).Company), BankReference: c.BankReference,
		EvidenceIDs: c.EvidenceIDs, By: fundAct(d, now, ""), Team: d.Team}
	in.ValueDate, _ = kernel.ParseTimestamp(c.ValueDate)
	var err error
	if in.Received, err = amountIn(cur, c.Amount, "/args/amount"); err != nil {
		return nil, err
	}
	f, err := fr.Record(in)
	if err != nil {
		return nil, err
	}
	taken, err := postgres.FundByReference(ctx, exec, scope(ctx), c.BankAccount.ConfigID, c.BankReference)
	if err != nil {
		return nil, err
	}
	if taken != "" {
		return nil, api.Reject(api.CodeBusinessKeyConflict, "/args/bank_reference", "The bank reference is recorded on the account as "+taken)
	}
	return f, nil
}

// RecordOpening records an opening item (opening_balance.record). Human only.
func (s Service) RecordOpening(ctx context.Context, cmd api.RecordOpening) (api.OpeningReceipt, error) {
	h := &recordOpening{s: s, cmd: cmd}
	res, err := s.run(ctx, action.Command{Name: api.CommandRecordOpening, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.OpeningID}, cmd,
		cmd.Validate(), h)
	if err != nil {
		return api.OpeningReceipt{}, err
	}
	out := api.OpeningReceipt{Receipt: res}
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		o, err := postgres.LoadOpening(ctx, exec, scope(ctx), res.ObjectID, false)
		if err != nil || o == nil {
			return err
		}
		out.OpeningKind, out.CutoffAt, out.SourceDocument, out.CounterpartyID = o.Kind, o.CutoffAt, o.SourceDocument, o.CounterpartyID
		out.Currency, out.AmountMinor, out.StatementID, out.FundRecordID = o.Amount.Currency().Code(), o.Amount.MinorString(), o.StatementID,
			o.FundRecordID
		return nil
	})
	return out, err
}

// reverseOpening moves the opening item of reversed statement st, if it is one, to reversed (settlement.reverse of
// an opening statement, C8's command: its source document may be recorded again).
func reverseOpening(ctx context.Context, exec bentopg.Executor, st *settlement.Statement, at time.Time) error {
	if !st.Opening {
		return nil
	}
	sc := scope(ctx)
	o, err := postgres.LoadOpening(ctx, exec, sc, st.ID, true)
	if err != nil || o == nil {
		return err
	}
	if err = o.ReverseOpening(at); err != nil {
		return err
	}
	return postgres.SaveOpeningReversed(ctx, exec, sc, o)
}

// openingView is opening item o now, with what d sees of its statement's applications or its fund record.
func openingView(ctx context.Context, exec bentopg.Executor, o *settlement.Opening, d authorization.Decision, now time.Time) (api.OpeningView, error) {
	sc := scope(ctx)
	cur := o.Amount.Currency()
	v := api.OpeningView{OpeningID: o.ID, OpeningKind: o.Kind, Status: o.Status, CutoffAt: o.CutoffAt, SourceDocument: o.SourceDocument,
		SourceIssuedAt: o.SourceIssuedAt, CounterpartyID: o.CounterpartyID, OrderReference: o.OrderReference, Currency: cur.Code(),
		CurrencyRevision: o.CurrencyRevision, SourceAmountMinor: o.SourceAmount.MinorString(), SettledBeforeMinor: o.SettledBefore().MinorString(),
		AmountMinor: o.Amount.MinorString(), StatementID: o.StatementID, FundRecordID: o.FundRecordID, EvidenceIDs: o.EvidenceIDs,
		RecordedBy: o.Recorded.By, RecordedAt: o.Recorded.At, CheckedAt: now}
	var open kernel.Money
	if o.StatementID != "" {
		st, err := postgres.LoadStatement(ctx, exec, sc, o.StatementID, false)
		if err != nil || st == nil {
			return v, err
		}
		b, err := balance(ctx, exec, sc, st, d, now, invoiceFacts{})
		if err != nil {
			return v, err
		}
		v.Balance = &b
		if open, err = kernel.ParseMinor(cur, b.OpenMinor); err != nil {
			return v, err
		}
	} else {
		f, err := postgres.LoadFund(ctx, exec, sc, o.FundRecordID, false)
		if err != nil || f == nil {
			return v, err
		}
		ref, err := fundRef(ctx, exec, sc, f, d)
		if err != nil {
			return v, err
		}
		v.FundRecord = &ref
		e, err := postgres.FundEntries(ctx, exec, sc, f)
		if err != nil {
			return v, err
		}
		open = f.Available(e)
	}
	applied, err := o.Amount.Sub(open)
	if err != nil {
		return v, err
	}
	if o.Status != settlement.OpeningRecorded {
		applied = zeroIn(cur) // a reversed opening statement: nothing was applied to it (reversal needs none standing)
	}
	v.AppliedSinceMinor, v.OpenMinor = applied.MinorString(), open.MinorString()
	return v, nil
}

// GetOpening returns an opening item now (opening_balance.get).
func (s Service) GetOpening(ctx context.Context, id string) (api.OpeningView, error) {
	var v api.OpeningView
	err := s.read(ctx, api.CommandGetOpening, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		o, err := postgres.LoadOpening(ctx, exec, scope(ctx), id, false)
		if err != nil {
			return err
		}
		if o == nil || !d.Sees(o.OwnerActor, o.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v, err = openingView(ctx, exec, o, d, kernel.Instant(s.Clock.Now()))
		return err
	})
	return v, err
}

// totalKey groups opening items for their totals.
type totalKey struct {
	cutoff   time.Time
	kind     string
	currency string
}

// openingOpen is what stands open on opening item o now, as openingView states it (OpenMinor): its opening
// statement's receivable or payable open amount, or what its opening fund record has available — without the views
// of the applications, for the totals of the items opening_balance.list does not show on the page.
func openingOpen(ctx context.Context, exec bentopg.Executor, o *settlement.Opening) (kernel.Money, error) {
	sc := scope(ctx)
	if o.StatementID != "" {
		st, err := postgres.LoadStatement(ctx, exec, sc, o.StatementID, false)
		if err != nil {
			return kernel.Money{}, err
		}
		if st == nil {
			return kernel.Money{}, errMissingOf(o)
		}
		applied, err := postgres.InstallmentApplied(ctx, exec, sc, st)
		if err != nil {
			return kernel.Money{}, err
		}
		return balanceOpen(st, applied), nil
	}
	f, err := postgres.LoadFund(ctx, exec, sc, o.FundRecordID, false)
	if err != nil {
		return kernel.Money{}, err
	}
	if f == nil {
		return kernel.Money{}, errMissingOf(o)
	}
	e, err := postgres.FundEntries(ctx, exec, sc, f)
	if err != nil {
		return kernel.Money{}, err
	}
	return f.Available(e), nil
}

// errMissingOf is the error of an opening item whose statement or fund record is not stored: the table's foreign
// keys forbid it.
func errMissingOf(o *settlement.Opening) error {
	return errors.New("stl: opening item " + o.ID + " has no statement or fund record")
}

// Openings returns a page of the opening items the caller sees, of q's cutoff when it names one, most recently
// changed first, and with the first page (no After) the totals of all the standing ones it selects per cutoff, kind and
// currency (opening_balance.list; CN-AT16 截止、来源余额及已办状态可核对). The items of the page are shown in full
// (openingView). The first page counts the others by what stands open on each now (openingOpen), so it derives every
// item the query selects — STL stores no balance (S5 plan D-3), and its loaders read one statement or fund record at a
// time; a later page derives only its own items (review of stl-read-followups: a page cost time in proportion to the
// whole list).
func (s Service) Openings(ctx context.Context, q api.OpeningListQuery) (api.OpeningsView, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if auditErr := s.Ledger.AuditRejected(ctx, api.CommandOpenings, "", rej.Code); auditErr != nil {
				return api.OpeningsView{}, errors.Join(err, auditErr)
			}
		}
		return api.OpeningsView{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // the validation accepted it
	size := kernel.ListSize(q.Limit)
	var out api.OpeningsView
	err := s.Ledger.Read(ctx, api.CommandOpenings, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		now := kernel.Instant(s.Clock.Now())
		out = api.OpeningsView{Items: []api.OpeningView{}, CheckedAt: now}
		if pos == nil {
			out.Totals = []api.OpeningTotalView{}
		}
		list, err := postgres.ListOpenings(ctx, exec, scope(ctx), q.Cutoff(), listquery.SightOf(d, nil, 0))
		if err != nil {
			return err
		}
		// The page: the items after pos in (updated_at, ID) descending order, IDs compared byte by byte, as the cursor
		// compares them.
		slices.SortFunc(list, func(a, b *settlement.Opening) int {
			return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), strings.Compare(b.ID, a.ID))
		})
		first := 0
		if pos != nil {
			first = len(list)
			for i, o := range list {
				if o.UpdatedAt.Before(pos.At) || o.UpdatedAt.Equal(pos.At) && o.ID < pos.ID {
					first = i
					break
				}
			}
		}
		last := min(first+size, len(list))
		if last < len(list) {
			out.Next = kernel.ListCursor{At: list[last-1].UpdatedAt, ID: list[last-1].ID}.String()
		}
		withTotals := pos == nil
		type sums struct {
			n                                     int
			source, before, amount, applied, open kernel.Money
		}
		totals := map[totalKey]*sums{}
		for i, o := range list {
			var open kernel.Money
			if i >= first && i < last {
				v, err := openingView(ctx, exec, o, d, now)
				if err != nil {
					return err
				}
				out.Items = append(out.Items, v)
				if open, err = kernel.ParseMinor(o.Amount.Currency(), v.OpenMinor); err != nil {
					return err
				}
			} else if withTotals && o.Status == settlement.OpeningRecorded {
				if open, err = openingOpen(ctx, exec, o); err != nil {
					return err
				}
			}
			if !withTotals || o.Status != settlement.OpeningRecorded {
				continue
			}
			applied, err := o.Amount.Sub(open)
			if err != nil {
				return err
			}
			k := totalKey{cutoff: o.CutoffAt, kind: o.Kind, currency: o.Amount.Currency().Code()}
			t, ok := totals[k]
			if !ok {
				z := zeroIn(o.Amount.Currency())
				t = &sums{source: z, before: z, amount: z, applied: z, open: z}
				totals[k] = t
			}
			t.n++
			for _, x := range []struct {
				into *kernel.Money
				m    kernel.Money
			}{{&t.source, o.SourceAmount}, {&t.before, o.SettledBefore()}, {&t.amount, o.Amount}, {&t.applied, applied}, {&t.open, open}} {
				if *x.into, err = x.into.Add(x.m); err != nil {
					return err
				}
			}
		}
		keys := slices.SortedFunc(maps.Keys(totals), func(a, b totalKey) int {
			return cmp.Or(a.cutoff.Compare(b.cutoff), cmp.Compare(a.kind, b.kind), cmp.Compare(a.currency, b.currency))
		})
		for _, k := range keys {
			t := totals[k]
			out.Totals = append(out.Totals, api.OpeningTotalView{CutoffAt: k.cutoff, OpeningKind: k.kind, Currency: k.currency, Items: t.n,
				SourceAmountMinor: t.source.MinorString(), SettledBeforeMinor: t.before.MinorString(), AmountMinor: t.amount.MinorString(),
				AppliedSinceMinor: t.applied.MinorString(), OpenMinor: t.open.MinorString()})
		}
		return nil
	})
	if err != nil {
		return api.OpeningsView{}, err
	}
	return out, nil
}

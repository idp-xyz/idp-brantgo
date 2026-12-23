package application

import (
	"context"
	"slices"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/application"
	bs "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/bankstatement"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	oa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderaccount"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// visibleFund reports, for the commands of funds, applications and order accounts, whether d's
// actor sees the object a stored result names; handled is false for other commands.
func visibleFund(ctx context.Context, exec bentopg.Executor, d authorization.Decision, command, id string) (visible, handled bool, err error) {
	sc := scope(ctx)
	switch command {
	case api.CommandRecordFund, api.CommandResolveDifference, api.CommandVerifyPayer, api.CommandReverseFund:
		f, err := postgres.LoadFund(ctx, exec, sc, id, false)
		return err == nil && f != nil && d.Sees(f.OwnerActor, f.OwnerTeam), true, err
	case api.CommandOpenOrderAccount, api.CommandOpenReview, api.CommandSettleReview:
		a, err := postgres.LoadAccount(ctx, exec, sc, id, false)
		return err == nil && a != nil && d.Sees(a.OwnerActor, a.OwnerTeam), true, err
	case api.CommandApply, api.CommandUnapply:
		x, err := postgres.LoadApplication(ctx, exec, sc, id, false)
		return err == nil && x != nil && d.Sees(x.OwnerActor, x.OwnerTeam), true, err
	}
	return false, false, nil
}

func allocationView(x *fa.Application) api.AllocationView {
	return api.AllocationView{ApplicationID: x.ID, FundRecordID: x.FundRecordID, CreditNoteID: x.CreditNoteID, TargetKind: x.TargetKind,
		OrderID: x.OrderID, OrderRevision: x.OrderRevision, StageID: x.StageID, StatementID: x.StatementID, InstallmentSeq: x.InstallmentSeq,
		MovedFrom: x.MovedFrom, AmountMinor: x.Amount.MinorString(), Status: x.Status, Conversion: conversionView(x.Conversion),
		PayerBasis: payerBasis(x), PayerProfileRevision: x.PayerProfileRevision, ChargeID: x.ChargeID, SettlementRate: settlementView(x.Settlement)}
}

// settlementView is the settlement rate a receipt in the order's currency recorded (S5R-D19), nil without one.
func settlementView(s *fa.SettlementRate) *api.SettlementRateView {
	if s == nil {
		return nil
	}
	return &api.SettlementRateView{FXRate: api.ConfigRef{Kind: api.KindFXRate, ConfigID: s.Use.ID, Revision: s.Use.Revision}, FXRateHash: s.Use.Hash,
		Rate: s.Value.String(), Currency: s.Currency.Code()}
}

// payerBasis is x's payer basis as the reads show it (S5R-D21): customer when none is recorded.
func payerBasis(x *fa.Application) string {
	if x.PayerBasis == "" {
		return api.PayerCustomer
	}
	return x.PayerBasis
}

// fundRef is fund record f as FundRecordRef v1 states it, with the allocations d sees.
func fundRef(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, f *fr.FundRecord, d authorization.Decision) (api.FundRecordRef, error) {
	draws, err := postgres.Draws(ctx, exec, sc, f)
	if err != nil {
		return api.FundRecordRef{}, err
	}
	e, err := postgres.FundEntries(ctx, exec, sc, f)
	if err != nil {
		return api.FundRecordRef{}, err
	}
	apps, err := postgres.Applications(ctx, exec, sc, f.ID, "")
	if err != nil {
		return api.FundRecordRef{}, err
	}
	verified, err := postgres.PayerVerifications(ctx, exec, sc, f.ID)
	if err != nil {
		return api.FundRecordRef{}, err
	}
	r := api.FundRecordRef{FundRecordID: f.ID, Number: f.Number, Kind: f.Kind, Direction: f.Direction, Status: f.Status, Version: f.Version,
		CounterpartyID: f.CounterpartyID, Currency: f.Currency().Code(), CurrencyRevision: f.CurrencyRevision,
		BankAccount:   api.ConfigRef{Kind: api.KindBankAccount, ConfigID: f.BankAccountID, Revision: f.BankAccountRevision},
		BankReference: f.BankReference, ValueDate: f.ValueDate, EvidenceIDs: f.EvidenceIDs, ReceivedMinor: f.Received.MinorString(),
		RemittedMinor: f.Remitted.MinorString(), BankChargesMinor: f.BankCharges.MinorString(), DifferenceMinor: f.Difference().MinorString(),
		ResolvedMinor: f.Resolved().MinorString(), UnexplainedMinor: f.Unexplained().MinorString(), AppliedMinor: e.Applied.MinorString(),
		DrawnMinor: e.Drawn.MinorString(), SoldMinor: e.Sold.MinorString(), AvailableMinor: f.Available(e).MinorString(),
		CashMinor: f.Cash(e).MinorString(), SourceFundRecordID: f.SourceID, Resolutions: []api.ResolutionView{}, Draws: []api.DrawView{},
		Allocations: []api.AllocationView{}, RecordedBy: f.Recorded.By, RecordedAt: f.Recorded.At, PayerVerifications: []api.PayerVerificationView{}}
	if l := f.Line; l != nil {
		file, err := postgres.BankFileOf(ctx, exec, sc, l.StatementID)
		if err != nil {
			return api.FundRecordRef{}, err
		}
		r.StatementLine = &api.FundStatementLineView{StatementID: l.StatementID, Line: l.No, FileID: file, Side: bs.SideAccount}
	}
	if x := f.Reversal; x != nil {
		r.Reversal = &api.FundReversalView{Reason: x.By.Reason, EvidenceIDs: x.EvidenceIDs, ReversedBy: x.By.By, ReversedAt: x.By.At}
	}
	for _, v := range verified {
		r.PayerVerifications = append(r.PayerVerifications, api.PayerVerificationView{Seq: v.Seq, PayerID: v.PayerID, CustomerID: v.CustomerID,
			EvidenceIDs: v.EvidenceIDs, Reason: v.By.Reason, VerifiedBy: v.By.By, VerifiedAt: v.By.At})
	}
	if x := f.FX; x != nil {
		r.FX = &api.FXView{SoldCurrency: x.Sold.Currency().Code(), SoldMinor: x.Sold.MinorString(), BankRate: x.Rate.String(),
			FeeMinor: x.Fee.MinorString(), ForwardID: x.ForwardID}
	}
	for _, s := range f.Resolutions {
		r.Resolutions = append(r.Resolutions, api.ResolutionView{Seq: s.Seq, Resolution: s.Resolution, AmountMinor: s.Amount.MinorString(),
			EvidenceIDs: s.EvidenceIDs, Reason: s.By.Reason, ResolvedBy: s.By.By, ResolvedAt: s.By.At})
	}
	for _, w := range draws {
		r.Draws = append(r.Draws, api.DrawView{FundRecordID: w.FundRecordID, Kind: w.Kind, AmountMinor: w.Amount.MinorString()})
	}
	for i := range apps {
		if x := &apps[i]; d.Sees(x.OwnerActor, x.OwnerTeam) {
			r.Allocations = append(r.Allocations, allocationView(x))
		}
	}
	return r, nil
}

// GetFundRecord returns a fund record (fund_record.get).
func (s Service) GetFundRecord(ctx context.Context, id string) (api.FundRecordView, error) {
	var v api.FundRecordView
	err := s.read(ctx, api.CommandGetFundRecord, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scope(ctx)
		f, err := postgres.LoadFund(ctx, exec, sc, id, false)
		if err != nil {
			return err
		}
		if f == nil || !d.Sees(f.OwnerActor, f.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		r, err := fundRef(ctx, exec, sc, f, d)
		if err != nil {
			return err
		}
		v = api.FundRecordView{FundRecordRef: r, StatementLines: []api.FundStatementLineView{}, CheckedAt: kernel.Instant(s.Clock.Now())}
		lines, err := postgres.FundLines(ctx, exec, sc, id)
		for _, l := range lines {
			v.StatementLines = append(v.StatementLines, api.FundStatementLineView{StatementID: l.StatementID, Line: l.No, FileID: l.FileID, Side: l.Side})
		}
		if err != nil {
			return err
		}
		v.Remedy, err = remedyOf(ctx, exec, clmapi.KindRefund, id)
		return err
	})
	return v, err
}

// ResolveFundRecords publishes FundRecordRef v1 (R38) for CNX.
func (s Service) ResolveFundRecords(ctx context.Context, ids []string) (map[string]api.FundRecordRef, error) {
	out := map[string]api.FundRecordRef{}
	for i, id := range ids {
		if !kernel.ValidIdentifier(id) {
			return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/fund_record_ids/"+strconv.Itoa(i), "")
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scope(ctx)
		for _, id := range ids {
			f, err := postgres.LoadFund(ctx, exec, sc, id, false)
			if err != nil {
				return err
			}
			if f == nil || !d.Sees(f.OwnerActor, f.OwnerTeam) {
				continue
			}
			if out[id], err = fundRef(ctx, exec, sc, f, d); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func conditionView(v oa.Verdict) api.ConditionView {
	c := api.ConditionView{Scope: v.Scope, Status: v.Status, Reason: v.Reason}
	if !v.Required.Currency().IsZero() {
		c.RequiredMinor, c.AppliedMinor = v.Required.MinorString(), v.Applied.MinorString()
	}
	if v.Stage != nil {
		c.StageID, c.ShortfallMinor = v.Stage.StageID, v.Shortfall.MinorString()
	}
	return c
}

// conditionOf is a's payment condition for scope release. A letter of credit covers the order as PaymentConditionGuard v2 says
// it of a shipment that drew nothing yet. The documents that a letter of credit or a collection pays for leave by the
// presentation of their own shipment, so the order has a condition of its own only on what is paid by remittance:
// per_shipment once that is paid.
func conditionOf(ctx context.Context, exec bentopg.Executor, a *oa.Account, release string, applied map[string]kernel.Money, now time.Time) (api.ConditionView, error) {
	c := conditionView(oa.Condition(a, a.OrderRevision, release, applied, now))
	if !slices.ContainsFunc(a.Stages, func(s oa.Stage) bool { return oa.Presented(release, s) }) {
		return c, nil
	}
	if release == oa.ScopeDocuments {
		if c.Status == oa.Satisfied {
			c.Status = api.ConditionPerShipment
		}
		return c, nil
	}
	q := api.PaymentQuery{OrderID: a.OrderID, OrderRevision: a.OrderRevision, Scope: release, At: now}
	v, err := api.ScanPaymentConditionV2(q, exec.QueryRow(ctx, api.PaymentConditionSQLV2, api.PaymentConditionArgsV2(q)...).Scan)
	return api.ConditionView{Scope: release, Status: v.Status, Reason: v.Reason, RequiredMinor: v.RequiredMinor, AppliedMinor: v.AppliedMinor,
		SecuredMinor: v.SecuredMinor, StageID: v.StageID, ShortfallMinor: v.ShortfallMinor, LetterOfCreditIDs: v.LetterOfCreditIDs}, err
}

// GetOrderAccount returns an order account with its payment condition per scope now
// (order_account.get).
func (s Service) GetOrderAccount(ctx context.Context, orderID string) (api.OrderAccountView, error) {
	var v api.OrderAccountView
	err := s.read(ctx, api.CommandGetOrderAccount, orderID, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc, now := scope(ctx), kernel.Instant(s.Clock.Now())
		a, err := postgres.LoadAccount(ctx, exec, sc, orderID, false)
		if err != nil {
			return err
		}
		if a == nil || !d.Sees(a.OwnerActor, a.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		applied, err := postgres.StageApplied(ctx, exec, sc, a)
		if err != nil {
			return err
		}
		apps, err := postgres.Applications(ctx, exec, sc, "", orderID)
		if err != nil {
			return err
		}
		v = api.OrderAccountView{OrderID: a.OrderID, OrderRevision: a.OrderRevision, OrderHash: a.OrderHash, PartyID: a.PartyID,
			Currency: a.Currency().Code(), CurrencyRevision: a.CurrencyRevision, Status: a.Status, Version: a.Version, Stages: stageViews(a, applied),
			Applications: []api.AllocationView{}, OpenedBy: a.Opened.By, OpenedAt: a.Opened.At, CheckedAt: now}
		for i := range apps {
			if x := &apps[i]; d.Sees(x.OwnerActor, x.OwnerTeam) {
				v.Applications = append(v.Applications, allocationView(x))
			}
		}
		for _, release := range []string{oa.ScopeShipment, oa.ScopeDocuments} {
			c, err := conditionOf(ctx, exec, a, release, applied, now)
			if err != nil {
				return err
			}
			v.Conditions = append(v.Conditions, c)
		}
		return nil
	})
	return v, err
}

func actOf(a *fr.Act) (kernel.ActorRef, time.Time, string) {
	if a == nil {
		return kernel.ActorRef{}, time.Time{}, ""
	}
	return a.By, a.At, a.Reason
}

// GetApplication returns an application (application.get).
func (s Service) GetApplication(ctx context.Context, id string) (api.ApplicationView, error) {
	var v api.ApplicationView
	err := s.read(ctx, api.CommandGetApplication, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		x, err := postgres.LoadApplication(ctx, exec, scope(ctx), id, false)
		if err != nil {
			return err
		}
		if x == nil || !d.Sees(x.OwnerActor, x.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v = api.ApplicationView{ApplicationID: x.ID, FundRecordID: x.FundRecordID, CreditNoteID: x.CreditNoteID, TargetKind: x.TargetKind,
			OrderID: x.OrderID, OrderRevision: x.OrderRevision, StageID: x.StageID, StatementID: x.StatementID, InstallmentSeq: x.InstallmentSeq,
			MovedFrom: x.MovedFrom, Currency: x.Amount.Currency().Code(), AmountMinor: x.Amount.MinorString(), Conversion: conversionView(x.Conversion),
			Status: x.Status, Version: x.Version, AppliedBy: x.Applied.By, AppliedAt: x.Applied.At, PayerBasis: payerBasis(x),
			PayerProfileRevision: x.PayerProfileRevision, ChargeID: x.ChargeID, SettlementRate: settlementView(x.Settlement),
			CheckedAt: kernel.Instant(s.Clock.Now())}
		v.UnappliedBy, v.UnappliedAt, v.UnapplyReason = actOf(x.Unapplied)
		return nil
	})
	return v, err
}

package application

import (
	"context"

	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// currency returns currency code with the minor units POL defines now; POL's refusal is at path (R102).
func (s Service) currency(ctx context.Context, code, path string) (seal.Currency, error) {
	x, err := s.Upstream.Rates.LookupFX(ctx, polapi.FXQuery{FromCurrency: code, ToCurrency: code, Purpose: polapi.PurposeGroupConsolidation, At: s.Clock.Now()})
	if rej, refused := kernel.AsRejection(err); refused {
		return seal.Currency{}, kernel.RejectAs(rej.Code, rej.Category, path, "POL has no currency "+code+" in force")
	}
	if err != nil {
		return seal.Currency{}, err
	}
	return seal.CurrencyOf(x.Value.From()), nil
}

// deals refuses what begins something new in which this company does side unless both registrations are open and cover
// it.
func deals(root *postgres.Counterpart, side, path string) error {
	if err := open(root, path); err != nil {
		return err
	}
	if !registration.Does(root.Side, side) {
		return api.Reject(api.CodeCounterpartNotOpen, path, "This company's registration of "+root.Company+" does not cover that this company "+side)
	}
	if other := registration.Opposite(side); !registration.Does(root.TheirSide, other) {
		return api.Reject(api.CodeCounterpartNotOpen, path, "The registration of this company by "+root.Company+" does not cover that "+root.Company+" "+other)
	}
	return nil
}

// ProposeAgreement runs internal_agreement.propose.
func (s Service) ProposeAgreement(ctx context.Context, cmd api.ProposeAgreement) (api.Receipt, error) {
	t := agreement.Terms{Number: cmd.Number, SkuIDs: cmd.SkuIDs, TradeTerms: cmd.TradeTerms, PaymentDays: cmd.PaymentDays, NoticeDays: cmd.NoticeDays,
		ValidFrom: api.Time(cmd.ValidFrom), ValidUntil: api.Time(cmd.ValidUntil), DisclosesCost: cmd.DisclosesCost,
		Price: agreement.PriceRule{Rule: cmd.Price.Rule, Ratio: cmd.Price.Ratio, Digits: cmd.Price.Digits}}
	for _, i := range cmd.Price.Items {
		t.Price.Items = append(t.Price.Items, agreement.Item(i))
	}
	var refusal error
	h := &act{
		prepare: func(ctx context.Context) error {
			if t.Currency, refusal = s.currency(ctx, cmd.Currency, "/args/currency"); refusal == nil {
				if t.GroupCurrency, refusal = s.currency(ctx, cmd.GroupCurrency, "/args/group_currency"); refusal == nil {
					t.Evidence, refusal = s.evidence(ctx, cmd.EvidenceIDs)
				}
			}
			return passed(refusal)
		},
		lock: func(ctx context.Context, w *work) error {
			if cmd.AgreementID != "" {
				return w.lockAgreement(ctx, cmd.AgreementID)
			}
			return w.lock(ctx, "", cmd.CounterpartCompanyID)
		},
		do: func(ctx context.Context, w *work) (object, error) {
			t.AgreementID, t.Version = action.NewID("iag", w.now), 1
			if cmd.AgreementID != "" {
				a, err := w.openAgreement(ctx, cmd.AgreementID, cmd.ExpectedVersion)
				if err != nil {
					return nil, err
				}
				if a.row.Counterpart != cmd.CounterpartCompanyID || a.row.Side != cmd.Side {
					return nil, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/side", "A version keeps the agreement's companies and what each does")
				}
				if err = a.is.MayPropose(); err != nil {
					return nil, err
				}
				t.AgreementID, t.Version = a.row.ID, a.is.Latest().Version+1
			}
			if err := deals(w.roots[cmd.CounterpartCompanyID], cmd.Side, "/args/counterpart_company_id"); err != nil {
				return nil, err
			}
			if refusal != nil {
				return nil, refusal
			}
			t.Seller, t.Buyer = w.self(), cmd.CounterpartCompanyID
			if cmd.Side == registration.Buys {
				t.Seller, t.Buyer = t.Buyer, t.Seller
			}
			if err := w.say(ctx, cmd.CounterpartCompanyID, agreement.KindProposed, t.AgreementID, t, nil); err != nil {
				return nil, err
			}
			return w.agreements[t.AgreementID], nil
		},
	}
	if cmd.AgreementID != "" {
		h.of = "agreement_id"
	}
	return s.run(ctx, cmd, cmd.AgreementID, "", cmd.Validate(), h)
}

// onAgreement runs a command of this company about agreement id, which says what do returns.
func (s Service) onAgreement(ctx context.Context, cmd api.Command, id string, expected int64, reason string, validation error,
	do func(ctx context.Context, w *work, a *agreementCopy) (kind string, body any, err error)) (api.Receipt, error) {
	return s.run(ctx, cmd, id, reason, validation, &act{of: "agreement_id",
		lock: func(ctx context.Context, w *work) error { return w.lockAgreement(ctx, id) },
		do: func(ctx context.Context, w *work) (object, error) {
			a, err := w.openAgreement(ctx, id, expected)
			if err != nil {
				return nil, err
			}
			kind, body, err := do(ctx, w, a)
			if err != nil {
				return nil, err
			}
			return a, w.say(ctx, a.row.Counterpart, kind, id, body, nil)
		},
	})
}

// SignAgreement runs internal_agreement.sign. Under the lock of the counterpart's registration the company signs no
// second agreement for the same direction, goods and time (ICO-INV-003).
func (s Service) SignAgreement(ctx context.Context, cmd api.SignAgreement) (api.Receipt, error) {
	return s.onAgreement(ctx, cmd, cmd.AgreementID, cmd.ExpectedVersion, "", cmd.Validate(),
		func(ctx context.Context, w *work, a *agreementCopy) (string, any, error) {
			v, err := a.is.MaySign(cmd.Version, w.by, w.self())
			if err != nil {
				return "", nil, err
			}
			if err = deals(w.roots[a.row.Counterpart], a.row.Side, "/args/agreement_id"); err != nil {
				return "", nil, err
			}
			ids, err := postgres.AgreementsWith(ctx, w.exec, w.scope, a.row.Counterpart, a.row.Side)
			if err != nil {
				return "", nil, err
			}
			others := make([]*agreement.Agreement, len(ids))
			for i, id := range ids {
				o, err := w.agreement(ctx, id)
				if err != nil {
					return "", nil, err
				}
				others[i] = &o.is
			}
			if c := a.is.Clash(v, others, w.self()); c != nil {
				return "", nil, api.Reject(api.CodeAgreementOverlap, "/args/version", "Agreement "+c.Number+" ("+c.AgreementID+
					"), which this company signed, has goods of it at the same time")
			}
			return agreement.KindSigned, agreement.SignedTerms{Version: cmd.Version, TermsSHA256: cmd.ContentSHA256}, nil
		})
}

// DeclineAgreement runs internal_agreement.decline.
func (s Service) DeclineAgreement(ctx context.Context, cmd api.DeclineAgreement) (api.Receipt, error) {
	return s.onAgreement(ctx, cmd, cmd.AgreementID, cmd.ExpectedVersion, cmd.Reason, cmd.Validate(),
		func(_ context.Context, w *work, a *agreementCopy) (string, any, error) {
			_, err := a.is.MayDecline(cmd.Version, w.self())
			return agreement.KindDeclined, agreement.DeclinedTerms{Version: cmd.Version, Reason: cmd.Reason}, err
		})
}

// EndAgreement runs internal_agreement.end.
func (s Service) EndAgreement(ctx context.Context, cmd api.EndAgreement) (api.Receipt, error) {
	end := api.Time(cmd.EndsAt)
	return s.onAgreement(ctx, cmd, cmd.AgreementID, cmd.ExpectedVersion, cmd.Reason, cmd.Validate(),
		func(_ context.Context, w *work, a *agreementCopy) (string, any, error) {
			return agreement.KindEnded, agreement.EndNotice{EndsAt: end, Reason: cmd.Reason}, a.is.MayEnd(w.self(), end, w.now)
		})
}

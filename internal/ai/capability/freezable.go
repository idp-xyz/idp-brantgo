package capability

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"time"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// notFreezable is what an agent is told, besides the code and the path, when its quote draft is
// refused for lacking what a freeze needs. It is a static text of the product's source, so the
// refusal carries it to the model, the ledger and the next turn's facts (StatedReason). So is
// notInForce, for a configuration the draft names that the company does not have or no longer uses.
const (
	notFreezable = "A person cannot freeze a draft without this member, so the draft is not saved; send the whole draft with it"
	notInForce   = "No such configuration is in force, so the draft is not saved; read config.lookup with the Kind this member takes and copy an ID and Revision it lists, or leave out a member the draft does not need"
)

// freezableDraft is the preparation of the agent's quote.save_draft (S4 G6). TRD accepts a partial
// draft, because people build one in steps, and an agent that stops after a save that succeeded is
// not told when the person's freeze is then refused: in the live trial of 2026-11-18
// (bin/ai-eval/live-20261118T105055Z, normal-1) the draft lacked the cost snapshot reference, the
// save was accepted, the model answered that the draft was saved, and quote.freeze was refused
// COST_SNAPSHOT_MISSING with nobody to tell it. An agent's draft therefore has to be one a person
// can freeze as it stands, as far as completeness goes: the draft is refused here, before anything
// reaches TRD, at the first member the freeze would miss, with the code and the path the freeze
// would answer (trdapi.MissingForFreeze, TRD's own rule published for this layer), so the model
// learns of it in the same turn and sends the draft again whole.
//
// A complete draft is then refused, REFERENCE_INVALID, at the first configuration it names that is
// not in force for the company (Q01LIVE): in a live trial of 2026-11-23 the draft named legal terms
// that do not exist, the save was accepted, and again only the person's freeze said so. configs is
// POL's published lookup of ConfigRef v1.
//
// Nothing else is judged here: not the other references, the validity window or the prices, which
// stay with TRD and the freeze. A person's quote.save_draft does not pass through the gateway and is
// unchanged.
func freezableDraft(configs configRefs) func(context.Context, trdapi.SaveDraft) (trdapi.SaveDraft, error) {
	return func(ctx context.Context, c trdapi.SaveDraft) (trdapi.SaveDraft, error) {
		err := trdapi.MissingForFreeze(c.Data)
		if err == nil {
			err = configsInForce(ctx, configs, c.Data)
			if err != nil {
				return trdapi.SaveDraft{}, err
			}
			return c, nil
		}
		rej, ok := kernel.AsRejection(err)
		if !ok || len(rej.Fields) == 0 {
			return trdapi.SaveDraft{}, err
		}
		return trdapi.SaveDraft{}, kernel.RejectAs(rej.Code, rej.Category, rej.Fields[0].Path, notFreezable)
	}
}

// draftConfig is a configuration a quote draft names, at the member that names it.
type draftConfig struct {
	path string
	ref  polapi.ConfigRef
}

// draftConfigs lists the configurations d names, in the order of its members. The places and anchors
// (BusinessRef) are no configurations. A malformed reference, or one of another kind than its member
// takes, is left to TRD, which says so.
func draftConfigs(d trdapi.QuoteData) []draftConfig {
	const p = "/args/data"
	var out []draftConfig
	add := func(path, kind string, r *trdapi.ConfigRef) {
		if r == nil || r.Kind != kind {
			return
		}
		if ref := (polapi.ConfigRef{Kind: r.Kind, ConfigID: r.ID, Revision: r.Revision}); ref.Validate("") == nil {
			out = append(out, draftConfig{p + path, ref})
		}
	}
	add("/issuer_ref", polapi.KindCompanyProfile, d.IssuerRef)
	for i := range d.Lines {
		l, lp := &d.Lines[i], "/lines/"+strconv.Itoa(i)
		add(lp+"/unit_ref", polapi.KindUnit, &l.UnitRef)
		add(lp+"/conversion_ref", polapi.KindUnitConversion, l.ConversionRef)
		add(lp+"/tax_application_ref", polapi.KindTaxApplication, &l.TaxApplicationRef)
	}
	for i := range d.Charges {
		c, cp := &d.Charges[i], "/charges/"+strconv.Itoa(i)
		add(cp+"/fee_category_ref", polapi.KindFeeCategory, &c.FeeCategoryRef)
		add(cp+"/tax_application_ref", polapi.KindTaxApplication, &c.TaxApplicationRef)
	}
	add("/currency_ref", polapi.KindCurrency, d.CurrencyRef)
	add("/pricing_policy_ref", polapi.KindPricingPolicy, d.PricingPolicyRef)
	add("/sales_fx_ref", polapi.KindFXRate, d.SalesFXRef)
	add("/trade_terms_ref", polapi.KindTradeTerms, d.TradeTermsRef)
	add("/payment_terms_ref", polapi.KindPaymentTerms, d.PaymentTermsRef)
	if d.Delivery != nil {
		add("/delivery/calendar_ref", polapi.KindCalendar, d.Delivery.CalendarRef)
	}
	add("/document_template_ref", polapi.KindQuoteDocumentTemplate, d.DocumentTemplateRef)
	add("/sequence_ref", polapi.KindNumberSequence, d.SequenceRef)
	add("/legal_terms_ref", polapi.KindLegalTerms, d.LegalTermsRef)
	return out
}

// configsInForce asks POL, as the agent, for every configuration d names and refuses the first one
// that is not in force now.
func configsInForce(ctx context.Context, configs configRefs, d trdapi.QuoteData) error {
	if configs == nil {
		return errNoTarget
	}
	named := draftConfigs(d)
	refs := make([]polapi.ConfigRef, 0, len(named))
	for _, n := range named {
		if !slices.Contains(refs, n.ref) {
			refs = append(refs, n.ref)
		}
	}
	now, got := time.Now().UTC(), map[polapi.ConfigRef]polapi.ResolvedConfig{}
	for chunk := range slices.Chunk(refs, polapi.MaxRefs) {
		some, err := configs.ResolveConfigs(ctx, chunk, now)
		if err != nil {
			return err
		}
		maps.Copy(got, some)
	}
	for _, n := range named {
		if r, ok := got[n.ref]; !ok || r.Code != "" {
			return kernel.Reject(kernel.CodeReferenceInvalid, n.path, notInForce)
		}
	}
	return nil
}

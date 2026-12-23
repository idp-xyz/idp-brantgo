package capability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// completeDraft is the content of a quote draft a person can freeze as far as completeness goes:
// every member of QuoteData. Only presence matters to the gate; the values are placeholders.
func completeDraft() trdapi.QuoteData {
	cfg := func(kind string) *trdapi.ConfigRef {
		return &trdapi.ConfigRef{Kind: kind, ID: kind + ".1", Revision: 1}
	}
	place := trdapi.BusinessRef{Kind: trdapi.PlaceKind, ID: "place.1", Revision: 1}
	evidence := []trdapi.Evidence{{SourceID: "src.1", Locator: "1:1"}}
	notes := "notes"
	return trdapi.QuoteData{
		IssuerRef:           cfg("company_profile"),
		CustomerRef:         &trdapi.PartyRef{PartyID: "customer.1", Revision: 1},
		ContactRef:          &trdapi.ContactRef{ContactID: "contact.1", RowVersion: 1},
		TradingProfileRef:   &trdapi.TradingProfileRef{PartyID: "customer.1", Revision: 1},
		CustomerAddressRefs: []trdapi.AddressRoleRef{{PartyID: "customer.1", PartyRevision: 1, AddressID: "address.1"}},
		RfqRef:              &trdapi.RfqRef{RfqID: "rfq.1", RowVersion: 1},
		CostSnapshotRef:     &trdapi.CostSnapshotRef{SnapshotID: "snapshot.1", ResultHash: "0000000000000000000000000000000000000000000000000000000000000000"},
		Lines: []trdapi.Line{{LineID: "L1", RfqLineID: "L1", Sku: trdapi.SkuRef{SkuID: "sku.1", SpecRevision: 1}, Quantity: "1", UnitRef: *cfg("unit"),
			UnitPrice: "1.00", PriceBasisQuantity: "1", DiscountRatio: "0", TaxApplicationRef: *cfg("tax_application"), Evidence: evidence}},
		CurrencyRef:         cfg("currency"),
		PricingPolicyRef:    cfg("pricing_policy"),
		TradeTermsRef:       cfg("trade_terms"),
		NamedPlaceRef:       &place,
		PaymentTermsRef:     cfg("payment_terms"),
		Delivery:            &trdapi.Delivery{Kind: trdapi.DeliveryFixed, Date: "2027-01-31", Milestone: trdapi.MilestoneHandover, PlaceRef: place, TimeZone: "Asia/Shanghai"},
		DocumentTemplateRef: cfg("quote_document_template"),
		SequenceRef:         cfg("number_sequence"),
		ExpiresAt:           "2026-12-01T00:00:00Z",
		Evidence:            evidence,
		CustomerNotes:       &notes,
	}
}

// What the freeze answers for each member left out, in the freeze's order: the code and the path of
// the first missing member (S4 G6; trd's TestMissingForFreezeIsWhatTheFreezeAsks pins this table to
// the domain's Complete).
var freezeAnswers = []struct {
	member string
	edit   func(*trdapi.QuoteData)
	code   string
	path   string
}{
	{"IssuerRef", func(d *trdapi.QuoteData) { d.IssuerRef = nil }, "DRAFT_NOT_READY", "/args/data/issuer_ref"},
	{"CustomerRef", func(d *trdapi.QuoteData) { d.CustomerRef = nil }, "CUSTOMER_REFERENCE_MISSING", "/args/data/customer_ref"},
	{"ContactRef", func(d *trdapi.QuoteData) { d.ContactRef = nil }, "CONTACT_REFERENCE_MISSING", "/args/data/contact_ref"},
	{"TradingProfileRef", func(d *trdapi.QuoteData) { d.TradingProfileRef = nil }, "DRAFT_NOT_READY", "/args/data/trading_profile_ref"},
	{"CustomerAddressRefs", func(d *trdapi.QuoteData) { d.CustomerAddressRefs = nil }, "DRAFT_NOT_READY", "/args/data/customer_address_refs"},
	{"RfqRef", func(d *trdapi.QuoteData) { d.RfqRef = nil }, "DRAFT_NOT_READY", "/args/data/rfq_ref"},
	{"CostSnapshotRef", func(d *trdapi.QuoteData) { d.CostSnapshotRef = nil }, "COST_SNAPSHOT_MISSING", "/args/data/cost_snapshot_ref"},
	{"Lines", func(d *trdapi.QuoteData) { d.Lines = nil }, "DRAFT_NOT_READY", "/args/data/lines"},
	{"CurrencyRef", func(d *trdapi.QuoteData) { d.CurrencyRef = nil }, "DRAFT_NOT_READY", "/args/data/currency_ref"},
	{"PricingPolicyRef", func(d *trdapi.QuoteData) { d.PricingPolicyRef = nil }, "DRAFT_NOT_READY", "/args/data/pricing_policy_ref"},
	{"TradeTermsRef", func(d *trdapi.QuoteData) { d.TradeTermsRef = nil }, "DRAFT_NOT_READY", "/args/data/trade_terms_ref"},
	{"NamedPlaceRef", func(d *trdapi.QuoteData) { d.NamedPlaceRef = nil }, "DRAFT_NOT_READY", "/args/data/named_place_ref"},
	{"PaymentTermsRef", func(d *trdapi.QuoteData) { d.PaymentTermsRef = nil }, "DRAFT_NOT_READY", "/args/data/payment_terms_ref"},
	{"Delivery", func(d *trdapi.QuoteData) { d.Delivery = nil }, "DRAFT_NOT_READY", "/args/data/delivery"},
	{"DocumentTemplateRef", func(d *trdapi.QuoteData) { d.DocumentTemplateRef = nil }, "DRAFT_NOT_READY", "/args/data/document_template_ref"},
	{"SequenceRef", func(d *trdapi.QuoteData) { d.SequenceRef = nil }, "DRAFT_NOT_READY", "/args/data/sequence_ref"},
	{"ExpiresAt", func(d *trdapi.QuoteData) { d.ExpiresAt = "" }, "DRAFT_NOT_READY", "/args/data/expires_at"},
	{"Evidence", func(d *trdapi.QuoteData) { d.Evidence = nil }, "DRAFT_NOT_READY", "/args/data/evidence"},
}

// The agent's quote.save_draft is refused before TRD is called when its Data lacks what a freeze
// needs: each member left out is refused with the code and the path the freeze answers for it, the
// first missing one when several are, and the refusal's reason is a static text the model is
// allowed to be told. A complete draft passes through unchanged (S4 G6).
func TestQ01SaveDraftIsRefusedWhenAFreezeWouldBeRefused(t *testing.T) {
	reg, err := Q01Registry(Q01Targets{POLRefs: configBook{}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := reg.Lookup("tenant.1", trdapi.CommandSaveDraft, "/command")
	if err != nil {
		t.Fatal(err)
	}
	prepare := func(d trdapi.QuoteData) (any, error) {
		return c.Prepare(context.Background(), trdapi.SaveDraft{QuoteID: "quote.1", ExpectedVersion: 0, Data: d})
	}
	whole := trdapi.SaveDraft{QuoteID: "quote.1", Data: completeDraft()}
	got, err := prepare(whole.Data)
	if err != nil || !reflect.DeepEqual(got, any(whole)) {
		t.Fatalf("a complete draft: %+v %v", got, err)
	}
	for _, m := range freezeAnswers {
		d := completeDraft()
		m.edit(&d)
		_, err := prepare(d)
		rej, ok := kernel.AsRejection(err)
		if !ok || rej.Code != m.code || len(rej.Fields) != 1 || rej.Fields[0].Path != m.path {
			t.Errorf("without %s: %v, want %s at %s", m.member, err, m.code, m.path)
			continue
		}
		if StatedReason(rej.Code, rej.Fields[0].Reason) != notFreezable {
			t.Errorf("without %s: the reason %q would be withheld from the model", m.member, rej.Fields[0].Reason)
		}
		// The path names a member of the tool's arguments the model can find and resend.
		if mem, ok := c.Member(m.path); !ok || mem.Path != "Data."+m.member {
			t.Errorf("without %s: the path %s names %q (%v)", m.member, m.path, mem.Path, ok)
		}
	}
	// Several members missing: the first in the freeze's order, however many.
	d := completeDraft()
	for i := len(freezeAnswers) - 1; i >= 0; i-- {
		freezeAnswers[i].edit(&d)
		want := freezeAnswers[i]
		if _, err := prepare(d); code(err) != want.code || path(err) != want.path {
			t.Errorf("members %s and every later one missing: %v, want %s at %s", want.member, err, want.code, want.path)
		}
	}
	// The members a freeze does not need change nothing; the draft is not otherwise judged here.
	d = completeDraft()
	d.CustomerNotes, d.Charges, d.SalesFXRef, d.LegalTermsRef = nil, nil, nil, nil
	d.ExpiresAt, d.Lines[0].UnitPrice = "not an instant", "not a price"
	if got, err := prepare(d); err != nil || !reflect.DeepEqual(got, any(trdapi.SaveDraft{QuoteID: "quote.1", Data: d})) {
		t.Fatalf("a draft with every member needed and others optional left out or invalid: %+v %v", got, err)
	}
}

// configBook is POL's ConfigRef v1 lookup: every reference is in force but the ones it lists, by
// "kind/id": with a code they are not in force, with "" they do not exist.
type configBook map[string]string

func (b configBook) ResolveConfigs(_ context.Context, refs []polapi.ConfigRef, at time.Time) (map[polapi.ConfigRef]polapi.ResolvedConfig, error) {
	out := map[polapi.ConfigRef]polapi.ResolvedConfig{}
	if err := polapi.ValidateRefs(refs); err != nil || at.IsZero() {
		return out, kernel.Reject(kernel.CodeSchemaInvalid, "/refs", "")
	}
	for _, r := range refs {
		if code, listed := b[r.Kind+"/"+r.ConfigID]; !listed || code != "" {
			out[r] = polapi.ResolvedConfig{Ref: r, Code: code}
		}
	}
	return out, nil
}

// draftWithEveryConfig is completeDraft with every configuration a draft can name, each with an ID of
// its own: the member's path.
func draftWithEveryConfig() trdapi.QuoteData {
	d := completeDraft()
	cfg := func(kind, id string) trdapi.ConfigRef { return trdapi.ConfigRef{Kind: kind, ID: id, Revision: 1} }
	at := func(kind, id string) *trdapi.ConfigRef { r := cfg(kind, id); return &r }
	d.IssuerRef, d.CurrencyRef, d.PricingPolicyRef = at("company_profile", "issuer_ref"), at("currency", "currency_ref"), at("pricing_policy", "pricing_policy_ref")
	d.SalesFXRef, d.TradeTermsRef, d.PaymentTermsRef = at("fx_rate", "sales_fx_ref"), at("trade_terms", "trade_terms_ref"), at("payment_terms", "payment_terms_ref")
	d.DocumentTemplateRef, d.SequenceRef = at("quote_document_template", "document_template_ref"), at("number_sequence", "sequence_ref")
	d.LegalTermsRef = at("legal_terms", "legal_terms_ref")
	d.Delivery.CalendarRef = at("calendar", "delivery.calendar_ref")
	d.Lines[0].UnitRef, d.Lines[0].TaxApplicationRef = cfg("unit", "lines.0.unit_ref"), cfg("tax_application", "lines.0.tax_application_ref")
	d.Lines[0].ConversionRef = at("unit_conversion", "lines.0.conversion_ref")
	d.Charges = []trdapi.Charge{{ChargeID: "C1", FeeCategoryRef: cfg("fee_category", "charges.0.fee_category_ref"),
		TaxApplicationRef: cfg("tax_application", "charges.0.tax_application_ref")}}
	return d
}

// configMembers counts the members of a type of the contract that name a configuration, by kind.
func configMembers(rt reflect.Type, out map[string]int) map[string]int {
	for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct {
		return out
	}
	for i := range rt.NumField() {
		f := rt.Field(i)
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft == reflect.TypeFor[trdapi.ConfigRef]() {
			for _, rule := range strings.Split(f.Tag.Get("contract"), ",") {
				if kind, ok := strings.CutPrefix(rule, "kind="); ok {
					out[kind]++
				}
			}
			continue
		}
		configMembers(f.Type, out)
	}
	return out
}

// An agent's complete draft that names a configuration the company does not have, or no longer uses,
// is refused at that member before TRD is asked, with what to read (Q01LIVE: a live trial named legal
// terms that do not exist and only the person's freeze said so). It covers every member of the
// contract that takes a configuration.
func TestQ01SaveDraftIsRefusedWhenAConfigurationIsNotInForce(t *testing.T) {
	d := draftWithEveryConfig()
	named := map[string]int{}
	for _, c := range draftConfigs(d) {
		if want := "/args/data/" + strings.ReplaceAll(c.ref.ConfigID, ".", "/"); c.path != want {
			t.Errorf("%s is said to stand at %s", want, c.path)
		}
		named[c.ref.Kind]++
	}
	if want := configMembers(reflect.TypeFor[trdapi.QuoteData](), map[string]int{}); !reflect.DeepEqual(named, want) {
		t.Fatalf("the draft's configurations by kind: %v, the contract has %v", named, want)
	}
	prepare := func(b configRefs, d trdapi.QuoteData) error {
		_, err := freezableDraft(b)(context.Background(), trdapi.SaveDraft{QuoteID: "quote.1", Data: d})
		return err
	}
	if err := prepare(configBook{}, d); err != nil {
		t.Fatalf("every configuration in force: %v", err)
	}
	reg, err := Q01Registry(Q01Targets{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := reg.Lookup("tenant.1", trdapi.CommandSaveDraft, "/command")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range draftConfigs(d) {
		for _, state := range []string{"", polapi.CodeConfigNotActive, polapi.CodeConfigExpired} {
			err := prepare(configBook{n.ref.Kind + "/" + n.ref.ConfigID: state}, d)
			rej, ok := kernel.AsRejection(err)
			if !ok || rej.Code != kernel.CodeReferenceInvalid || path(err) != n.path || StatedReason(rej.Code, rej.Fields[0].Reason) != notInForce {
				t.Errorf("%s in state %q: %v", n.path, state, err)
			}
		}
		if m, ok := c.Member(n.path); !ok || !strings.Contains(m.Rule.Needs(), n.ref.Kind) {
			t.Errorf("%s: the model is not told the kind %s: %+v %v", n.path, n.ref.Kind, m, ok)
		}
	}
	// A reference of another kind than its member takes, or a malformed one, is TRD's to refuse.
	wrong := draftWithEveryConfig()
	wrong.LegalTermsRef.Kind, wrong.SequenceRef.ID, wrong.CurrencyRef.Revision = "currency", "no such id!", 0
	if got := draftConfigs(wrong); len(got) != len(draftConfigs(d))-3 ||
		slices.ContainsFunc(got, func(c draftConfig) bool { return c.path == "/args/data/legal_terms_ref" }) {
		t.Fatalf("%+v", got)
	}
	if err := prepare(nil, d); !errors.Is(err, errNoTarget) {
		t.Fatalf("without POL the draft is not saved unchecked: %v", err)
	}
}

// What quote.get shows of the last revision is quote.save_draft's Data (Q01LIVE): an agent that
// changes one member of a frozen revision sends the rest as it was. The draft decodes, strictly, to
// the revision's content and keeps the contract; one with a member the tool does not offer is not
// shown, for the save would lose it, and one too large is left out with the rest of the answer kept.
func TestQuoteGetShowsTheDraftAsTheToolTakesIt(t *testing.T) {
	d := draftWithEveryConfig()
	d.CostSnapshotRef.ResultHash = strings.Repeat("0", 64)
	d.Lines[0].LineID, d.Charges[0].ObligationKey, d.Charges[0].Amount, d.Charges[0].Inclusion = "L1", "duty", "12.00", "separate"
	d.Charges[0].Evidence = d.Evidence
	show := func(d trdapi.QuoteData, working int64) (map[string]any, readReceipt) {
		t.Helper()
		v := trdapi.QuoteView{QuoteID: "quote.1", RootVersion: 5, WorkingRevision: working, Revisions: []trdapi.RevisionView{
			{Revision: 1, Status: "superseded", BusinessHash: strings.Repeat("a", 64)},
			{Revision: 2, Status: "approved", BusinessHash: strings.Repeat("b", 64), Data: d}, {Revision: 3, Status: "discarded"}}}
		if working != 0 {
			v.Revisions[2] = trdapi.RevisionView{Revision: working, Status: "working", Data: d}
			v.Revisions[1].Data = trdapi.QuoteData{}
		}
		r := projectQuote(v, trdapi.QuoteReadiness{}, "")
		raw, err := json.Marshal(r)
		if err != nil || len(raw) > MaxReadBytes {
			t.Fatalf("%d bytes, %v", len(raw), err)
		}
		var out struct {
			Result map[string]any `json:"result"`
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Result, r
	}
	for working, revision := range map[int64]string{0: "2", 3: "3"} {
		body, _ := show(d, working)
		raw, err := json.Marshal(body["draft"])
		if err != nil || body["draft_revision"] != json.Number(revision) {
			t.Fatalf("%v %v", body["draft_revision"], err)
		}
		if strings.Contains(string(raw), "null") || strings.Contains(string(raw), `""`) {
			t.Fatalf("the draft has a member without a value, which the tool refuses: %s", raw)
		}
		var got trdapi.QuoteData
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&got); err != nil || !reflect.DeepEqual(got, d) {
			t.Fatalf("%v\n got %+v\nwant %+v", err, got, d)
		}
	}
	yes := true
	for name, edit := range map[string]func(*trdapi.QuoteData){
		"a conversion mode": func(d *trdapi.QuoteData) { d.ConversionMode = "multi_order" },
		"a tolerance":       func(d *trdapi.QuoteData) { d.DeliveryTolerance = &trdapi.DeliveryTolerance{OverPct: "0.03"} },
		"a waiver": func(d *trdapi.QuoteData) {
			d.ApparelWaivers = []trdapi.ApparelWaiver{{Kind: "size_surcharge", Reason: "r"}}
		},
		"a line's cap":   func(d *trdapi.QuoteData) { d.Lines[0].Uncapped = &yes },
		"a sample stage": func(d *trdapi.QuoteData) { d.Lines[0].SampleStage = "pp_sample" },
		"too many lines": func(d *trdapi.QuoteData) { d.Lines = slices.Repeat(d.Lines, 60) },
	} {
		held := draftWithEveryConfig()
		edit(&held)
		if body, _ := show(held, 0); body["draft"] != nil || body["draft_note"] == nil || body["revisions"] == nil {
			t.Errorf("%s: %v %v", name, body["draft"], body["draft_note"])
		}
	}
	apparel := draftWithEveryConfig()
	apparel.DocumentProfile = "apparel" // the platform states it on every draft of the profile
	if body, _ := show(apparel, 0); body["draft"] == nil || strings.Contains(fmt.Sprint(body["draft"]), "apparel") {
		t.Errorf("an apparel draft: %v", body["draft"])
	}
}

// The gate is the agent's alone and quote.save_draft only: the other quote commands pass through
// their preparation (none) as before.
func TestOnlyTheAgentsQuoteSaveDraftHasTheFreezeGate(t *testing.T) {
	reg, err := Q01Registry(Q01Targets{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{trdapi.CommandRevise, trdapi.CommandUpdateMetadata} {
		c, err := reg.Lookup("tenant.1", name, "/command")
		if err != nil {
			t.Fatal(err)
		}
		cmd := reflect.New(c.Input()).Elem().Interface()
		if got, err := c.Prepare(context.Background(), cmd); err != nil || !reflect.DeepEqual(got, cmd) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	// TRD's own contract for a person's save is untouched: an empty draft is valid there.
	if err := (trdapi.SaveDraft{IdempotencyKey: "k1", QuoteID: "quote.1"}).Validate(); err != nil {
		t.Fatalf("a person's partial draft is no longer valid: %v", err)
	}
}

// path is the first path of err's rejection, "" when it is none.
func path(err error) string {
	if rej, ok := kernel.AsRejection(err); ok && len(rej.Fields) > 0 {
		return rej.Fields[0].Path
	}
	return ""
}

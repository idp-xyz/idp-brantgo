// Package api is the contract of the TRD bounded context (quotes, customer acceptance and sales
// orders) for transports, the AI layer and the contexts downstream of TRD. It exposes no TRD domain
// type. S3 starts with QuoteRoot (WBS S3-01, S3-08): working drafts, the freeze with its commercial
// document and business hash, internal metadata and the root's object control.
//
// A quote root (tenant, company, quote_id) holds business revisions with monotonic numbers: one
// working revision is saved whole (quote.save_draft) or copied from a frozen one (quote.revise),
// discarded (quote.discard_draft) or frozen by a human (quote.freeze). Freezing binds the customer
// (PTY PartyRef, TradingProfileRef and AddressRoleRef v1), the RFQ (INQ RfqRef v1), the cost
// snapshot (CST CostSnapshotRef v1, adoptable at the freeze), the SKU specifications (CAT) and the
// POL configurations, fixes issued_at, and seals the commercial document whose business hash is
// Python V0.50 protocol.business_hash; neither ever changes (TRD-INV-002). Labels and internal
// notes live on the root (quote.metadata.update) and change only its version.
//
// Request members in snake_case (for transports): quote.save_draft {quote_id, expected_version,
// data}; quote.revise {quote_id, expected_version, base_revision}; quote.discard_draft {quote_id,
// expected_version, working_revision, reason, evidence}; quote.freeze {quote_id, expected_version,
// working_revision}; quote.metadata.update {quote_id, expected_version, labels, internal_note};
// object_control.bind {quote_id, task_id, initiator_id, agent_id, expected_control_epoch};
// object_control.stop, object_control.enter_manual and object_control.release {quote_id,
// expected_control_epoch, reason}; object_control.handoff {quote_id, expected_control_epoch,
// initiator_id, agent_id, reason} (control.go). The members of data are the JSON names of
// QuoteData's fields as documented there.
//
// The freeze computes the quote's amounts on the server (WBS S3-02: internal/domain/calc) and seals
// them in the commercial document's calculation. A frozen revision is reviewed (WBS S3-03, S3-14;
// review.go): quote.submit_review, quote.review.decide with its margin exception, and
// quote.approval.revoke. An approved revision is formalized (WBS S3-04, S3-05; formal.go):
// quote.activate and quote.replace bind its formal document, number and commit evidence and make it
// the root's one active revision; quote.withdraw and quote.cancel end a revision. Steps relying on a
// formal revision resolve it (Lookups) and re-check it in their transaction (QuoteRevisionGuard v1,
// guard.go). The customer's reply to an active formal revision is recorded and verified into an
// acceptance, which forms the contract when it arrived before the revision expired, and is
// invalidated or disputed later (WBS S3-06, S3-13; acceptance.go); steps relying on a formed
// contract resolve the acceptance (AcceptanceLookups) and re-check it in their transaction
// (AcceptanceGuard v1, acceptance_guard.go). An accepted revision converts into a sales order, which
// is reviewed and activated (WBS S3-07, S3-13; order.go); PUR resolves active orders
// (ActiveOrderLookups) and re-checks them in its transaction (OrderGuard v1, order_guard.go).
//
// Legal terms (WBS S3-17; the simulated G0 walkthrough's decision F-02, the condition of ADR-BR-013):
// a draft names POL legal terms (legal_terms_ref) or, naming none, the freeze adopts the default its
// issuer's company profile names (default_legal_terms; the design's default is the CISG with PRC
// law, configured by the tenant). The freeze binds them like every POL revision and seals their
// content into the commercial document (member legal_terms: source, governing_law, cisg,
// dispute_resolution, and formation {rule, basis}); the formal document prints them (renderer
// quote-text/0.6.0, 0.4.0 or 0.2.0, one of which a quote with legal terms needs: DEPENDENCY_NOT_SUPPORTED at
// document_template_ref otherwise). The contract forms by the rule the terms imply: arrival under
// the CISG (Art. 18(2), 23) and under PRC law (Civil Code Art. 137, 483, 484), the only rule Brant
// implements; terms under another law without the CISG, or stating another rule, are refused at the
// freeze with DEPENDENCY_NOT_SUPPORTED. A quote without legal terms seals no legal_terms member and
// hashes and renders as quotes did before legal terms existed; its acceptance forms by arrival, the
// design's default.
package api

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

const (
	// Contract names the request and response shapes of TRD commands (Python brant.quotation/0.1.0).
	Contract = "brant.quotation/0.1.0"
	// Source identifies TRD as the producer of integration events.
	Source = "idp-brant.trd"

	// EventQuoteFrozen is the event catalog's QuoteFrozen.
	EventQuoteFrozen = "idp-brant.trd.quote_frozen.v1"

	CommandSaveDraft      = "quote.save_draft"
	CommandRevise         = "quote.revise"
	CommandDiscardDraft   = "quote.discard_draft"
	CommandFreeze         = "quote.freeze"
	CommandUpdateMetadata = "quote.metadata.update"

	// NormalizationVersion names the normalization of the commercial document (Python
	// protocol.NORMALIZATION).
	NormalizationVersion = "brant.quote-normalization/0.1.0"
)

// Statuses of a business revision (SM-TRD-REVISION; discarded ends a working revision). S3-01
// writes working, frozen and discarded.
const (
	StatusWorking         = "working"
	StatusFrozen          = "frozen"
	StatusDiscarded       = "discarded"
	StatusPendingApproval = "pending_approval"
	StatusActive          = "active"
	StatusSuperseded      = "superseded"
	StatusWithdrawn       = "withdrawn"
	StatusCancelled       = "cancelled"

	// StatusUpdated is the receipt status of quote.metadata.update.
	StatusUpdated = "updated"
)

// Charge inclusions.
const (
	InclusionSeparate       = "separate"
	InclusionIncludedInLine = "included_in_line"
)

// Places and deliveries, as CST's costing context compares candidates on them (CST api.Delivery):
// a place is a BusinessRef of kind location, a delivery anchor one of kind delivery_anchor.
const (
	PlaceKind  = "location"
	AnchorKind = "delivery_anchor"

	DeliveryFixed    = "fixed"
	DeliveryLeadTime = "lead_time"

	MilestoneGoodsReady = "goods_ready"
	MilestoneHandover   = "handover"
	MilestoneArrival    = "arrival"

	DayBasisCalendar = "calendar"
	DayBasisWorking  = "working"

	maxLeadDays = 3650
	maxTimeZone = 100
)

// Limits of the contract (Python T03_write-commands.schema.json).
const (
	MaxLines     = 200
	MaxCharges   = 100
	MaxEvidence  = 200
	MaxAddresses = 7
	MaxLabels    = 20

	maxVersion  = 2147483647
	maxText     = 2000
	maxNote     = 5000
	maxLabel    = 64
	maxInternal = 2000
)

var hash64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// The contract and doc tags on the members of the command types below state, for a caller that
// learns a command from a description (the AI layer's tool schemas, internal/ai/capability Rule; S4
// G3), what Validate enforces: which members are required, the values one takes, the kind a
// reference names, the format of a decimal, a ratio, a date, an instant and a hash, and a few
// words where a name does not explain itself. Validate decides; the tags describe it, and the
// tests of internal/ai/capability keep each one true against Validate.

// ConfigRef is a POL ConfigRef v1 {kind, id, revision}. Each field of QuoteData names the kind it
// takes.
type ConfigRef struct {
	Kind     string `contract:"required,id"`
	ID       string `contract:"required,id"`
	Revision int64  `contract:"required"`
}

// PartyRef is PTY PartyRef v1 as a quote binds it {party_id, revision}: the customer at its
// confirmed revision.
type PartyRef struct {
	PartyID  string `contract:"required,id"`
	Revision int64  `contract:"required"`
}

// ContactRef is a contact of the customer {contact_id, row_version}.
type ContactRef struct {
	ContactID  string `contract:"required,id"`
	RowVersion int64  `contract:"required"`
}

// TradingProfileRef is PTY TradingProfileRef v1 {party_id, revision}: a published revision of the
// customer's trading profile.
type TradingProfileRef struct {
	PartyID  string `contract:"required,id"`
	Revision int64  `contract:"required"`
}

// AddressRoleRef is PTY AddressRoleRef v1 {party_id, party_revision, address_id}.
type AddressRoleRef struct {
	PartyID       string `contract:"required,id"`
	PartyRevision int64  `contract:"required"`
	AddressID     string `contract:"required,id"`
}

// RfqRef is INQ RfqRef v1 as a draft names it {rfq_id, row_version}.
type RfqRef struct {
	RfqID      string `contract:"required,id"`
	RowVersion int64  `contract:"required"`
}

// CostSnapshotRef is CST CostSnapshotRef v1 {snapshot_id, result_hash}.
type CostSnapshotRef struct {
	SnapshotID string `contract:"required,id"`
	ResultHash string `contract:"required,hash"`
}

// SkuRef is a CAT SKU at a specification revision {sku_id, spec_revision}.
type SkuRef struct {
	SkuID        string `contract:"required,id"`
	SpecRevision int64  `contract:"required"`
}

// BusinessRef names a revision of a business object no Brant context owns yet {kind, id,
// revision}: a place (kind location) or a delivery anchor (kind delivery_anchor), compared as
// identities, as CST compares them.
type BusinessRef struct {
	Kind     string `contract:"required,id" enum:"location,delivery_anchor"`
	ID       string `contract:"required,id"`
	Revision int64  `contract:"required"`
}

// Delivery is the customer's delivery requirement a quote states {kind, date, anchor_ref, days,
// day_basis, calendar_ref, milestone, place_ref, time_zone}, of CST's form: a milestone
// (goods_ready, handover or arrival) at place_ref (kind location) in an IANA time zone, either on a
// fixed date (kind fixed, YYYY-MM-DD) or days (0–3650) calendar or working days (day_basis) after
// the event anchor_ref (kind delivery_anchor) names, counted on the POL calendar calendar_ref (kind
// lead_time). The freeze requires it to be the adopted costing's delivery exactly.
type Delivery struct {
	Kind        string       `contract:"required,enum=fixed|lead_time" doc:"fixed: on Date; lead_time: Days after the event AnchorRef names"`
	Date        string       `contract:"date,when=Kind:fixed"`
	AnchorRef   *BusinessRef `contract:"kind=delivery_anchor,when=Kind:lead_time"`
	Days        int          `contract:"min=0,max=3650,when=Kind:lead_time,optional"`
	DayBasis    string       `contract:"enum=calendar|working,when=Kind:lead_time"`
	CalendarRef *ConfigRef   `contract:"kind=calendar,when=Kind:lead_time"`
	Milestone   string       `contract:"required,enum=goods_ready|handover|arrival" doc:"what is due at PlaceRef"`
	PlaceRef    BusinessRef  `contract:"required,kind=location"`
	TimeZone    string       `contract:"required" doc:"IANA zone, such as Asia/Shanghai"`
}

// Evidence is an EVD source and a locator in it {source_id, locator}; the actor of the command
// reads the source (REFERENCE_INVALID at its source_id otherwise).
type Evidence struct {
	SourceID string `contract:"required,id"`
	Locator  string `contract:"required"`
}

// Line is one quoted line {line_id, rfq_line_id, sku_ref, quantity, unit_ref (unit),
// conversion_ref (unit_conversion, when the unit is not the costing's), base_quantity (optional),
// unit_price, price_basis_quantity, discount_ratio, tax_application_ref (tax_application, sales
// side), evidence}. Quantities are QuantityFormat strings (positive), prices and the discount
// PriceFormat strings (the discount below 1). BaseQuantity is the quantity in the costing's unit as
// the author states it ("" when not stated): the freeze converts the quantity anyway and refuses a
// stated one that differs (BASE_QUANTITY_MISMATCH, BC-AT04).
type Line struct {
	LineID             string     `contract:"required,id"`
	RfqLineID          string     `contract:"required,id"`
	Sku                SkuRef     `json:"sku_ref" contract:"required"`
	Quantity           string     `contract:"required,decimal=quantity,positive"`
	UnitRef            ConfigRef  `contract:"required,kind=unit"`
	ConversionRef      *ConfigRef `contract:"kind=unit_conversion" doc:"when the unit differs from the costing's"`
	BaseQuantity       string     `contract:"decimal=quantity,positive"`
	UnitPrice          string     `contract:"required,decimal=price" doc:"for PriceBasisQuantity units, before discount"`
	PriceBasisQuantity string     `contract:"required,decimal=quantity,positive" doc:"units UnitPrice is for; 1 = per unit"`
	DiscountRatio      string     `contract:"required,ratio" doc:"0 = no discount"`
	TaxApplicationRef  ConfigRef  `contract:"required,kind=tax_application"`
	Evidence           []Evidence `contract:"required"`
	// MaxOrderQuantity and Uncapped are the multi_order line cap (TRD-INV-024). The json tag keeps
	// them out of the Q01 tool schema, so the q01.agent bundle hash does not change. The HTTP
	// transport still accepts max_order_quantity and uncapped, and MarshalJSON includes them in the
	// request hash when they are set.
	MaxOrderQuantity string `json:"-" contract:"decimal=quantity,positive"`
	Uncapped         *bool  `json:"-"`
	// SampleStage names the apparel sample stage this line requires. Empty names none.
	// json:"-" and ai:"-" keep it out of the Q01 tool schema. HTTP still accepts sample_stage.
	SampleStage string `json:"-" ai:"-" contract:"enum=proto|fit|pp_sample|shipment"`
}

// Charge is a sales charge {charge_id, fee_category_ref (fee_category, sales_charge side),
// obligation_key, amount, inclusion (separate or included_in_line), included_line_id (with
// included_in_line only), tax_application_ref, evidence}.
type Charge struct {
	ChargeID          string     `contract:"required,id"`
	FeeCategoryRef    ConfigRef  `contract:"required,kind=fee_category"`
	ObligationKey     string     `contract:"required,id"`
	Amount            string     `contract:"required,decimal=price,positive"`
	Inclusion         string     `contract:"required,enum=separate|included_in_line"`
	IncludedLineID    string     `contract:"id,when=Inclusion:included_in_line"`
	TaxApplicationRef ConfigRef  `contract:"required,kind=tax_application"`
	Evidence          []Evidence `contract:"required"`
}

// QuoteData is the content of a working revision {issuer_ref (company_profile of the company),
// customer_ref, contact_ref, trading_profile_ref, customer_address_refs, rfq_ref,
// cost_snapshot_ref, lines, charges, currency_ref (currency), pricing_policy_ref (pricing_policy),
// sales_fx_ref (fx_rate, when the quote currency is not the pricing policy's), trade_terms_ref
// (trade_terms), named_place_ref (a BusinessRef of kind location), payment_terms_ref
// (payment_terms), delivery (Delivery), document_template_ref (quote_document_template),
// sequence_ref (number_sequence), expires_at, customer_notes, evidence}. Every member is optional
// in a draft; quote.freeze needs all but sales_fx_ref, charges and customer_notes
// (DRAFT_NOT_READY, CUSTOMER_REFERENCE_MISSING, CONTACT_REFERENCE_MISSING or COST_SNAPSHOT_MISSING
// at the first missing one). Trade terms, named place, payment terms and delivery are the adopted
// costing's comparison basis (Python T03 A27). CustomerNotes are customer-visible and part of the
// business hash. LegalTermsRef (legal_terms, optional) names the quote's legal terms; without it
// the freeze adopts the issuer's default legal terms, if its company profile names one.
// delivery_tolerance (optional, apparel quotes only) is the short and over shipment the contract
// allows (DeliveryTolerance; ADR-BR-EXT-007): part of the business hash and of the order.
type QuoteData struct {
	IssuerRef           *ConfigRef `contract:"kind=company_profile"`
	CustomerRef         *PartyRef
	ContactRef          *ContactRef
	TradingProfileRef   *TradingProfileRef
	CustomerAddressRefs []AddressRoleRef `contract:"min=1"`
	RfqRef              *RfqRef
	CostSnapshotRef     *CostSnapshotRef
	Lines               []Line `contract:"min=1"`
	Charges             []Charge
	CurrencyRef         *ConfigRef   `contract:"kind=currency"`
	PricingPolicyRef    *ConfigRef   `contract:"kind=pricing_policy"`
	SalesFXRef          *ConfigRef   `contract:"kind=fx_rate" doc:"only for a currency other than the pricing policy's"`
	TradeTermsRef       *ConfigRef   `contract:"kind=trade_terms"`
	NamedPlaceRef       *BusinessRef `contract:"kind=location"`
	PaymentTermsRef     *ConfigRef   `contract:"kind=payment_terms"`
	Delivery            *Delivery    `doc:"the costing's delivery, exactly"`
	DocumentTemplateRef *ConfigRef   `contract:"kind=quote_document_template"`
	SequenceRef         *ConfigRef   `contract:"kind=number_sequence"`
	ExpiresAt           string       `contract:"instant" doc:"when the offer lapses; not after quote.price_proposal's ExpiresAtLatest"`
	CustomerNotes       *string      `doc:"shown to the customer"`
	Evidence            []Evidence   `contract:"min=1"`
	LegalTermsRef       *ConfigRef   `contract:"kind=legal_terms"`
	// ConversionMode is empty or single_full (today's one full_v1 order) or multi_order
	// (TRD-INV-024). Same json tag as the line cap: absent from the Q01 schema, accepted on HTTP,
	// and part of the request hash only when it opts in.
	ConversionMode string `json:"-" contract:"enum=single_full|multi_order"`
	// DocumentProfile is generic or apparel. Empty is generic. json:"-" keeps it out of the Q01
	// tool schema; MarshalJSON records apparel in the request hash.
	DocumentProfile string `json:"-" contract:"enum=generic|apparel" ai:"-"`
	// CostBOMRef cites a CST cost BOM. json:"-" and ai:"-" keep it out of the Q01 tool schema.
	// MarshalJSON records it in the request hash only when it is set.
	CostBOMRef *CostBOMRef `json:"-" ai:"-"`
	// ApparelWaivers are the relaxations an apparel quote asks for (WBS S7-03, APP-VAL-05): each
	// yields a finding that the quote's approval must cover explicitly. json:"-" and ai:"-" keep
	// them out of the Q01 tool schema; MarshalJSON records them in the request hash when set.
	ApparelWaivers []ApparelWaiver `json:"-" ai:"-"`
	// DeliveryTolerance is the short and over shipment the contract allows (ADR-BR-EXT-007). Only
	// an apparel quote states one. json:"-" and ai:"-" keep it out of the Q01 tool schema; HTTP
	// accepts delivery_tolerance, and MarshalJSON records it in the request hash only when it is set.
	DeliveryTolerance *DeliveryTolerance `json:"-" ai:"-"`
}

// Kinds of an apparel waiver.
const (
	WaiverDyeLotTolerance = "dye_lot_tolerance" // the style's dye lot rule is relaxed for this quote
	WaiverSizeSurcharge   = "size_surcharge"    // a size premium is waived for this quote
	MaxWaivers            = 20
)

// ApparelWaiver is one relaxation and the reason the customer or the company gives for it.
type ApparelWaiver struct {
	Kind   string `contract:"required,enum=dye_lot_tolerance|size_surcharge"`
	Reason string `contract:"required"`
}

// MaxDeliveryTolerance is the largest ratio a delivery tolerance may state (20 %).
const MaxDeliveryTolerance = "0.2"

// DeliveryTolerance {short_pct, over_pct, per_line_short_pct, per_line_over_pct} is the short and
// over shipment an apparel contract allows (ADR-BR-EXT-007, design 5.3): ratios of the whole
// order's quantity and of each line's, PriceFormat decimals (8 places) from 0 to
// MaxDeliveryTolerance; an omitted ratio is 0. "0.03" is 3 %. FUL ships a line up to
// floor(ordered × (1 + per_line_over_pct)) and the order up to floor(total ordered × (1 + over_pct))
// (DELIVERY_TOLERANCE_EXCEEDED beyond either); order.close completes an order of which every line
// shipped at least ceil(ordered × (1 − per_line_short_pct)) and the whole at least
// ceil(total ordered × (1 − short_pct)). The tolerance is sealed in the commercial document, so it
// is part of the business hash, of the order made from the quote and of what OrderGuard v1 answers.
// A generic quote states none (DOCUMENT_PROFILE_MISMATCH).
type DeliveryTolerance struct {
	ShortPct        string `contract:"ratio" doc:"of the whole order, at most 0.2"`
	OverPct         string `contract:"ratio" doc:"of the whole order, at most 0.2"`
	PerLineShortPct string `contract:"ratio" doc:"of each line, at most 0.2"`
	PerLineOverPct  string `contract:"ratio" doc:"of each line, at most 0.2"`
}

// toleranceRatio reports whether s is empty or a PriceFormat ratio from 0 to MaxDeliveryTolerance.
func toleranceRatio(s string) bool {
	if s == "" {
		return true
	}
	d, err := kernel.ParseDecimal(s, kernel.PriceFormat)
	max, _ := kernel.ParseDecimal(MaxDeliveryTolerance, kernel.PriceFormat)
	return err == nil && d.Sign() >= 0 && d.Cmp(max) <= 0
}

func (t *DeliveryTolerance) validate(path string) error {
	if t == nil {
		return nil
	}
	switch {
	case !toleranceRatio(t.ShortPct):
		return schema(path + "/short_pct")
	case !toleranceRatio(t.OverPct):
		return schema(path + "/over_pct")
	case !toleranceRatio(t.PerLineShortPct):
		return schema(path + "/per_line_short_pct")
	case !toleranceRatio(t.PerLineOverPct):
		return schema(path + "/per_line_over_pct")
	}
	return nil
}

// CostBOMRef cites one cost BOM revision. An empty hash or size skips that guard check.
type CostBOMRef struct {
	BomID         string `contract:"required,id"`
	Revision      int64  `contract:"required,min=1"`
	ContentSHA256 string `contract:"hash"`
	SizeCode      string `contract:"id"`
}

// SaveDraft creates a quote root with working revision 1 at ExpectedVersion 0, or replaces the
// working revision whole at the current root version (Python quote.save_draft). A root without a
// working revision is revised first (INVALID_STATE). Human or AI.
type SaveDraft struct {
	IdempotencyKey  string
	QuoteID         string    `contract:"required,id"`
	ExpectedVersion int64     `contract:"min=0" doc:"0 creates the quote; else its root version"`
	Data            QuoteData `doc:"the whole working revision"`
}

// Revise copies frozen revision BaseRevision into a new working revision (Python quote.revise).
// Human or AI.
type Revise struct {
	IdempotencyKey  string
	QuoteID         string `contract:"required,id"`
	ExpectedVersion int64  `contract:"required" doc:"the root version"`
	BaseRevision    int64  `contract:"required" doc:"a frozen revision"`
}

// DiscardDraft ends working revision WorkingRevision with a reason and evidence (Python
// quote.discard_draft); the revision is kept and its number never reused. Human or AI.
type DiscardDraft struct {
	IdempotencyKey  string
	QuoteID         string
	ExpectedVersion int64
	WorkingRevision int64
	Reason          string
	Evidence        []Evidence
}

// Freeze seals working revision WorkingRevision (Python quote.freeze). Human only.
type Freeze struct {
	IdempotencyKey  string
	QuoteID         string
	ExpectedVersion int64
	WorkingRevision int64
}

// UpdateMetadata replaces the root's internal labels and note (BC-AT09). Neither is part of any
// revision or of the business hash. Human or AI.
type UpdateMetadata struct {
	IdempotencyKey  string
	QuoteID         string `contract:"required,id"`
	ExpectedVersion int64  `contract:"required"`
	Labels          []string
	InternalNote    string
}

// Validate checks the closed contract.
func (c SaveDraft) Validate() error {
	if err := head(c.IdempotencyKey, c.QuoteID, c.ExpectedVersion, 0); err != nil {
		return err
	}
	return c.Data.Validate("/args/data")
}

// Validate checks the closed contract.
func (c Revise) Validate() error {
	if err := head(c.IdempotencyKey, c.QuoteID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	return positive(c.BaseRevision, "/args/base_revision")
}

// Validate checks the closed contract.
func (c DiscardDraft) Validate() error {
	if err := head(c.IdempotencyKey, c.QuoteID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if err := positive(c.WorkingRevision, "/args/working_revision"); err != nil {
		return err
	}
	if !text(c.Reason, maxText) {
		return schema("/args/reason")
	}
	return evidence(c.Evidence, "/args/evidence")
}

// Validate checks the closed contract.
func (c Freeze) Validate() error {
	if err := head(c.IdempotencyKey, c.QuoteID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	return positive(c.WorkingRevision, "/args/working_revision")
}

// Validate checks the closed contract: at most MaxLabels distinct labels of 1–64 characters, a note
// of at most 2000.
func (c UpdateMetadata) Validate() error {
	if err := head(c.IdempotencyKey, c.QuoteID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if len(c.Labels) > MaxLabels {
		return schema("/args/labels")
	}
	seen := map[string]bool{}
	for i, l := range c.Labels {
		if !text(l, maxLabel) || seen[l] {
			return schema(index("/args/labels", i))
		}
		seen[l] = true
	}
	if !utf8.ValidString(c.InternalNote) || utf8.RuneCountInString(c.InternalNote) > maxInternal {
		return schema("/args/internal_note")
	}
	return nil
}

// Validate checks the form of a draft at path.
func (d QuoteData) Validate(path string) error {
	checks := []func() error{
		func() error { return optionalRef(d.IssuerRef, path+"/issuer_ref") },
		func() error {
			if r := d.CustomerRef; r != nil {
				return idVersion(r.PartyID, r.Revision, path+"/customer_ref", "/party_id", "/revision")
			}
			return nil
		},
		func() error {
			if r := d.ContactRef; r != nil {
				return idVersion(r.ContactID, r.RowVersion, path+"/contact_ref", "/contact_id", "/row_version")
			}
			return nil
		},
		func() error {
			if r := d.TradingProfileRef; r != nil {
				return idVersion(r.PartyID, r.Revision, path+"/trading_profile_ref", "/party_id", "/revision")
			}
			return nil
		},
		func() error { return addresses(d.CustomerAddressRefs, path+"/customer_address_refs") },
		func() error {
			if r := d.RfqRef; r != nil {
				return idVersion(r.RfqID, r.RowVersion, path+"/rfq_ref", "/rfq_id", "/row_version")
			}
			return nil
		},
		func() error {
			if r := d.CostSnapshotRef; r != nil {
				switch {
				case !kernel.ValidIdentifier(r.SnapshotID):
					return schema(path + "/cost_snapshot_ref/snapshot_id")
				case !hash64.MatchString(r.ResultHash):
					return schema(path + "/cost_snapshot_ref/result_hash")
				}
			}
			return nil
		},
		func() error { return lines(d.Lines, path+"/lines") },
		func() error { return charges(d.Charges, path+"/charges") },
		func() error { return optionalRef(d.CurrencyRef, path+"/currency_ref") },
		func() error { return optionalRef(d.PricingPolicyRef, path+"/pricing_policy_ref") },
		func() error { return optionalRef(d.SalesFXRef, path+"/sales_fx_ref") },
		func() error { return optionalRef(d.TradeTermsRef, path+"/trade_terms_ref") },
		func() error {
			if r := d.NamedPlaceRef; r != nil {
				return business(*r, PlaceKind, path+"/named_place_ref")
			}
			return nil
		},
		func() error { return optionalRef(d.PaymentTermsRef, path+"/payment_terms_ref") },
		func() error {
			if d.Delivery != nil {
				return d.Delivery.validate(path + "/delivery")
			}
			return nil
		},
		func() error { return optionalRef(d.DocumentTemplateRef, path+"/document_template_ref") },
		func() error { return optionalRef(d.SequenceRef, path+"/sequence_ref") },
		func() error {
			if d.ExpiresAt != "" {
				if _, err := kernel.ParseTimestamp(d.ExpiresAt); err != nil {
					return schema(path + "/expires_at")
				}
			}
			return nil
		},
		func() error {
			if n := d.CustomerNotes; n != nil && (!utf8.ValidString(*n) || utf8.RuneCountInString(*n) > maxNote) {
				return schema(path + "/customer_notes")
			}
			return nil
		},
		func() error {
			if d.Evidence != nil {
				return evidence(d.Evidence, path+"/evidence")
			}
			return nil
		},
		func() error { return optionalRef(d.LegalTermsRef, path+"/legal_terms_ref") },
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return err
		}
	}
	return d.conversionRules(path)
}

// conversionRules checks the form of the opt-in (TRD-INV-024). Which caps a mode may carry is the
// domain's rule (quote.CheckDraft): a format that is valid on its own is not refused here, so a
// caller that learns the command from its field rules can state each member alone.
func (d QuoteData) conversionRules(path string) error {
	if d.ConversionMode != "" && d.ConversionMode != "single_full" && d.ConversionMode != "multi_order" {
		return schema(path + "/conversion_mode")
	}
	switch d.DocumentProfile {
	case "", "generic", "apparel":
	default:
		return schema(path + "/document_profile")
	}
	if len(d.ApparelWaivers) > MaxWaivers {
		return schema(path + "/apparel_waivers")
	}
	for i, w := range d.ApparelWaivers {
		wp := path + "/apparel_waivers/" + strconv.Itoa(i)
		if w.Kind != WaiverDyeLotTolerance && w.Kind != WaiverSizeSurcharge {
			return schema(wp + "/kind")
		}
		if !text(w.Reason, maxText) {
			return schema(wp + "/reason")
		}
	}
	if r := d.CostBOMRef; r != nil {
		switch {
		case !kernel.ValidIdentifier(r.BomID):
			return schema(path + "/cost_bom_ref/bom_id")
		case r.Revision < 1:
			return schema(path + "/cost_bom_ref/revision")
		case r.ContentSHA256 != "" && !hash64.MatchString(r.ContentSHA256):
			return schema(path + "/cost_bom_ref/content_sha256")
		case r.SizeCode != "" && !kernel.ValidIdentifier(r.SizeCode):
			return schema(path + "/cost_bom_ref/size_code")
		}
	}
	if err := d.DeliveryTolerance.validate(path + "/delivery_tolerance"); err != nil {
		return err
	}
	for i, l := range d.Lines {
		if l.MaxOrderQuantity != "" && !decimal(l.MaxOrderQuantity, kernel.QuantityFormat, true) {
			return schema(index(path+"/lines", i) + "/max_order_quantity")
		}
	}
	return nil
}

func lines(ls []Line, path string) error {
	if ls == nil {
		return nil
	}
	if len(ls) < 1 || len(ls) > MaxLines {
		return schema(path)
	}
	for i, l := range ls {
		p := index(path, i)
		switch {
		case !kernel.ValidIdentifier(l.LineID):
			return schema(p + "/line_id")
		case !kernel.ValidIdentifier(l.RfqLineID):
			return schema(p + "/rfq_line_id")
		}
		if err := idVersion(l.Sku.SkuID, l.Sku.SpecRevision, p+"/sku_ref", "/sku_id", "/spec_revision"); err != nil {
			return err
		}
		if !decimal(l.Quantity, kernel.QuantityFormat, true) {
			return schema(p + "/quantity")
		}
		if err := ref(l.UnitRef, p+"/unit_ref"); err != nil {
			return err
		}
		if err := optionalRef(l.ConversionRef, p+"/conversion_ref"); err != nil {
			return err
		}
		if l.BaseQuantity != "" && !decimal(l.BaseQuantity, kernel.QuantityFormat, true) {
			return schema(p + "/base_quantity")
		}
		switch {
		case !decimal(l.UnitPrice, kernel.PriceFormat, false):
			return schema(p + "/unit_price")
		case !decimal(l.PriceBasisQuantity, kernel.QuantityFormat, true):
			return schema(p + "/price_basis_quantity")
		case !belowOne(l.DiscountRatio):
			return schema(p + "/discount_ratio")
		}
		if err := ref(l.TaxApplicationRef, p+"/tax_application_ref"); err != nil {
			return err
		}
		if err := evidence(l.Evidence, p+"/evidence"); err != nil {
			return err
		}
		switch l.SampleStage {
		case "", "proto", "fit", "pp_sample", "shipment":
		default:
			return schema(p + "/sample_stage")
		}
	}
	return nil
}

func charges(cs []Charge, path string) error {
	if len(cs) > MaxCharges {
		return schema(path)
	}
	for i, c := range cs {
		p := index(path, i)
		if !kernel.ValidIdentifier(c.ChargeID) {
			return schema(p + "/charge_id")
		}
		if err := ref(c.FeeCategoryRef, p+"/fee_category_ref"); err != nil {
			return err
		}
		switch {
		case !kernel.ValidIdentifier(c.ObligationKey):
			return schema(p + "/obligation_key")
		case !decimal(c.Amount, kernel.PriceFormat, true):
			return schema(p + "/amount")
		case c.Inclusion != InclusionSeparate && c.Inclusion != InclusionIncludedInLine:
			return schema(p + "/inclusion")
		case (c.Inclusion == InclusionIncludedInLine) != (c.IncludedLineID != ""),
			c.IncludedLineID != "" && !kernel.ValidIdentifier(c.IncludedLineID):
			return schema(p + "/included_line_id")
		}
		if err := ref(c.TaxApplicationRef, p+"/tax_application_ref"); err != nil {
			return err
		}
		if err := evidence(c.Evidence, p+"/evidence"); err != nil {
			return err
		}
	}
	return nil
}

func addresses(as []AddressRoleRef, path string) error {
	if as == nil {
		return nil
	}
	if len(as) < 1 || len(as) > MaxAddresses {
		return schema(path)
	}
	for i, a := range as {
		p := index(path, i)
		if err := idVersion(a.PartyID, a.PartyRevision, p, "/party_id", "/party_revision"); err != nil {
			return err
		}
		if !kernel.ValidIdentifier(a.AddressID) {
			return schema(p + "/address_id")
		}
	}
	return nil
}

// Receipt is the closed success answer of a command. ObjectID is the quote ID. For the quote
// commands RowVersion is the root version and Status the status of the revision the command wrote
// (StatusUpdated for quote.metadata.update); for the object control commands RowVersion is the
// control epoch and Status the control state after the command. GetQuote shows the revision
// numbers.
type Receipt struct {
	ActionID   string
	ObjectID   string
	RowVersion int64
	Status     string
	Replayed   bool
}

// FreezeReceipt is the answer of quote.freeze: the receipt and what the freeze sealed. A replay
// rebuilds it from the stored revision.
type FreezeReceipt struct {
	Receipt
	BusinessRevision int64
	BusinessHash     string
	IssuedAt         string // kernel.FormatTimestamp
	ExpiresAt        string
}

// Auditor records a request an inbound adapter refused before it became a command, such as a body
// that is not valid JSON, in the context's audit trail. The principal in ctx is the requester.
type Auditor interface {
	AuditRejected(ctx context.Context, command, objectID, code string) error
}

// Commands is TRD's command entry point for QuoteRoot. Errors are *kernel.Rejection for refusals.
// An error that is application.ErrCommitUncertain from IDP-Bento-Go means the outcome is unknown:
// the caller sends the same command with the same idempotency key again (or reconciles), which
// returns the stored receipt if the command committed. A write on a root bound to a task, and every
// control change but the bind, carries the task's control claim in its context (WithControl).
type Commands interface {
	SaveDraft(ctx context.Context, cmd SaveDraft) (Receipt, error)
	Revise(ctx context.Context, cmd Revise) (Receipt, error)
	DiscardDraft(ctx context.Context, cmd DiscardDraft) (Receipt, error)
	Freeze(ctx context.Context, cmd Freeze) (FreezeReceipt, error)
	UpdateMetadata(ctx context.Context, cmd UpdateMetadata) (Receipt, error)
	BindControl(ctx context.Context, cmd BindControl) (Receipt, error)
	StopControl(ctx context.Context, cmd StopControl) (Receipt, error)
	EnterManualControl(ctx context.Context, cmd EnterManualControl) (Receipt, error)
	HandoffControl(ctx context.Context, cmd HandoffControl) (Receipt, error)
	ReleaseControl(ctx context.Context, cmd ReleaseControl) (Receipt, error)
	SubmitReview(ctx context.Context, cmd SubmitReview) (ReviewReceipt, error)
	DecideReview(ctx context.Context, cmd DecideReview) (ReviewReceipt, error)
	RevokeApproval(ctx context.Context, cmd RevokeApproval) (ReviewReceipt, error)
	Activate(ctx context.Context, cmd Activate) (FormalizationReceipt, error)
	Replace(ctx context.Context, cmd Replace) (FormalizationReceipt, error)
	Withdraw(ctx context.Context, cmd Withdraw) (RevisionReceipt, error)
	Cancel(ctx context.Context, cmd Cancel) (RevisionReceipt, error)
	AcceptanceCommands
	OrderCommands
	ActiveOrderCommands
	OrderDocumentCommands
}

// Queries is TRD's audited read side.
type Queries interface {
	// ListQuotes returns a page of the quotes the caller sees, most recently changed first,
	// audited as quote.list (trd.read); lists.go.
	ListQuotes(ctx context.Context, q QuoteListQuery) (QuotePage, error)
	// ListOrders returns a page of the orders the caller sees, most recently changed first,
	// audited as order.list (trd.read); lists.go.
	ListOrders(ctx context.Context, q OrderListQuery) (OrderPage, error)
	// ListAmendments returns a page of the amendments of the orders the caller sees, most recently
	// created first, audited as order.amendment.list (trd.read); lists.go.
	ListAmendments(ctx context.Context, q AmendmentListQuery) (AmendmentPage, error)
	// ListResponses returns a page of the customer responses the caller sees, most recently
	// recorded first, audited as quote.response.list (trd.read); lists.go.
	ListResponses(ctx context.Context, q ResponseListQuery) (ResponsePage, error)
	// RfqCoverage says which of the asked RFQs have a live quote the caller sees, audited as
	// quote.rfq_coverage (trd.read); lists.go.
	RfqCoverage(ctx context.Context, q RfqCoverageQuery) (RfqCoverage, error)
	// GetQuote returns a quote root the caller sees with all its revisions, reviews and approvals,
	// audited as quote.get (trd.read). A frozen revision's commercial document is checked against
	// its business hash (BUSINESS_HASH_MISMATCH for a corrupt one).
	GetQuote(ctx context.Context, quoteID string) (QuoteView, error)
	// CheckApproval says whether an approval releases its revision now, audited as
	// quote.approval.check (trd.read): the check quote.activate and quote.replace make in their
	// transaction (review.go), run in a read transaction. It changes nothing.
	CheckApproval(ctx context.Context, quoteID, approvalID string) (ApprovalCheck, error)
	// GetFormalDocument returns the formal document of a revision with its bytes, audited as
	// quote.document.get (trd.read). The bytes are verified against the binding on every read.
	GetFormalDocument(ctx context.Context, quoteID string, businessRevision int64) (FormalDocument, error)
	// GetActiveRevision returns the root's active revision as Lookups describe it, audited as
	// quote.active.get (trd.read); NO_ACTIVE_REVISION when there is none.
	GetActiveRevision(ctx context.Context, quoteID string) (FormalRevision, error)
	Audit(ctx context.Context) ([]kernel.AuditEntry, error)
	// AuditPage returns a page of that trail, most recently recorded first.
	AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error)
	AcceptanceQueries
	ReadQueries
	OrderQueries
}

// Command is one of TRD's commands.
type Command interface{ trdCommand() }

func (SaveDraft) trdCommand()          {}
func (Revise) trdCommand()             {}
func (DiscardDraft) trdCommand()       {}
func (Freeze) trdCommand()             {}
func (UpdateMetadata) trdCommand()     {}
func (BindControl) trdCommand()        {}
func (StopControl) trdCommand()        {}
func (EnterManualControl) trdCommand() {}
func (HandoffControl) trdCommand()     {}
func (ReleaseControl) trdCommand()     {}
func (SubmitReview) trdCommand()       {}
func (DecideReview) trdCommand()       {}
func (RevokeApproval) trdCommand()     {}
func (Activate) trdCommand()           {}
func (Replace) trdCommand()            {}
func (Withdraw) trdCommand()           {}
func (Cancel) trdCommand()             {}

// Reconciliation is what became of a command whose answer the caller lost.
type Reconciliation struct {
	State    kernel.ReconcileState
	ActionID string   // committed and payload_conflict
	ObjectID string   // committed and payload_conflict
	Receipt  *Receipt // the stored receipt; committed only
}

// Reconciler recovers from an unknown outcome without executing anything (contract 06, 动作对账;
// Python t03_reconciliation). The caller passes the command exactly as it sent it, idempotency key
// included. Reconciling needs trd.read, not the command's own permission, and re-checks it and the
// caller's data scope now; it stays available while the root is bound.
type Reconciler interface {
	Reconcile(ctx context.Context, cmd Command) (Reconciliation, error)
}

// ActionReconciler is TRD's ActionReconciliation v1 (Context Map R18 TRD→TSK, S4 decision D-11):
// reconciliation by the ledger identity of a command, for a caller that kept the request rather
// than the command (TSK's ActionExecution, which records it before the command is sent). This is
// Python t03_reconciliation.reconcile's own form (command, idempotency_key, request_hash).
//
// RequestOf returns the command name, idempotency key and request hash TRD's ledger records for cmd
// — hashed exactly as executing it hashes it — and executes and reads nothing; a command TRD does
// not know is SCHEMA_INVALID. ReconcileHash answers what Reconcile answers for the command that
// hashes to requestHash: committed with the stored receipt, payload_conflict or not_committed,
// after the same checks (trd.read, the caller's data scope now and, for quote.response.record and
// quote.response.verify, the sources of the customer response the stored result names; X-INV-003),
// audited the same way (action.reconcile), executing nothing and unfenced by the object control.
// The sources another command cited are part of its request only, which a reconciliation by hash
// does not have; they are not re-checked. An unknown command name, an invalid key or a request hash
// that is not 64 lower-case hexadecimal digits is SCHEMA_INVALID.
type ActionReconciler interface {
	RequestOf(cmd Command) (kernel.ActionRequest, error)
	ReconcileHash(ctx context.Context, command, idempotencyKey, requestHash string) (Reconciliation, error)
}

func head(key, id string, expected, minVersion int64) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(id):
		return schema("/args/quote_id")
	case expected < minVersion || expected > maxVersion:
		return schema("/args/expected_version")
	}
	return nil
}

func positive(n int64, path string) error {
	if n < 1 || n > maxVersion {
		return schema(path)
	}
	return nil
}

func idVersion(id string, version int64, path, idField, versionField string) error {
	if !kernel.ValidIdentifier(id) {
		return schema(path + idField)
	}
	return positive(version, path+versionField)
}

func ref(r ConfigRef, path string) error {
	switch {
	case !kernel.ValidIdentifier(r.Kind):
		return schema(path + "/kind")
	case !kernel.ValidIdentifier(r.ID):
		return schema(path + "/id")
	}
	return positive(r.Revision, path+"/revision")
}

func optionalRef(r *ConfigRef, path string) error {
	if r == nil {
		return nil
	}
	return ref(*r, path)
}

// business checks a BusinessRef of kind at path.
func business(r BusinessRef, kind, path string) error {
	switch {
	case r.Kind != kind:
		return schema(path + "/kind")
	case !kernel.ValidIdentifier(r.ID):
		return schema(path + "/id")
	}
	return positive(r.Revision, path+"/revision")
}

var milestones = []string{MilestoneGoodsReady, MilestoneHandover, MilestoneArrival}

// validate checks the closed form of a delivery at p (CST api.Delivery's rules).
func (d Delivery) validate(p string) error {
	if !slices.Contains(milestones, d.Milestone) {
		return schema(p + "/milestone")
	}
	if !text(d.TimeZone, maxTimeZone) {
		return schema(p + "/time_zone")
	}
	if err := business(d.PlaceRef, PlaceKind, p+"/place_ref"); err != nil {
		return err
	}
	switch d.Kind {
	case DeliveryFixed:
		if _, err := time.Parse(time.DateOnly, d.Date); err != nil {
			return schema(p + "/date")
		}
		if d.AnchorRef != nil || d.Days != 0 || d.DayBasis != "" || d.CalendarRef != nil {
			return schema(p)
		}
		return nil
	case DeliveryLeadTime:
	default:
		return schema(p + "/kind")
	}
	switch {
	case d.Date != "":
		return schema(p + "/date")
	case d.AnchorRef == nil:
		return schema(p + "/anchor_ref")
	case d.Days < 0 || d.Days > maxLeadDays:
		return schema(p + "/days")
	case d.DayBasis != DayBasisCalendar && d.DayBasis != DayBasisWorking:
		return schema(p + "/day_basis")
	case d.CalendarRef == nil:
		return schema(p + "/calendar_ref")
	}
	if err := business(*d.AnchorRef, AnchorKind, p+"/anchor_ref"); err != nil {
		return err
	}
	return ref(*d.CalendarRef, p+"/calendar_ref")
}

func evidence(es []Evidence, path string) error {
	if len(es) < 1 || len(es) > MaxEvidence {
		return schema(path)
	}
	for i, e := range es {
		p := index(path, i)
		switch {
		case !kernel.ValidIdentifier(e.SourceID):
			return schema(p + "/source_id")
		case !text(e.Locator, maxText):
			return schema(p + "/locator")
		}
	}
	return nil
}

// decimal reports whether s is a decimal of format f, positive when positive is set.
func decimal(s string, f kernel.DecimalFormat, positive bool) bool {
	d, err := kernel.ParseDecimal(s, f)
	return err == nil && (!positive || d.Sign() > 0)
}

// belowOne reports whether s is a PriceFormat ratio in [0, 1).
func belowOne(s string) bool {
	d, err := kernel.ParseDecimal(s, kernel.PriceFormat)
	return err == nil && d.Cmp(kernel.DecimalFromInt(1)) < 0
}

func schema(path string) error { return kernel.Reject(kernel.CodeSchemaInvalid, path, "") }

func text(s string, max int) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= max && utf8.ValidString(s)
}

func index(path string, i int) string { return path + "/" + strconv.Itoa(i) }

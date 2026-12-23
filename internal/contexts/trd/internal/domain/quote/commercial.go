package quote

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Address roles a quote addresses its customer by (Python t03_trade_parties
// QUOTE_CUSTOMER_ADDRESS_ROLES): at least one of the customer addresses is one of them.
var customerAddressRoles = []string{"buyer", "billing"}

// Kinds of the dependency manifest beyond the POL kinds: the RFQ (INQ RfqRef v1, hash of the
// complete line set), the cost snapshot (CST CostSnapshotRef v1, evidence hash of the snapshot
// document), the trading profile (PTY TradingProfileRef v1, content hash) and the evidence sources
// (EVD SourceRef v1, content SHA-256).
const (
	DependencyRfq            = "rfq"
	DependencyCostSnapshot   = "cost_snapshot"
	DependencyTradingProfile = "trading_profile"
	DependencySource         = "source"
)

// Values of a calculation (Python commercial.schema.json calculation).
const (
	MarginPass             = "pass"
	MarginRequiresApproval = "requires_approval"
	CostBasisNominalDirect = "nominal_direct_cost"
)

// DocumentTypeQuote is the document type of the number sequence a quote names. The freeze judges it
// and the template's renderer itself; the server calculation (package calc) judges the rest.
const DocumentTypeQuote = "quote"

// Terms is the commercial data of a frozen revision: the draft complete, with every member the
// commercial document requires present (charges and customer notes possibly empty), the customer
// addresses in address ID order and stated base quantities without trailing zeros. LegalTerms is
// the legal terms revision the freeze adopted, the draft's or its issuer's default; absent when
// none (legal.go).
type Terms struct {
	Issuer           Ref          `json:"issuer_ref"`
	Customer         PartyRef     `json:"customer_ref"`
	Contact          ContactRef   `json:"contact_ref"`
	Profile          ProfileRef   `json:"trading_profile_ref"`
	Addresses        []AddressRef `json:"customer_address_refs"`
	Rfq              RfqRef       `json:"rfq_ref"`
	Snapshot         SnapshotRef  `json:"cost_snapshot_ref"`
	Lines            []Line       `json:"lines"`
	Charges          []Charge     `json:"charges"`
	Currency         Ref          `json:"currency_ref"`
	PricingPolicy    Ref          `json:"pricing_policy_ref"`
	SalesFX          *Ref         `json:"sales_fx_ref,omitempty"`
	TradeTerms       Ref          `json:"trade_terms_ref"`
	NamedPlace       BusinessRef  `json:"named_place_ref"`
	PaymentTerms     Ref          `json:"payment_terms_ref"`
	Delivery         Delivery     `json:"delivery"`
	DocumentTemplate Ref          `json:"document_template_ref"`
	Sequence         Ref          `json:"sequence_ref"`
	ExpiresAt        string       `json:"expires_at"`
	CustomerNotes    string       `json:"customer_notes"`
	Evidence         []Evidence   `json:"evidence"`
	LegalTerms       *Ref         `json:"legal_terms_ref,omitempty"`
	// ConversionMode is sealed only for multi_order (TRD-INV-024). Empty is omitted, so a default
	// quote's commercial document is unchanged.
	ConversionMode string `json:"conversion_mode,omitempty"`
	// Waivers are the relaxations an apparel quote asks for (WBS S7-03, APP-VAL-05), sealed so the
	// approval that covers their findings is of this content. Omitted when the quote asks for none,
	// so every other commercial document is unchanged.
	Waivers []Waiver `json:"apparel_waivers,omitempty"`
	// DeliveryTolerance is the short and over shipment the revision offers (ADR-BR-EXT-007,
	// tolerance.go): part of what the customer accepts and the reviewers approve. Omitted when the
	// revision states none, so its commercial document is unchanged.
	DeliveryTolerance *DeliveryTolerance `json:"delivery_tolerance,omitempty"`
}

// Commercial is the commercial document a freeze seals (Python commercial.schema.json, on TRD's
// references): what the customer is offered, the server calculation (calculation.go), the parties
// as they read then, and every upstream fact it rests on with its content hash. Its business hash is
// Digest(document) (canonical.go). Documents sealed before the calculation was wired carry
// calculation null; nothing reviews or activates them. LegalTerms are the legal terms the revision
// seals and the formation they imply (legal.go); a document without legal terms has no such member
// and hashes as documents did before it existed.
type Commercial struct {
	QuoteID              string         `json:"quote_id"`
	BusinessRevision     int64          `json:"business_revision"`
	IssuedAt             string         `json:"issued_at"`
	Data                 Terms          `json:"data"`
	Calculation          *Calculation   `json:"calculation"`
	PartySnapshots       PartySnapshots `json:"party_snapshots"`
	DependencyManifest   []Dependency   `json:"dependency_manifest"`
	NormalizationVersion string         `json:"normalization_version"`
	LegalTerms           *LegalTerms    `json:"legal_terms,omitempty"`
}

// PartySnapshots are the parties as the freeze read them: the issuer's company profile and the
// customer's addresses of the bound party revision.
type PartySnapshots struct {
	Issuer   IssuerSnapshot   `json:"issuer"`
	Customer CustomerSnapshot `json:"customer"`
}

// IssuerSnapshot is the company profile of the issuer.
type IssuerSnapshot struct {
	CompanyID      string `json:"company_id"`
	LegalName      string `json:"legal_name"`
	RegistrationNo string `json:"registration_no"`
	Country        string `json:"country"`
	Address        string `json:"address"`
}

// CustomerSnapshot is the customer party revision and the addresses the quote uses.
type CustomerSnapshot struct {
	PartyID       string            `json:"party_id"`
	PartyRevision int64             `json:"party_revision"`
	Addresses     []AddressSnapshot `json:"addresses"`
}

// AddressSnapshot is one customer address with its role.
type AddressSnapshot struct {
	AddressID string `json:"address_id"`
	Role      string `json:"role"`
	Address   string `json:"address"`
}

// Dependency is one entry of the dependency manifest (Python commercial.schema.json dependency).
type Dependency struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Version     int64  `json:"version"`
	ContentHash string `json:"content_hash"`
}

// Facts are what the upstream contexts said about the references of a draft, each in a
// transaction of its own before TRD's, at the freeze's instant. A reference that is absent does
// not exist or lies outside the caller's data scope. A Check is the upstream's verdict, nil when the
// reference serves new business. Adopted are the POL revisions the calculation reads beyond the
// draft's own references (the costing's comparison currency and cost units), which the freeze binds
// and guards like them.
type Facts struct {
	Company   string // the company of the caller's scope
	Party     *Party
	Contact   *Contact
	Profile   *Profile
	Addresses map[AddressRef]Address
	Rfq       *Rfq
	Specs     map[SkuRef]Verdict
	Configs   map[Ref]Config
	Adopted   []Ref
	Snapshot  *Snapshot
	Sources   map[string]string // the EVD sources the caller reads, with their content SHA-256
}

// Verdict is an upstream verdict at a path of the request: nil when the reference serves new
// business.
type Verdict func(path string) error

func (c Verdict) at(path string) error {
	if c == nil {
		return nil
	}
	return c(path)
}

// Party is PTY's PartyRef v1 of the customer now.
type Party struct {
	Confirmed bool
	Revision  int64 // latest confirmed revision
	Customer  bool  // the party has the customer role
}

// Contact is a PTY contact now.
type Contact struct {
	PartyID    string
	RowVersion int64
	Confirmed  bool
	Emails     []string
}

// Profile is a published trading profile revision as PTY resolved it.
type Profile struct {
	Check         Verdict
	ContentHash   string
	PartyRevision int64
	PaymentTerms  Ref
	TradeTerms    Ref
	Contacts      []ContactRef
}

// Address is an address of a confirmed party revision as PTY resolved it.
type Address struct {
	Check   Verdict
	Role    string
	Address string
}

// Rfq is INQ's RfqRef v1 now: its row version, readiness and the hash of its complete line set.
// The calculation reads its customer, contact and lines.
type Rfq struct {
	RowVersion int64
	Ready      bool
	LinesHash  string
}

// Snapshot is CST's ResolvedSnapshot of the bound CostSnapshotRef v1: its adoptability now, the
// hash of the RFQ line set it costed and the evidence hash of its document. The calculation reads
// its costing and amounts.
type Snapshot struct {
	Check        Verdict // CST's adoptability now
	RfqLinesHash string
	EvidenceHash string
}

// Config is what POL said about one configuration revision at the freeze's instant: its verdict,
// content hash and the data the freeze judges itself. Nested are the revisions it names itself (a
// pricing policy's or tax application's tax profile, a payment or trade terms calendar), which the
// freeze adopts and guards too. A company profile's DefaultLegalTerms is adopted only by a quote
// that names no legal terms of its own (legal.go), so it is not Nested.
type Config struct {
	Check             Verdict
	ContentHash       string
	Nested            []Ref
	Policy            *Policy         // pricing_policy
	SequenceType      string          // number_sequence: its document type
	Renderer          string          // quote_document_template: its renderer version
	Company           *IssuerSnapshot // company_profile
	DefaultLegalTerms *Ref            // company_profile: its default legal terms, nil for none
	Legal             *Legal          // legal_terms
}

// Policy is what the freeze reads of a POL pricing policy: how long its quotes are valid.
type Policy struct {
	QuoteValidDays int
}

// Seal is what a freeze fixes: the normalized canonical commercial document and its business
// hash, issued_at and expires_at, the server calculation, and what the transaction guards (the POL
// revisions adopted, the RFQ binding and the cost snapshot).
type Seal struct {
	Commercial   []byte
	BusinessHash string
	IssuedAt     time.Time
	ExpiresAt    time.Time
	Calculation  *Calculation
	Configs      []Dependency // POL revisions, direct, adopted and nested, in kind, ID and revision order
	Rfq          Dependency
	Snapshot     SnapshotRef
	By           kernel.ActorRef
	Epoch        int64
	At           time.Time
	RootVersion  int64 // the root version the freeze committed at

	// LegalTerms is the legal terms revision the freeze adopted, the draft's or its issuer's default
	// (legal.go); nil for none. Set by SealDraft only: a stored seal holds it in its document.
	LegalTerms *Ref
}

// Calculate runs the server calculation of a freeze (WBS S3-02) on a draft whose references the
// freeze found known and in effect. It is the one place a freeze takes amounts from, never the
// client.
type Calculate func() (*Calculation, error)

// ErrNoCalculation means a freeze was asked to seal without the server calculation.
var ErrNoCalculation = errors.New("quote: a freeze needs the server calculation")

// Complete refuses a draft that lacks what a freeze needs, at the first missing member in document
// order: the customer and contact references have their own codes (CUSTOMER_REFERENCE_MISSING,
// CONTACT_REFERENCE_MISSING), the cost snapshot COST_SNAPSHOT_MISSING, the rest DRAFT_NOT_READY.
//
// The same rule is published over the api's QuoteData as api.MissingForFreeze, for callers that may
// not import the domain (the AI layer's gateway refuses an agent's draft a freeze would refuse,
// S4 G6). This package cannot call it and it cannot call this: the application's
// TestMissingForFreezeIsWhatTheFreezeAsks compares the two member by member and in every
// combination, so a member added or reordered here fails that test until the api's rule follows.
func (d Data) Complete() error {
	const p = "/args/data"
	missing := func(path string) error { return kernel.Reject(kernel.CodeDraftNotReady, p+path, "") }
	switch {
	case d.Issuer == nil:
		return missing("/issuer_ref")
	case d.Customer == nil:
		return fail(CodeCustomerReference, p+"/customer_ref", "")
	case d.Contact == nil:
		return fail(CodeContactReference, p+"/contact_ref", "")
	case d.Profile == nil:
		return missing("/trading_profile_ref")
	case len(d.Addresses) == 0:
		return missing("/customer_address_refs")
	case d.Rfq == nil:
		return missing("/rfq_ref")
	case d.Snapshot == nil:
		return fail(CodeCostSnapshotMissing, p+"/cost_snapshot_ref", "")
	case len(d.Lines) == 0:
		return missing("/lines")
	case d.Currency == nil:
		return missing("/currency_ref")
	case d.PricingPolicy == nil:
		return missing("/pricing_policy_ref")
	case d.TradeTerms == nil:
		return missing("/trade_terms_ref")
	case d.NamedPlace == nil:
		return missing("/named_place_ref")
	case d.PaymentTerms == nil:
		return missing("/payment_terms_ref")
	case d.Delivery == nil:
		return missing("/delivery")
	case d.DocumentTemplate == nil:
		return missing("/document_template_ref")
	case d.Sequence == nil:
		return missing("/sequence_ref")
	case d.ExpiresAt == "":
		return missing("/expires_at")
	case len(d.Evidence) == 0:
		return missing("/evidence")
	}
	return nil
}

// SealDraft judges a complete draft against facts for a freeze of revision rev of quote id at instant
// now (the freeze's issued_at), runs the server calculation and returns the commercial document
// and its business hash. Checks run in this order, each rule once: completeness, the draft's own
// rules and evidence, each reference known and in effect (customer, contact, trading profile,
// addresses, RFQ, specifications, configurations, cost snapshot), what the freeze judges itself
// (issuer, template, number sequence, the snapshot's RFQ line set), the validity window
// (TRD-INV-005), then the calculation: the cost scope (TRD-INV-006), the sales terms, the
// amounts, the comparison currency, the margin verdict and the payment plan (calc.Calculate). The
// legal terms (the draft's or the issuer's default) and the formation they imply are judged with
// what the freeze decides itself, after the template (legal.go).
func SealDraft(id string, rev int64, d Data, f Facts, calculate Calculate, now time.Time) (*Seal, error) {
	if calculate == nil {
		return nil, ErrNoCalculation
	}
	if err := d.Complete(); err != nil {
		return nil, err
	}
	readableSources := map[string]bool{}
	for s := range f.Sources {
		readableSources[s] = true
	}
	if err := CheckDraft(d, readableSources); err != nil {
		return nil, err
	}
	if err := references(d, f); err != nil {
		return nil, err
	}
	if err := content(d, f); err != nil {
		return nil, err
	}
	legalRef, legal, err := legalTerms(d, f)
	if err != nil {
		return nil, err
	}
	issued := kernel.Instant(now)
	expires, err := validity(d, f, issued)
	if err != nil {
		return nil, err
	}
	calc, err := calculate()
	if err != nil {
		return nil, err
	}
	if calc == nil {
		return nil, ErrNoCalculation
	}
	terms := sealedTerms(d)
	terms.LegalTerms = legalRef
	if err = calc.Check(terms); err != nil {
		return nil, err
	}
	var adopted []Ref
	if legalRef != nil {
		adopted = append(adopted, *legalRef)
	}
	configs := closure(d, f, adopted...)
	doc := Commercial{QuoteID: id, BusinessRevision: rev, IssuedAt: kernel.FormatTimestamp(issued), Data: terms, Calculation: calc,
		PartySnapshots: parties(terms, f), NormalizationVersion: NormalizationVersion, LegalTerms: legal}
	doc.DependencyManifest = append(doc.DependencyManifest, configs...)
	rfq := Dependency{Kind: DependencyRfq, ID: terms.Rfq.RfqID, Version: terms.Rfq.RowVersion, ContentHash: f.Rfq.LinesHash}
	doc.DependencyManifest = append(doc.DependencyManifest, rfq,
		Dependency{Kind: DependencyCostSnapshot, ID: terms.Snapshot.SnapshotID, Version: 1, ContentHash: f.Snapshot.EvidenceHash},
		Dependency{Kind: DependencyTradingProfile, ID: terms.Profile.PartyID, Version: terms.Profile.Revision, ContentHash: f.Profile.ContentHash})
	for _, s := range d.Sources() {
		doc.DependencyManifest = append(doc.DependencyManifest, Dependency{Kind: DependencySource, ID: s, Version: 1, ContentHash: f.Sources[s]})
	}
	for i, dep := range doc.DependencyManifest {
		if !hexHash.MatchString(dep.ContentHash) {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, fmt.Sprintf("/dependency_manifest/%d/content_hash", i),
				"An upstream fact has no content hash")
		}
	}
	tree, err := TreeOf(doc)
	if err != nil {
		return nil, err
	}
	canonical, hash, err := Digest(tree)
	if err != nil {
		return nil, err
	}
	return &Seal{Commercial: canonical, BusinessHash: hash, IssuedAt: issued, ExpiresAt: expires, Calculation: calc, Configs: configs,
		Rfq: rfq, Snapshot: terms.Snapshot, LegalTerms: legalRef}, nil
}

var hexHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// references judges every reference of a complete draft as its owner answered.
func references(d Data, f Facts) error {
	const p = "/args/data"
	if d.Issuer.ID != f.Company {
		return kernel.Reject(kernel.CodeReferenceInvalid, p+"/issuer_ref/id", "The issuer is the company of the scope")
	}
	if err := f.CheckCustomer(*d.Customer, p+"/customer_ref"); err != nil {
		return err
	}
	if err := f.CheckContact(*d.Contact, *d.Customer, p+"/contact_ref"); err != nil {
		return err
	}
	pr := f.Profile
	if pr == nil || d.Profile.PartyID != d.Customer.PartyID {
		return kernel.Reject(kernel.CodeReferenceInvalid, p+"/trading_profile_ref", "")
	}
	if err := pr.Check.at(p + "/trading_profile_ref"); err != nil {
		return err
	}
	if pr.PartyRevision != d.Customer.Revision {
		return fail(CodeReferenceStale, p+"/trading_profile_ref", "The trading profile binds another party revision")
	}
	if !slices.Contains(pr.Contacts, *d.Contact) {
		return kernel.Reject(kernel.CodeReferenceInvalid, p+"/contact_ref", "The trading profile does not pin the contact")
	}
	if errs := f.CheckAddresses(d.Addresses, *d.Customer, p+"/customer_address_refs"); len(errs) > 0 {
		return errs[0]
	}
	switch r := f.Rfq; {
	case r == nil:
		return kernel.Reject(kernel.CodeReferenceInvalid, p+"/rfq_ref", "")
	case !r.Ready || r.RowVersion != d.Rfq.RowVersion:
		return fail(CodeReferenceStale, p+"/rfq_ref", "The RFQ is not ready at the bound row version")
	}
	for i, l := range d.Lines {
		path := fmt.Sprintf("%s/lines/%d/sku_ref", p, i)
		check, ok := f.Specs[l.Sku]
		if !ok {
			return kernel.Reject(kernel.CodeReferenceInvalid, path, "")
		}
		if err := check.at(path); err != nil {
			return err
		}
	}
	for _, field := range d.Fields() {
		if err := f.CheckConfig(field.Ref, field.Path, ""); err != nil {
			return err
		}
	}
	if f.Snapshot == nil {
		return kernel.Reject(kernel.CodeReferenceInvalid, p+"/cost_snapshot_ref", "")
	}
	if err := f.Snapshot.Check.at(p + "/cost_snapshot_ref"); err != nil {
		return err
	}
	for _, r := range f.Adopted {
		if err := f.CheckConfig(r, p+"/cost_snapshot_ref", "A configuration the costing adopted is unknown"); err != nil {
			return err
		}
	}
	return nil
}

// CheckCustomer refuses customer c at path unless it is a confirmed customer at its latest revision.
func (f Facts) CheckCustomer(c PartyRef, path string) error {
	switch party := f.Party; {
	case party == nil || !party.Customer:
		return kernel.Reject(kernel.CodeReferenceInvalid, path, "")
	case !party.Confirmed || party.Revision != c.Revision:
		return fail(CodeReferenceStale, path, "The customer is not confirmed in the bound revision")
	}
	return nil
}

// CheckContact refuses contact c at path unless it is a confirmed contact of customer at its row version.
func (f Facts) CheckContact(c ContactRef, customer PartyRef, path string) error {
	switch x := f.Contact; {
	case x == nil || x.PartyID != customer.PartyID:
		return kernel.Reject(kernel.CodeReferenceInvalid, path, "")
	case !x.Confirmed || x.RowVersion != c.RowVersion:
		return fail(CodeReferenceStale, path, "The contact is not confirmed at the bound row version")
	}
	return nil
}

// CheckAddresses returns what is wrong with the customer addresses as at path: each is a current address
// of customer at its bound revision, one per role, and one of them is a buyer or billing address.
func (f Facts) CheckAddresses(as []AddressRef, customer PartyRef, path string) []error {
	var problems []error
	roles := map[string]bool{}
	for i, a := range as {
		at := fmt.Sprintf("%s/%d", path, i)
		r, ok := f.Addresses[a]
		if !ok || a.PartyID != customer.PartyID || a.PartyRevision != customer.Revision {
			problems = append(problems, kernel.Reject(kernel.CodeReferenceInvalid, at, ""))
			continue
		}
		if err := r.Check.at(at); err != nil {
			problems = append(problems, err)
			continue
		}
		if roles[r.Role] {
			problems = append(problems, kernel.Reject(kernel.CodeInvalidKnownValue, at, "One address per role"))
		}
		roles[r.Role] = true
	}
	if len(problems) == 0 && !slices.ContainsFunc(customerAddressRoles, func(r string) bool { return roles[r] }) {
		problems = append(problems, kernel.Reject(kernel.CodeReferenceInvalid, path, "A buyer or billing address addresses the document"))
	}
	return problems
}

// CheckConfig refuses POL revision r at path unless it and the revisions it names are in force; unknown is
// the reason for one POL does not know.
func (f Facts) CheckConfig(r Ref, path, unknown string) error {
	c, ok := f.Configs[r]
	if !ok {
		return kernel.Reject(kernel.CodeReferenceInvalid, path, unknown)
	}
	if err := c.Check.at(path); err != nil {
		return err
	}
	for _, n := range c.Nested {
		nc, ok := f.Configs[n]
		if !ok {
			return kernel.Reject(kernel.CodeReferenceInvalid, path, "A configuration it names is unknown")
		}
		if err := nc.Check.at(path); err != nil {
			return err
		}
	}
	return nil
}

// content judges what the freeze decides itself, beyond the server calculation: the issuer's
// company profile, the template's renderer, the number sequence's document type, and that the cost
// snapshot costed the RFQ's line set as INQ answers it now (the calculation compares the RFQ, its
// row version and the lines one by one).
func content(d Data, f Facts) error {
	const p = "/args/data"
	if f.Configs[*d.Issuer].Company == nil {
		return kernel.Reject(kernel.CodeReferenceInvalid, p+"/issuer_ref", "")
	}
	if _, known := PrintsLegalTerms(f.Configs[*d.DocumentTemplate].Renderer); !known {
		return fail(CodeDependencyNotSupported, p+"/document_template_ref", "The template's renderer is not supported")
	}
	if f.Configs[*d.Sequence].SequenceType != DocumentTypeQuote {
		return kernel.Reject(kernel.CodeReferenceInvalid, p+"/sequence_ref", "The number sequence does not number quotes")
	}
	if f.Snapshot.RfqLinesHash != f.Rfq.LinesHash {
		return fail(CodeComparisonBasisMismatch, p+"/cost_snapshot_ref", "The cost snapshot costed another line set of the RFQ")
	}
	return nil
}

// validity checks issued < expires ≤ issued + quote_valid_days × 86400 s (TRD-INV-005, Python
// _seal_quote_timing): QUOTE_EXPIRED when the quote would expire at or before it is issued,
// QUOTE_VALIDITY_INVALID beyond the pricing policy's validity.
func validity(d Data, f Facts, issued time.Time) (time.Time, error) {
	const p = "/args/data/expires_at"
	expires, err := kernel.ParseTimestamp(d.ExpiresAt)
	if err != nil {
		return time.Time{}, kernel.Reject(kernel.CodeSchemaInvalid, p, "")
	}
	expires = kernel.Instant(expires)
	policy := f.Configs[*d.PricingPolicy].Policy
	if policy == nil {
		return time.Time{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/data/pricing_policy_ref", "")
	}
	days := policy.QuoteValidDays
	if days <= 0 {
		return time.Time{}, fail(CodeQuoteValidityInvalid, "/args/data/pricing_policy_ref", "The pricing policy bounds no validity")
	}
	if !expires.After(issued) {
		return time.Time{}, fail(CodeQuoteExpired, p, "The quote expires at or before it is issued")
	}
	if expires.After(issued.Add(time.Duration(days) * 24 * time.Hour)) {
		return time.Time{}, fail(CodeQuoteValidityInvalid, p, fmt.Sprintf("The quote is valid at most %d days", days))
	}
	return expires, nil
}

// sealedTerms returns the commercial data of a complete draft: required members present, addresses
// in address ID order, stated base quantities without trailing zeros (lines, charges and evidence
// are sorted, and the other line decimals trimmed, by the normalization).
func sealedTerms(d Data) Terms {
	t := Terms{Issuer: *d.Issuer, Customer: *d.Customer, Contact: *d.Contact, Profile: *d.Profile,
		Addresses: slices.Clone(d.Addresses), Rfq: *d.Rfq, Snapshot: *d.Snapshot, Lines: slices.Clone(d.Lines),
		Charges: slices.Clone(d.Charges), Currency: *d.Currency, PricingPolicy: *d.PricingPolicy, SalesFX: d.SalesFX,
		TradeTerms: *d.TradeTerms, NamedPlace: *d.NamedPlace, PaymentTerms: *d.PaymentTerms, Delivery: *d.Delivery,
		DocumentTemplate: *d.DocumentTemplate, Sequence: *d.Sequence, ExpiresAt: d.ExpiresAt, Evidence: slices.Clone(d.Evidence)}
	if t.Charges == nil {
		t.Charges = []Charge{}
	}
	if d.CustomerNotes != nil {
		t.CustomerNotes = *d.CustomerNotes
	}
	// single_full is the default and is not part of the document (TRD-INV-024). A cap on that
	// default is refused before the seal; clearing it here keeps a document that omitted the
	// members byte-for-byte what it was.
	if d.ConversionMode == ModeMultiOrder {
		t.ConversionMode = ModeMultiOrder
	}
	t.Waivers = slices.Clone(d.Waivers)
	// A tolerance of zeros is no tolerance: the document omits it (tolerance.go).
	// CheckDraft refused a ratio that is not one, so the error branch keeps what the draft holds.
	if r, err := d.DeliveryTolerance.Ratios(""); err == nil {
		t.DeliveryTolerance = r.Tolerance()
	} else {
		t.DeliveryTolerance = d.DeliveryTolerance
	}
	for i := range t.Lines {
		if t.Lines[i].BaseQuantity != "" {
			t.Lines[i].BaseQuantity = trimDecimal(t.Lines[i].BaseQuantity)
		}
		if t.ConversionMode != ModeMultiOrder {
			t.Lines[i].MaxOrderQuantity = ""
			t.Lines[i].Uncapped = false
			continue
		}
		if t.Lines[i].MaxOrderQuantity != "" {
			t.Lines[i].MaxOrderQuantity = trimDecimal(t.Lines[i].MaxOrderQuantity)
		}
	}
	slices.SortFunc(t.Addresses, func(a, b AddressRef) int { return cmp.Compare(a.AddressID, b.AddressID) })
	return t
}

// closure returns the POL revisions the draft adopts, directly, through the calculation (Adopted),
// as legal terms (its issuer's default) or through the revisions those name, with their content
// hashes, in kind, ID and revision order.
func closure(d Data, f Facts, legal ...Ref) []Dependency {
	direct := append(append(d.ConfigRefs(), f.Adopted...), legal...)
	refs := slices.Clone(direct)
	for _, r := range direct {
		refs = append(refs, f.Configs[r].Nested...)
	}
	var out []Dependency
	for _, r := range sortedRefs(refs) {
		out = append(out, Dependency{Kind: r.Kind, ID: r.ID, Version: r.Revision, ContentHash: f.Configs[r].ContentHash})
	}
	return out
}

func parties(t Terms, f Facts) PartySnapshots {
	ps := PartySnapshots{Issuer: *f.Configs[t.Issuer].Company,
		Customer: CustomerSnapshot{PartyID: t.Customer.PartyID, PartyRevision: t.Customer.Revision, Addresses: []AddressSnapshot{}}}
	ps.Issuer.CompanyID = t.Issuer.ID
	for _, a := range t.Addresses {
		r := f.Addresses[a]
		ps.Customer.Addresses = append(ps.Customer.Addresses, AddressSnapshot{AddressID: a.AddressID, Role: r.Role, Address: r.Address})
	}
	return ps
}

var minor = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,23})$`)
var signedMinor = regexp.MustCompile(`^(?:0|-?[1-9][0-9]{0,23})$`)

// Check verifies the form of a server calculation against the terms it computed before a freeze
// seals it: one amount line per quote line and per charge, amounts in minor units, net + tax =
// payable, the payments adding up to the payable amount, a known margin verdict whose shortfall is
// positive exactly when the margin requires approval, a known cost basis and the current
// calculation version. The arithmetic is the calculation's (TRD-INV-007, TRD-INV-008); this only
// refuses a calculation that does not fit the revision.
func (c Calculation) Check(t Terms) error {
	const p = "/calculation"
	bad := func(path string) error {
		return kernel.Reject(kernel.CodeInvalidKnownValue, p+path, "The server calculation does not fit the revision")
	}
	ids := func(lines []AmountLine) []string {
		var out []string
		for _, l := range lines {
			out = append(out, l.ID)
		}
		slices.Sort(out)
		return out
	}
	var lineIDs, chargeIDs []string
	for _, l := range t.Lines {
		lineIDs = append(lineIDs, l.LineID)
	}
	for _, ch := range t.Charges {
		chargeIDs = append(chargeIDs, ch.ChargeID)
	}
	slices.Sort(lineIDs)
	slices.Sort(chargeIDs)
	if !slices.Equal(ids(c.Lines), lineIDs) {
		return bad("/lines")
	}
	if !slices.Equal(ids(c.Charges), chargeIDs) {
		return bad("/charges")
	}
	for _, l := range append(slices.Clone(c.Lines), c.Charges...) {
		if !sums(l.NetMinor, l.TaxMinor, l.PayableMinor) {
			return bad("/lines")
		}
	}
	shortfall, err := kernel.ParseDecimal(c.MarginShortfall, ShortfallFormat)
	switch {
	case !sums(c.NetMinor, c.TaxMinor, c.PayableMinor):
		return bad("/payable_minor")
	case !minor.MatchString(c.ComparisonRevenueMinor) || !minor.MatchString(c.CostMinor) || !minor.MatchString(c.MarginDenominator):
		return bad("/comparison_revenue_minor")
	case !signedMinor.MatchString(c.ProfitMinor) || !signedMinor.MatchString(c.MarginNumerator):
		return bad("/profit_minor")
	case c.MarginRule != MarginPass && c.MarginRule != MarginRequiresApproval:
		return bad("/margin_rule")
	case err != nil || (shortfall.Sign() > 0) != (c.MarginRule == MarginRequiresApproval):
		return bad("/margin_shortfall")
	case c.CostBasis != CostBasisNominalDirect:
		return bad("/cost_basis")
	case c.CalculationVersion != CalculationVersion:
		return bad("/calculation_version")
	case c.ExcludedCostCategories == nil || len(c.Payments) == 0:
		return bad("/payments")
	}
	total := new(big.Int)
	for _, pay := range c.Payments {
		if !minor.MatchString(pay.AmountMinor) {
			return bad("/payments")
		}
		total.Add(total, integerOf(pay.AmountMinor))
	}
	if total.Cmp(integerOf(c.PayableMinor)) != 0 {
		return bad("/payments")
	}
	return nil
}

// sums reports whether net and tax are minor amounts adding up to payable.
func sums(net, tax, payable string) bool {
	if !minor.MatchString(net) || !minor.MatchString(tax) || !minor.MatchString(payable) {
		return false
	}
	return new(big.Int).Add(integerOf(net), integerOf(tax)).Cmp(integerOf(payable)) == 0
}

// integerOf parses a minor amount the caller matched against minor.
func integerOf(s string) *big.Int {
	n, _ := new(big.Int).SetString(s, 10)
	return n
}

// ParseCommercial decodes a sealed commercial document after checking it hashes to hash
// (BUSINESS_HASH_MISMATCH otherwise): a stored document that does not hash to its business hash is
// corrupt and never used.
func ParseCommercial(doc []byte, hash string) (Commercial, error) {
	if Hash(doc) != hash {
		return Commercial{}, fail(CodeBusinessHashMismatch, "/business_hash", "The commercial document does not hash to its business hash")
	}
	var c Commercial
	if err := json.Unmarshal(doc, &c); err != nil {
		return Commercial{}, err
	}
	return c, nil
}

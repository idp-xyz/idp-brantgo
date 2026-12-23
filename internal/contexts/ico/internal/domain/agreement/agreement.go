// Package agreement is the agreement of two companies of one group on what one sells to the other and at which price
// (关联交易协议; S8-02, ICO-AGG-InternalAgreement, SM-ICO-AGREEMENT, ICO-INV-003 and ICO-INV-004). Each company holds a copy; both
// copies are derived from the same sealed messages, whatever order the two companies' messages met in.
package agreement

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Kinds of the messages about an agreement.
const (
	KindProposed = "internal_agreement.proposed" // Terms
	KindSigned   = "internal_agreement.signed"   // Signed
	KindDeclined = "internal_agreement.declined" // Declined
	KindEnded    = "internal_agreement.ended"    // Ended
)

// Kinds are all of them.
var Kinds = []string{KindProposed, KindSigned, KindDeclined, KindEnded}

// States of an agreement (SM-ICO-AGREEMENT). A signed agreement is in force in the time its versions state.
const (
	Proposed = "proposed" // no version is signed by both; the latest waits for signatures
	Declined = "declined" // no version is signed by both; the latest was declined
	Signed   = "signed"   // a version is signed by both
	Ended    = "ended"    // a company gave notice; the end is EndsAt
)

// Terms are one version of the agreement: what each company signs, by its hash. SkuIDs are the goods it covers, none
// for every SKU. Evidence are the sources of the proposing company, its transfer-pricing file among them.
//
// NOT VERIFIED: no tax adviser confirmed that a price found by these rules is an arm's-length price.
type Terms struct {
	AgreementID   string        `json:"agreement_id"`
	Version       int64         `json:"version"`
	Number        string        `json:"number"`
	Seller        string        `json:"seller_company_id"`
	Buyer         string        `json:"buyer_company_id"`
	Currency      seal.Currency `json:"currency"`
	GroupCurrency seal.Currency `json:"group_currency"`
	Price         PriceRule     `json:"price"`
	SkuIDs        []string      `json:"sku_ids,omitempty"`
	TradeTerms    string        `json:"trade_terms"`
	PaymentDays   int           `json:"payment_days"`
	NoticeDays    int           `json:"notice_days"`
	ValidFrom     time.Time     `json:"valid_from"`
	ValidUntil    time.Time     `json:"valid_until"`
	DisclosesCost bool          `json:"discloses_cost"`
	Evidence      []Evidence    `json:"evidence"`
}

// Evidence is a source of the proposing company with its content hash.
type Evidence struct {
	SourceID      string `json:"source_id"`
	ContentSHA256 string `json:"content_sha256"`
}

// SignedTerms is a company's signature of the terms of Version, whose hash is TermsSHA256.
type SignedTerms struct {
	Version     int64  `json:"version"`
	TermsSHA256 string `json:"terms_sha256"`
}

// DeclinedTerms is a company's refusal of Version.
type DeclinedTerms struct {
	Version int64  `json:"version"`
	Reason  string `json:"reason"`
}

// EndNotice is a company's notice that the agreement ends at EndsAt.
type EndNotice struct {
	EndsAt time.Time `json:"ends_at"`
	Reason string    `json:"reason"`
}

// Version is one version of the agreement with what became of it.
type Version struct {
	Terms
	SHA256     string
	Proposed   seal.Stamp
	Signatures []seal.Stamp // a company signs once; again only when the first signature was by the person who signed for the other
	Decline    *Decline
}

// Decline is who declined a version and why.
type Decline struct {
	seal.Stamp
	Reason string
}

// End is a notice of end.
type End struct {
	seal.Stamp
	EndsAt time.Time
	Reason string
}

// Agreement is the agreement as its messages say.
type Agreement struct {
	ID       string
	Versions []Version // by number, from 1
	Ends     []End
}

func refuse(path, reason string) error { return kernel.Reject(kernel.CodeInvalidState, path, reason) }

// Apply applies message m to a. It refuses an act that no company can have sealed: one on a version that does not
// exist, of a company that is not a party, or on other terms than the version's.
func (a *Agreement) Apply(m seal.Message) error {
	switch m.Kind {
	case KindProposed:
		t, err := seal.Body[Terms](m)
		if err != nil {
			return err
		}
		return a.propose(t, m.ObjectID, m.Stamp())
	case KindSigned:
		s, err := seal.Body[SignedTerms](m)
		if err != nil {
			return err
		}
		v, err := a.version(s.Version, m.From)
		if err != nil {
			return err
		}
		if s.TermsSHA256 != v.SHA256 {
			return refuse("/args/content_sha256", "The signature is on other terms than the version's")
		}
		v.Signatures = append(v.Signatures, m.Stamp())
		return nil
	case KindDeclined:
		d, err := seal.Body[DeclinedTerms](m)
		if err != nil {
			return err
		}
		v, err := a.version(d.Version, m.From)
		if err != nil {
			return err
		}
		if v.Decline == nil {
			v.Decline = &Decline{Stamp: m.Stamp(), Reason: d.Reason}
		}
		return nil
	case KindEnded:
		n, err := seal.Body[EndNotice](m)
		if err != nil {
			return err
		}
		if len(a.Versions) == 0 || !a.party(m.From) {
			return refuse("/args/agreement_id", "The company is not a party of the agreement")
		}
		a.Ends = append(a.Ends, End{Stamp: m.Stamp(), EndsAt: kernel.Instant(n.EndsAt), Reason: n.Reason})
		return nil
	}
	return fmt.Errorf("ico: %s is not a message about an agreement", m.Kind)
}

func (a *Agreement) propose(t Terms, id string, by seal.Stamp) error {
	first := len(a.Versions) == 0
	switch {
	case t.AgreementID != id:
		return refuse("/args/agreement_id", "The terms are another agreement's")
	case t.Version != int64(len(a.Versions))+1:
		return refuse("/args/version", "The version does not follow the agreement's latest")
	case t.Seller == t.Buyer || (by.Company != t.Seller && by.Company != t.Buyer):
		return refuse("/args/side", "The proposing company is not a party of the agreement")
	case !first && (id != a.ID || t.Seller != a.Versions[0].Seller || t.Buyer != a.Versions[0].Buyer):
		return refuse("/args/side", "A version keeps the agreement's parties")
	case !first && by.Company != a.Proposer():
		return refuse("/args/agreement_id", "Only the company that proposed the agreement proposes its versions")
	}
	sha, err := seal.HashOf(t)
	if err != nil {
		return err
	}
	a.ID = id
	a.Versions = append(a.Versions, Version{Terms: t, SHA256: sha, Proposed: by})
	return nil
}

func (a *Agreement) party(company string) bool {
	return company == a.Versions[0].Seller || company == a.Versions[0].Buyer
}

// version returns version n for an act of company on it.
func (a *Agreement) version(n int64, company string) (*Version, error) {
	v := a.Version(n)
	if v == nil {
		return nil, refuse("/args/version", "The agreement has no such version")
	}
	if !a.party(company) {
		return nil, refuse("/args/agreement_id", "The company is not a party of the agreement")
	}
	return v, nil
}

// Version returns version n, nil when there is none.
func (a *Agreement) Version(n int64) *Version {
	if n < 1 || n > int64(len(a.Versions)) {
		return nil
	}
	return &a.Versions[n-1]
}

// Latest returns the latest version.
func (a *Agreement) Latest() *Version { return a.Version(int64(len(a.Versions))) }

// Proposer returns the company that proposed the agreement and so authors its versions.
func (a *Agreement) Proposer() string { return a.Versions[0].Proposed.Company }

// SignedBy reports whether company signed v.
func (v *Version) SignedBy(company string) bool {
	return slices.ContainsFunc(v.Signatures, func(s seal.Stamp) bool { return s.Company == company })
}

// Agreed reports whether both companies signed v, by two different people, and neither declined it.
func (v *Version) Agreed() bool {
	if v.Decline != nil {
		return false
	}
	for _, s := range v.Signatures {
		for _, b := range v.Signatures {
			if s.Company == v.Seller && b.Company == v.Buyer && s.By != b.By {
				return true
			}
		}
	}
	return false
}

// MayPropose refuses a further version while the latest still waits for signatures, and once a company gave notice.
func (a *Agreement) MayPropose() error {
	switch v := a.Latest(); {
	case len(a.Ends) > 0:
		return refuse("/args/agreement_id", "A company gave notice of the agreement's end")
	case v.Decline == nil && !v.Agreed():
		return refuse("/args/agreement_id", "The latest version still waits for a signature: it is signed or declined first")
	}
	return nil
}

// Waiting returns the latest version while it waits for a signature, nil when it does not: the version MaySign and
// MayDecline act on.
func (a *Agreement) Waiting() *Version {
	v, err := a.waits(int64(len(a.Versions)))
	if err != nil {
		return nil
	}
	return v
}

// LacksSignatureOf reports whether company still has to sign v, which waits: it did not, or both companies' signatures
// are of one person and either company may give another's.
func (v *Version) LacksSignatureOf(company string) bool {
	return !v.SignedBy(company) || len(v.Signatures) > 1
}

// waits refuses an act on version n unless it is the latest and waits for a signature.
func (a *Agreement) waits(n int64) (*Version, error) {
	v := a.Version(n)
	switch {
	case v == nil:
		return nil, refuse("/args/version", "The agreement has no such version")
	case n != a.Latest().Version:
		return nil, refuse("/args/version", "A later version was proposed")
	case len(a.Ends) > 0:
		return nil, refuse("/args/agreement_id", "A company gave notice of the agreement's end")
	case v.Decline != nil:
		return nil, refuse("/args/version", "The version was declined")
	case v.Agreed():
		return nil, refuse("/args/version", "Both companies signed the version")
	}
	return v, nil
}

// MaySign returns version n for the signature of by for company, or refuses it: only a version that waits is signed, by
// a person who neither proposed it nor signed it.
func (a *Agreement) MaySign(n int64, by kernel.ActorRef, company string) (*Version, error) {
	v, err := a.waits(n)
	switch {
	case err != nil:
		return nil, err
	case v.Proposed.By == by:
		return nil, kernel.RejectAs(CodeIndependent, kernel.CategoryInvalid, "/", "Who proposed the version does not sign it")
	case slices.ContainsFunc(v.Signatures, func(s seal.Stamp) bool { return s.By == by && s.Company != company }):
		return nil, kernel.RejectAs(CodeIndependent, kernel.CategoryInvalid, "/", "The two companies' signatures are of two different people")
	case v.SignedBy(company) && (len(v.Signatures) == 1 || slices.ContainsFunc(v.Signatures, func(s seal.Stamp) bool { return s.By == by })):
		return nil, refuse("/args/version", "The company signed the version; the other company's signature is missing")
	}
	return v, nil
}

// MayDecline returns version n for company's refusal of it, or refuses it: a company does not decline what it signed.
func (a *Agreement) MayDecline(n int64, company string) (*Version, error) {
	v, err := a.waits(n)
	if err == nil && v.SignedBy(company) {
		return nil, refuse("/args/version", "The company signed the version")
	}
	return v, err
}

// MayEnd refuses company's notice that the agreement ends at end when no version is signed by both, when the company
// gave notice before, or when end is nearer to now than the notice days of the latest version both signed.
func (a *Agreement) MayEnd(company string, end, now time.Time) error {
	if slices.ContainsFunc(a.Ends, func(e End) bool { return e.Company == company }) {
		return refuse("/args/agreement_id", "The company gave notice before")
	}
	for i := len(a.Versions) - 1; i >= 0; i-- {
		if v := &a.Versions[i]; v.Agreed() {
			if end.Before(now.AddDate(0, 0, v.NoticeDays)) {
				return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/ends_at", "The agreement ends with "+strconv.Itoa(v.NoticeDays)+" days' notice")
			}
			return nil
		}
	}
	return refuse("/args/agreement_id", "No version of the agreement is signed by both companies")
}

// CodeIndependent is INDEPENDENT_REVIEW_REQUIRED of the error catalog.
const CodeIndependent = "INDEPENDENT_REVIEW_REQUIRED"

// Ending returns the earliest end a company gave notice of, nil without a notice.
func (a *Agreement) Ending() *End {
	var first *End
	for i := range a.Ends {
		if first == nil || a.Ends[i].EndsAt.Before(first.EndsAt) {
			first = &a.Ends[i]
		}
	}
	return first
}

// State returns the agreement's state.
func (a *Agreement) State() string {
	agreed := slices.ContainsFunc(a.Versions, func(v Version) bool { return v.Agreed() })
	switch {
	case len(a.Ends) > 0:
		return Ended
	case agreed:
		return Signed
	case a.Latest().Decline != nil:
		return Declined
	}
	return Proposed
}

// At returns the version in force at t: of those both signed whose time has begun the latest, unless its time has run
// out or the agreement has ended. It is nil when none is in force.
func (a *Agreement) At(t time.Time) *Version {
	for i := len(a.Versions) - 1; i >= 0; i-- {
		v := &a.Versions[i]
		if !v.Agreed() || t.Before(v.ValidFrom) {
			continue
		}
		if _, until := a.period(v); t.Before(until) {
			return v
		}
		return nil
	}
	return nil
}

// period returns the time v applies in, once it is signed: from its beginning until its end, the agreement's, or the
// beginning of a later version both signed.
func (a *Agreement) period(v *Version) (from, until time.Time) {
	from, until = v.ValidFrom, v.ValidUntil
	if e := a.Ending(); e != nil && e.EndsAt.Before(until) {
		until = e.EndsAt
	}
	for i := v.Version; i < int64(len(a.Versions)); i++ {
		if next := &a.Versions[i]; next.Agreed() && next.ValidFrom.Before(until) {
			until = next.ValidFrom
		}
	}
	return from, until
}

// Clash returns the version of another agreement that company signed, for goods and a time of v in v's direction; nil
// when there is none (ICO-INV-003). Each company checks it before it signs, so of two agreements that overlap at most
// one is ever signed by both.
func (a *Agreement) Clash(v *Version, others []*Agreement, company string) *Version {
	from, until := a.period(v)
	for _, o := range others {
		if o.ID == a.ID {
			continue
		}
		for i := range o.Versions {
			w := &o.Versions[i]
			if w.Decline != nil || !w.SignedBy(company) || w.Seller != v.Seller || w.Buyer != v.Buyer || !shareGoods(v.SkuIDs, w.SkuIDs) {
				continue
			}
			if f, u := o.period(w); f.Before(u) && f.Before(until) && from.Before(u) { // one replaced before it began has no time
				return w
			}
		}
	}
	return nil
}

func shareGoods(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	return slices.ContainsFunc(a, func(s string) bool { return slices.Contains(b, s) })
}

// Covers reports whether t covers SKU sku.
func (t Terms) Covers(sku string) bool { return len(t.SkuIDs) == 0 || slices.Contains(t.SkuIDs, sku) }

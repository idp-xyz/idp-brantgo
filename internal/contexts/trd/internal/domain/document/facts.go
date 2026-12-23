package document

import "go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"

// Facts are what a formal document prints that the commercial document names by reference only.
// The command resolves each from the exact revision the frozen document binds, before its
// transaction; Prepare refuses a fact for another reference (REFERENCE_INVALID) and a POL revision
// whose content hash is not the one the dependency manifest pins (REFERENCE_STALE). Unit and
// currency codes need no fact: a POL unit's and currency's config_id is its code. The delivery
// needs none either: the frozen document holds it whole (data.delivery, as in Python).
type Facts struct {
	// Customer is the customer's name at the bound party revision (PTY PartyRevision.Name; Python
	// party_snapshots.customer.name).
	Customer Party
	// Contact is the contact's name at the bound row version (PTY ContactView.Name; Python
	// party_snapshots.contact_name).
	Contact Contact
	// Items name each line's SKU specification revision (CAT; Python sku_profile item_name and
	// specification_version).
	Items map[quote.SkuRef]Item
	// Currency is the quote currency's revision (POL currency).
	Currency Currency
	// TradeTerms is the trade terms revision (POL trade_terms); it also plays Python's trade scope
	// and names the named place (Python's location name of named_place_ref): the document's
	// named_place_ref is a location no Brant context names.
	TradeTerms TradeTerms
	// Sequence is the revision of the number sequence the number is issued from (POL number_sequence) and Fees
	// name the charges' fee categories (POL fee_category); quote-text/0.5.0 and 0.6.0 print them, no other.
	Sequence Sequence
	Fees     map[quote.Ref]Fee
}

// Sequence is a POL number_sequence revision with its content hash and the time zone it counts its years
// in, which is the zone the document's days are counted in: the day of a document numbered for 2027 is
// never one of 2026.
type Sequence struct {
	Ref         quote.Ref
	ContentHash string
	TimeZone    string
}

// Fee is a POL fee_category revision's content hash and name.
type Fee struct {
	ContentHash string
	Name        string
}

// Party is a party at a confirmed revision and its name.
type Party struct {
	Ref  quote.PartyRef
	Name string
}

// Contact is a contact at a row version and its name.
type Contact struct {
	Ref  quote.ContactRef
	Name string
}

// Item is how a document names a SKU specification revision: the item's name and the
// specification's label.
type Item struct {
	Name          string
	Specification string
}

// Currency is a POL currency revision with its content hash and minor units (0–4).
type Currency struct {
	Ref         quote.Ref
	ContentHash string
	MinorUnits  int
}

// TradeTerms is a POL trade_terms revision with its content hash and what the document prints of
// it.
type TradeTerms struct {
	Ref                quote.Ref
	ContentHash        string
	Incoterm           string
	Edition            string
	ResponsibilityNote string
	NamedPlace         string
}

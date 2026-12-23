package api

import (
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list queries (S7-06 read models): a page of the parties or the contacts the caller sees,
// most recently changed first (kernel.ListCursor), audited under pty.read. A party or a contact
// is seen as party.get and contact.get decide it; the data scope is applied in the query.

// Statuses a PartyQuery or a ContactQuery may name.
var ListStatuses = []string{"draft", "confirmed", "inactive"}

// PartyQuery asks for a page of parties. Status and Role narrow; Search keeps the parties whose
// name or ID contains the text, whatever its case, which is also how a person looks for a party
// that may already exist before adding one. After is the Next of the previous page, empty for
// the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type PartyQuery struct {
	Status string
	Role   string
	Search string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q PartyQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(ListStatuses, q.Status):
		return schema("/status")
	case q.Role != "" && q.Role != RoleCustomer && q.Role != RoleSupplier:
		return schema("/role")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// PartySummary is one party of a list. Addresses are its current ones, as party.get shows them.
type PartySummary struct {
	PartyID      string
	Name         string
	Status       string   `enum:"draft,confirmed,inactive"`
	Roles        []string `enum:"customer,supplier"`
	Revision     int64
	RowVersion   int64
	OwnerActorID string
	Addresses    []Address
	UpdatedAt    time.Time
}

// PartyPage is a page of a PartyQuery. Next is the After of the following page, empty on the last.
type PartyPage struct {
	Parties []PartySummary
	Next    string
}

// ContactQuery asks for a page of contacts. PartyID narrows to one party's contacts; Status and
// Search are PartyQuery's.
type ContactQuery struct {
	PartyID string
	Status  string
	Search  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q ContactQuery) Validate() error {
	switch {
	case q.PartyID != "" && !kernel.ValidIdentifier(q.PartyID):
		return schema("/party_id")
	case q.Status != "" && !slices.Contains(ListStatuses, q.Status):
		return schema("/status")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ContactSummary is one contact of a list.
type ContactSummary struct {
	ContactID    string
	PartyID      string
	Name         string
	Emails       []string
	Status       string `enum:"draft,confirmed,inactive"`
	Revision     int64
	RowVersion   int64
	OwnerActorID string
	UpdatedAt    time.Time
}

// ContactPage is a page of a ContactQuery. Next is the After of the following page, empty on the last.
type ContactPage struct {
	Contacts []ContactSummary
	Next     string
}

// NameQuery asks what the parties and contacts with these IDs are called: what a page that shows such IDs needs to show
// names in their place, without reading each. 1 to kernel.MaxAsked IDs, each once.
type NameQuery struct {
	IDs []string
}

// Validate checks the closed contract.
func (q NameQuery) Validate() error { return kernel.CheckAsked(q.IDs, kernel.MaxAsked, "/id") }

// Names is the answer to a NameQuery, audited as name.list: the parties and the contacts among the asked IDs that the
// caller sees, as ListParties and ListContacts show them, each in the order of their IDs. Every ID is looked for in
// both. An ID that is in neither does not exist or is not shown to the caller: the answer does not say which.
type Names struct {
	Parties  []PartyName
	Contacts []ContactName
}

// PartyName is what a party is called. A draft may have no name yet.
type PartyName struct {
	PartyID string
	Name    string
	Status  string `enum:"draft,confirmed,inactive"`
}

// ContactName is what a contact is called, and the party it belongs to. A draft may have neither yet.
type ContactName struct {
	ContactID string
	PartyID   string
	Name      string
	Status    string `enum:"draft,confirmed,inactive"`
}

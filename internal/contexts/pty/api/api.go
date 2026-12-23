// Package api is the contract of the PTY bounded context (trading parties and their contacts) for
// transports, the AI layer and the contexts downstream of PTY. It exposes no PTY domain type.
package api

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

const (
	// Contract names the request and response shapes of PTY commands.
	Contract = "brant.pty/0.1.0"
	// Source identifies PTY as the producer of integration events.
	Source = "idp-brant.pty"

	EventPartyConfirmed   = "idp-brant.pty.party_confirmed.v1"
	EventPartyRevised     = "idp-brant.pty.party_revised.v1"
	EventPartyDeactivated = "idp-brant.pty.party_deactivated.v1"
	EventContactConfirmed = "idp-brant.pty.contact_confirmed.v1"
	EventContactRevised   = "idp-brant.pty.contact_revised.v1"

	CommandSaveParty       = "party.save_draft"
	CommandConfirmParty    = "party.confirm"
	CommandReviseParty     = "party.revise"
	CommandDeactivateParty = "party.deactivate"
	CommandSaveContact     = "contact.save_draft"
	CommandConfirmContact  = "contact.confirm"
	CommandReviseContact   = "contact.revise"

	RoleCustomer = "customer"
	RoleSupplier = "supplier"

	StatusDraft     = "draft"
	StatusConfirmed = "confirmed"
	StatusInactive  = "inactive"

	// MaxEvidence bounds the sources a confirmation cites.
	MaxEvidence = 200
	// MaxAddresses bounds the addresses of a party (Python party_profile.addresses).
	MaxAddresses = 20
	// MaxAddressCharacters bounds the text of one address.
	MaxAddressCharacters = 500
	// MaxContactEmails bounds the mail addresses of a contact.
	MaxContactEmails = 10
)

// Address roles: what an address of a party is for in trade (Python party_profile.addresses[].role,
// T03 A31). A role is declared with the address, never derived from trade terms. notify is the
// notify party of a bill of lading and a commercial invoice (S5R-D40, UL PTY-AddressRole): an order
// may bind it (TRD), FUL prints and checks it and screens its party (R44).
const (
	AddressBuyer     = "buyer"
	AddressSeller    = "seller"
	AddressPayer     = "payer"
	AddressPayee     = "payee"
	AddressConsignee = "consignee"
	AddressShipper   = "shipper"
	AddressBilling   = "billing"
	AddressNotify    = "notify"
)

var addressRoles = []string{AddressBuyer, AddressSeller, AddressPayer, AddressPayee, AddressConsignee, AddressShipper, AddressBilling,
	AddressNotify}

// AddressRoleKnown reports whether role is one of the address roles.
func AddressRoleKnown(role string) bool { return slices.Contains(addressRoles, role) }

// Address is an address of a party with its trade role (AddressRole). AddressID is unique within the
// party and names the address across the party's revisions.
//
// Country is the ISO 3166-1 alpha-2 code of the country the address is in (an officially assigned
// code, kernel.ValidCountryCode), stated by whoever saves the draft and confirmed with it; CNX's
// trade compliance check reads it through AddressRoleRef v1 (Context Map R77, S5 D-8). It is
// optional: empty is unknown, never derived from the address text. Addresses confirmed before
// countries existed have none, and their confirmed revisions never gain one; a country arrives with
// the next confirmed revision.
type Address struct {
	AddressID string
	Role      string
	Address   string
	Country   string
}

// SaveParty creates a draft party at ExpectedVersion 0 or replaces the whole draft at its current
// version. An omitted name clears it. Roles say what the party is to the company; one party may be
// both customer and supplier (Python master.kind=customer/supplier). Addresses are part of the
// draft (0 to MaxAddresses, unique AddressID); omitted addresses are none. A confirmation keeps them
// with the confirmed revision.
type SaveParty struct {
	IdempotencyKey  string
	PartyID         string
	ExpectedVersion int64
	Name            string
	Roles           []string
	Addresses       []Address
}

// ConfirmParty verifies a draft party against sources the confirming human may read. Only a human
// confirms (PTY-INV-001); the party then counts as current for downstream references.
type ConfirmParty struct {
	IdempotencyKey  string
	PartyID         string
	ExpectedVersion int64
	EvidenceIDs     []string
}

// ReviseParty reopens a confirmed party as a draft for a recorded reason. The confirmed revision
// stays as it was; until the next confirmation the party is not current.
type ReviseParty struct {
	IdempotencyKey  string
	PartyID         string
	ExpectedVersion int64
	Reason          string
}

// DeactivateParty stops a confirmed party for new business; its history stays readable.
type DeactivateParty struct {
	IdempotencyKey  string
	PartyID         string
	ExpectedVersion int64
	Reason          string
}

// SaveContact creates or replaces a draft contact of a customer party. Emails are the addresses the
// contact gave for trade mail, each once (tactical model PTY-AGG-Contact, ContactChannel; WBS S7-07):
// mail from one of them is filed to the customer, and documents are sent to them. They are confirmed
// with the contact. An address identifies nobody (Context Map MD-05).
type SaveContact struct {
	IdempotencyKey  string
	ContactID       string
	ExpectedVersion int64
	Name            string
	PartyID         string // the customer the contact belongs to
	Emails          []string
}

// ConfirmContact verifies a draft contact of a confirmed customer against readable sources.
type ConfirmContact struct {
	IdempotencyKey  string
	ContactID       string
	ExpectedVersion int64
	EvidenceIDs     []string
}

// ReviseContact reopens a confirmed contact as a draft for a recorded reason (PTY-INV-001, Python
// master.revise of a contact). The confirmed revision stays as it was; references that pinned the
// contact's row version become stale for new use.
type ReviseContact struct {
	IdempotencyKey  string
	ContactID       string
	ExpectedVersion int64
	Reason          string
}

// Validate checks the closed contract.
func (c SaveParty) Validate() error {
	if err := head(c.IdempotencyKey, c.PartyID, c.ExpectedVersion, 0); err != nil {
		return err
	}
	if c.Name != "" && !Text(c.Name, 200) {
		return schema("/args/name")
	}
	if len(c.Roles) < 1 || len(c.Roles) > 2 {
		return schema("/args/roles")
	}
	for i, r := range c.Roles {
		if (r != RoleCustomer && r != RoleSupplier) || slices.Index(c.Roles, r) != i {
			return schema("/args/roles")
		}
	}
	return addresses(c.Addresses)
}

// addresses checks the closed address list; a repeated AddressID is a known value used twice
// (Python validate: INVALID_KNOWN_VALUE).
func addresses(list []Address) error {
	if len(list) > MaxAddresses {
		return schema("/args/addresses")
	}
	for i, a := range list {
		path := "/args/addresses/" + strconv.Itoa(i)
		switch {
		case !kernel.ValidIdentifier(a.AddressID):
			return schema(path + "/address_id")
		case !AddressRoleKnown(a.Role):
			return schema(path + "/role")
		case !NonBlank(a.Address, MaxAddressCharacters):
			return schema(path + "/address")
		case a.Country != "" && !kernel.ValidCountryCode(a.Country):
			return schema(path + "/country")
		}
		if slices.IndexFunc(list, func(b Address) bool { return b.AddressID == a.AddressID }) != i {
			return kernel.Reject(kernel.CodeInvalidKnownValue, path+"/address_id", "Address IDs are unique within a party")
		}
	}
	return nil
}

func (c ConfirmParty) Validate() error {
	if err := head(c.IdempotencyKey, c.PartyID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	return evidence(c.EvidenceIDs)
}

func (c ReviseParty) Validate() error {
	if err := head(c.IdempotencyKey, c.PartyID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if !Text(c.Reason, 1000) {
		return schema("/args/reason")
	}
	return nil
}

func (c DeactivateParty) Validate() error {
	if err := head(c.IdempotencyKey, c.PartyID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if !Text(c.Reason, 1000) {
		return schema("/args/reason")
	}
	return nil
}

func (c SaveContact) Validate() error {
	if err := head(c.IdempotencyKey, c.ContactID, c.ExpectedVersion, 0); err != nil {
		return err
	}
	if c.Name != "" && !Text(c.Name, 200) {
		return schema("/args/name")
	}
	if c.PartyID != "" && !kernel.ValidIdentifier(c.PartyID) {
		return schema("/args/party_id")
	}
	if len(c.Emails) > MaxContactEmails {
		return schema("/args/emails")
	}
	for i, e := range c.Emails {
		path := "/args/emails/" + strconv.Itoa(i)
		if !kernel.ValidMailAddress(e) {
			return kernel.Reject(kernel.CodeInvalidKnownValue, path, "Write one address such as name@example.com")
		}
		if slices.IndexFunc(c.Emails, func(o string) bool { return strings.EqualFold(o, e) }) != i {
			return kernel.Reject(kernel.CodeInvalidKnownValue, path, "The address is listed twice")
		}
	}
	return nil
}

func (c ConfirmContact) Validate() error {
	if err := head(c.IdempotencyKey, c.ContactID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	return evidence(c.EvidenceIDs)
}

func (c ReviseContact) Validate() error {
	if err := head(c.IdempotencyKey, c.ContactID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if !Text(c.Reason, 1000) {
		return schema("/args/reason")
	}
	return nil
}

// Auditor records a request an inbound adapter refused before it became a command, such as a body
// that is not valid JSON, in the context's audit trail. The principal in ctx is the requester.
type Auditor interface {
	AuditRejected(ctx context.Context, command, objectID, code string) error
}

// Receipt is the closed success answer of a command.
type Receipt struct {
	ActionID   string
	ObjectID   string
	RowVersion int64
	Status     string
	Replayed   bool
}

// Commands is PTY's command entry point. Errors are *kernel.Rejection for refusals.
type Commands interface {
	SaveParty(ctx context.Context, cmd SaveParty) (Receipt, error)
	ConfirmParty(ctx context.Context, cmd ConfirmParty) (Receipt, error)
	ReviseParty(ctx context.Context, cmd ReviseParty) (Receipt, error)
	DeactivateParty(ctx context.Context, cmd DeactivateParty) (Receipt, error)
	SaveContact(ctx context.Context, cmd SaveContact) (Receipt, error)
	ConfirmContact(ctx context.Context, cmd ConfirmContact) (Receipt, error)
	ReviseContact(ctx context.Context, cmd ReviseContact) (Receipt, error)
}

// Command is one of PTY's commands.
type Command interface{ ptyCommand() }

func (SaveParty) ptyCommand()             {}
func (ConfirmParty) ptyCommand()          {}
func (ReviseParty) ptyCommand()           {}
func (DeactivateParty) ptyCommand()       {}
func (SaveContact) ptyCommand()           {}
func (ConfirmContact) ptyCommand()        {}
func (ReviseContact) ptyCommand()         {}
func (VerifyServiceRole) ptyCommand()     {}
func (SaveTradingProfile) ptyCommand()    {}
func (PublishTradingProfile) ptyCommand() {}
func (RecordScreening) ptyCommand()       {}
func (DecideScreening) ptyCommand()       {}
func (BlockParty) ptyCommand()            {}

// Reconciliation is what became of a command whose answer the caller lost.
type Reconciliation struct {
	State    kernel.ReconcileState
	ActionID string
	ObjectID string
	Receipt  *Receipt
}

// Reconciler recovers from an unknown outcome without executing anything (contract 06, 动作对账).
// The command is the one that was sent, idempotency key included. Reconciling needs pty.read, not
// the command's own permission, and a party or contact outside the caller's data scope is NOT_FOUND.
type Reconciler interface {
	Reconcile(ctx context.Context, cmd Command) (Reconciliation, error)
}

// PartyRef is PartyRef v1: a party at a row version, with the status and roles it had then.
// Revision is its latest confirmed revision (0: never confirmed), the revision an AddressRoleRef
// names while the party is confirmed.
type PartyRef struct {
	PartyID    string
	RowVersion int64
	Status     string
	Roles      []string
	Revision   int64
}

// ContactRef is a contact at a row version and the party it belongs to.
type ContactRef struct {
	ContactID  string
	PartyID    string
	RowVersion int64
	Status     string
	Emails     []string
}

// Resolve asks for the current state of parties and contacts.
type Resolve struct {
	PartyIDs   []string
	ContactIDs []string
}

// Resolved holds the parties and contacts that exist and that the caller sees; others are absent.
type Resolved struct {
	Parties  map[string]PartyRef
	Contacts map[string]ContactRef
}

// PartyRevision is a confirmed revision of a party with its addresses, kept unchanged after the
// party is revised.
type PartyRevision struct {
	Revision    int64
	Name        string
	Roles       []string
	Addresses   []Address
	EvidenceIDs []string
	ConfirmedBy kernel.ActorRef
}

// PartyView is a party with its current addresses, its confirmed revisions and every verified
// revision of its service roles.
type PartyView struct {
	PartyID      string
	Status       string
	RowVersion   int64
	Revision     int64 // latest confirmed revision; 0: never confirmed
	Name         string
	Roles        []string
	Addresses    []Address
	Revisions    []PartyRevision
	ServiceRoles []ServiceRoleView
}

// ContactView is a contact.
type ContactView struct {
	ContactID   string
	PartyID     string
	Status      string
	RowVersion  int64
	Name        string
	Emails      []string
	EvidenceIDs []string // of the last confirmation
}

// FindCustomers asks for customers by ID and by the mail addresses of their contacts.
type FindCustomers struct {
	PartyIDs []string
	Emails   []string
}

// CustomerMatch is a confirmed customer FindCustomers found, with its owner. ContactID and Email name
// the confirmed contact and the address it was found by; both are empty for a customer found by ID.
type CustomerMatch struct {
	PartyID      string
	ContactID    string
	Email        string
	OwnerActorID string
	OwnerTeamID  string
}

// Queries is PTY's read side.
type Queries interface {
	GetParty(ctx context.Context, partyID string) (PartyView, error)
	GetContact(ctx context.Context, contactID string) (ContactView, error)
	// ListParties and ListContacts return a page of what the caller sees, most recently changed
	// first, audited as party.list and contact.list (pty.read); lists.go.
	ListParties(ctx context.Context, q PartyQuery) (PartyPage, error)
	ListContacts(ctx context.Context, q ContactQuery) (ContactPage, error)
	// ListNames returns what the asked parties and contacts the caller sees are called, audited as
	// name.list (pty.read).
	ListNames(ctx context.Context, q NameQuery) (Names, error)
	// ResolveParties answers reference lookups of downstream contexts. It needs no permission
	// beyond an active grant; records outside the caller's data scope are absent (Python
	// _master_ref). Ask before opening your own transaction.
	ResolveParties(ctx context.Context, q Resolve) (Resolved, error)
	// FindCustomers returns the confirmed customers q names that the caller sees: those with an ID of
	// q, and those with a confirmed contact that holds one of its addresses, whatever their case. EVD
	// asks it to file a message (Context Map R94). Like ResolveParties it needs no permission beyond an
	// active grant; ask before opening your own transaction.
	FindCustomers(ctx context.Context, q FindCustomers) ([]CustomerMatch, error)
	Audit(ctx context.Context) ([]kernel.AuditEntry, error)
	// AuditPage returns a page of that trail, most recently recorded first.
	AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error)
}

func head(key, id string, expected, minVersion int64) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(id):
		return schema("/args/id")
	case expected < minVersion || expected > 2147483647:
		return schema("/args/expected_version")
	}
	return nil
}

func evidence(ids []string) error {
	if len(ids) < 1 || len(ids) > MaxEvidence {
		return schema("/args/evidence_ids")
	}
	for i, id := range ids {
		if !kernel.ValidIdentifier(id) || slices.Index(ids, id) != i {
			return schema("/args/evidence_ids")
		}
	}
	return nil
}

func schema(path string) error { return kernel.Reject(kernel.CodeSchemaInvalid, path, "") }

// Text reports whether s is valid UTF-8 of 1 to max characters.
func Text(s string, max int) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= max && utf8.ValidString(s)
}

// NonBlank reports whether s is Text with at least one character that is not white space (Python
// pattern \S).
func NonBlank(s string, max int) bool {
	return Text(s, max) && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsSpace(r) }) >= 0
}

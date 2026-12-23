package api

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Standard mail over IMAP and SMTP (WBS S7-07; EVD-AGG-MailMessage, EVD-AGG-OutgoingMail; Context
// Map R65, R94–R96). The mail worker (brant-worker -mail, mailworker.go) archives what arrives in a
// company's mailbox: the message byte for byte, its text as an email_text source, its attachments
// as business files, and what is refused with the reason. A message whose sender is the contact of
// exactly one customer is filed to that customer, and to the document of ours it answers or names;
// a person files the others. A person prepares a mail about a quotation, an order or a shipment's
// document set and releases it; the worker sends what was released, once.
//
//	mail.file {message_id, expected_version, customer_id?, object?, object_number?, reason?}
//	    files a message as exactly this, whatever it was filed as: a member that is left out is not
//	    filed. object is {type, id, revision?} with type quote (revision required there and nowhere
//	    else), order or shipment_document_set; object_number, in its place, is the number of any
//	    document of the company.
//	mail.dismiss {message_id, expected_version, reason}
//	mail.prepare {mail_id, account_ref?, to[], cc[]?, subject, body, attachments[{file_id}]?, object {type, id, revision?}}
//	    account_ref only when more than one account of the company sends mail. A formal document may
//	    be attached only to a mail about it, and only while it is in force; who sees the object
//	    may attach its documents, whoever owns their files.
//	mail.send {mail_id, expected_version}
//	    releases the prepared content for one sending. The release records its SHA-256.
//	mail.reconcile {mail_id, expected_version, outcome, evidence}
//	    outcome delivered (the server took the mail) or not_delivered, for a mail in state unknown.
//	mail.cancel {mail_id, expected_version, reason}
//
// All six are human only. Refusals: EXTERNAL_CHANNEL_NOT_CONFIGURED (no account sends mail),
// DOCUMENT_NOT_IN_FORCE, EXTERNAL_RESULT_UNKNOWN (reconcile the mail first), INVALID_STATE, and
// REFERENCE_INVALID for a document of another object and a number that is not the company's.
const (
	CommandFileMail      = "mail.file"
	CommandDismissMail   = "mail.dismiss"
	CommandPrepareMail   = "mail.prepare"
	CommandSendMail      = "mail.send"
	CommandReconcileMail = "mail.reconcile"
	CommandCancelMail    = "mail.cancel"

	// EventMailReceived is published when a message is archived, EventMailFiled when a person files or
	// dismisses one, EventMailSent when a mail is known to be sent, and EventMailReturned when a
	// delivery report says that a mail did not reach a recipient. None of them holds an address, a
	// subject or a text.
	EventMailReceived = "idp-brant.evd.mail_received.v1"
	EventMailFiled    = "idp-brant.evd.mail_filed.v1"
	EventMailSent     = "idp-brant.evd.mail_sent.v1"
	EventMailReturned = "idp-brant.evd.mail_returned.v1"

	// CodeExternalChannelNotConfigured: no mail account of the company sends mail.
	CodeExternalChannelNotConfigured = "EXTERNAL_CHANNEL_NOT_CONFIGURED"
	// CodeExternalResultUnknown: whether the mail was sent is not known; mail.reconcile comes first.
	CodeExternalResultUnknown = "EXTERNAL_RESULT_UNKNOWN"
	// CodeDocumentNotInForce: an attached formal document was replaced, withdrawn, paused or has
	// expired; the reason carries what its context says of it.
	CodeDocumentNotInForce = "DOCUMENT_NOT_IN_FORCE"

	// The objects a mail can be about.
	MailQuote               = "quote"
	MailOrder               = "order"
	MailShipmentDocumentSet = "shipment_document_set"

	// The states of a received message.
	MailUnfiled   = "unfiled"
	MailFiled     = "filed"
	MailDismissed = "dismissed"

	// The states of an outgoing mail.
	MailPrepared  = "prepared"  // its content stands; nothing leaves before a person releases it
	MailReleased  = "released"  // the worker sends it next
	MailSending   = "sending"   // it may be leaving now
	MailSent      = "sent"      // the company's mail server took it; not that a recipient has it
	MailRefused   = "refused"   // the server refused it for good
	MailNotSent   = "not_sent"  // nothing left
	MailUnknown   = "unknown"   // whether it left is not known
	MailCancelled = "cancelled" // it is never sent

	// The outcomes of mail.reconcile.
	MailDelivered    = "delivered"
	MailNotDelivered = "not_delivered"

	// Bounds of a mail a person prepares.
	MaxMailRecipients  = 20 // to and cc together
	MaxMailSubject     = 200
	MaxMailAttachments = 10
	// MaxMailBytes bounds the attached files together: with their Base64 below what common servers take.
	MaxMailBytes = 15 << 20
)

// The states of messages and mails, for the filters of their lists.
var (
	MailMessageStatuses  = []string{MailUnfiled, MailFiled, MailDismissed}
	OutgoingMailStatuses = []string{MailPrepared, MailReleased, MailSending, MailSent, MailRefused, MailNotSent, MailUnknown, MailCancelled}
	mailObjectTypes      = []string{MailQuote, MailOrder, MailShipmentDocumentSet}
)

var (
	documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)
	documentType   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
)

// MailObject is what a message is about. Type is quote, order, shipment_document_set or another
// document type of POL's register; Revision is a quotation's, 0 for others. Number is the document
// number it was filed by.
type MailObject struct {
	Type     string
	ID       string
	Revision int64
	Number   string
}

// FileMail files a message.
type FileMail struct {
	IdempotencyKey  string
	MessageID       string
	ExpectedVersion int64
	CustomerID      string
	Object          *MailObjectRef
	ObjectNumber    string
	Reason          string
}

// Validate checks the closed contract.
func (c FileMail) Validate() error {
	if err := mailHead(c.IdempotencyKey, "/args/message_id", c.MessageID, c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case c.CustomerID != "" && !kernel.ValidIdentifier(c.CustomerID):
		return schema("/args/customer_id")
	case c.CustomerID == "" && c.Object == nil && c.ObjectNumber == "":
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args", "A message is filed to a customer, an object, or both; dismiss it when it is about neither")
	case c.ObjectNumber != "" && c.Object != nil:
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args/object_number", "Name the object or its number, not both")
	case c.ObjectNumber != "" && !documentNumber.MatchString(c.ObjectNumber):
		return schema("/args/object_number")
	case c.Reason != "" && !statement(c.Reason, maxReason, ""):
		return schema("/args/reason")
	case c.Object != nil:
		return c.Object.validate(c.Object.Type == MailQuote)
	}
	return nil
}

// DismissMail records that a message is about no customer and no object.
type DismissMail struct {
	IdempotencyKey  string
	MessageID       string
	ExpectedVersion int64
	Reason          string
}

// Validate checks the closed contract.
func (c DismissMail) Validate() error {
	if err := mailHead(c.IdempotencyKey, "/args/message_id", c.MessageID, c.ExpectedVersion); err != nil {
		return err
	}
	if !statement(c.Reason, maxReason, "") {
		return schema("/args/reason")
	}
	return nil
}

// MailObjectRef is what a mail is about: a quotation or an order at a revision, or a shipment's
// document set, which has none.
type MailObjectRef struct {
	Type     string `enum:"quote,order,shipment_document_set"`
	ID       string
	Revision int64
}

func (o MailObjectRef) validate(revision bool) error {
	switch {
	case !slices.Contains(mailObjectTypes, o.Type):
		return schema("/args/object/type")
	case !kernel.ValidIdentifier(o.ID):
		return schema("/args/object/id")
	case revision && (o.Revision < 1 || o.Revision > maxVersion), !revision && o.Revision != 0:
		return schema("/args/object/revision")
	}
	return nil
}

// MailAttachment names a business file a mail carries.
type MailAttachment struct{ FileID string }

// PrepareMail prepares a mail. Its content never changes afterwards: to change it, cancel it and
// prepare another.
type PrepareMail struct {
	IdempotencyKey string
	MailID         string
	AccountRef     string
	To             []string
	Cc             []string
	Subject        string
	Body           string
	Attachments    []MailAttachment
	Object         MailObjectRef
}

// Validate checks the closed contract.
func (c PrepareMail) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.MailID):
		return schema("/args/mail_id")
	case c.AccountRef != "" && !kernel.ValidIdentifier(c.AccountRef):
		return schema("/args/account_ref")
	case len(c.To) == 0:
		return schema("/args/to")
	case len(c.To)+len(c.Cc) > MaxMailRecipients:
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args/to", "At most "+strconv.Itoa(MaxMailRecipients)+" recipients, cc included")
	}
	seen := map[string]bool{}
	for i, a := range slices.Concat(c.To, c.Cc) {
		member := "/args/to/" + strconv.Itoa(i)
		if i >= len(c.To) {
			member = "/args/cc/" + strconv.Itoa(i-len(c.To))
		}
		if !kernel.ValidMailAddress(a) {
			return kernel.Reject(kernel.CodeInvalidKnownValue, member, "Write one address such as name@example.com")
		}
		if a = strings.ToLower(a); seen[a] {
			return kernel.Reject(kernel.CodeInvalidKnownValue, member, "The address is listed twice")
		}
		seen[a] = true
	}
	switch {
	case !statement(c.Subject, MaxMailSubject, ""):
		return schema("/args/subject")
	case !statement(c.Body, MaxContentCharacters, "\n\r\t"):
		return schema("/args/body")
	case len(c.Attachments) > MaxMailAttachments:
		return schema("/args/attachments")
	}
	for i, a := range c.Attachments {
		if !kernel.ValidIdentifier(a.FileID) || slices.Index(c.Attachments, a) != i {
			return schema("/args/attachments/" + strconv.Itoa(i) + "/file_id")
		}
	}
	return c.Object.validate(c.Object.Type != MailShipmentDocumentSet)
}

// SendMail releases a mail for one sending.
type SendMail struct {
	IdempotencyKey  string
	MailID          string
	ExpectedVersion int64
}

// Validate checks the closed contract.
func (c SendMail) Validate() error {
	return mailHead(c.IdempotencyKey, "/args/mail_id", c.MailID, c.ExpectedVersion)
}

// ReconcileMail states what became of a mail whose result is not known.
type ReconcileMail struct {
	IdempotencyKey  string
	MailID          string
	ExpectedVersion int64
	Outcome         string `enum:"delivered,not_delivered"`
	Evidence        string
}

// Validate checks the closed contract.
func (c ReconcileMail) Validate() error {
	if err := mailHead(c.IdempotencyKey, "/args/mail_id", c.MailID, c.ExpectedVersion); err != nil {
		return err
	}
	switch {
	case c.Outcome != MailDelivered && c.Outcome != MailNotDelivered:
		return schema("/args/outcome")
	case !statement(c.Evidence, maxReason, ""):
		return schema("/args/evidence")
	}
	return nil
}

// CancelMail cancels a mail that was not sent.
type CancelMail struct {
	IdempotencyKey  string
	MailID          string
	ExpectedVersion int64
	Reason          string
}

// Validate checks the closed contract.
func (c CancelMail) Validate() error {
	if err := mailHead(c.IdempotencyKey, "/args/mail_id", c.MailID, c.ExpectedVersion); err != nil {
		return err
	}
	if !statement(c.Reason, maxReason, "") {
		return schema("/args/reason")
	}
	return nil
}

func (FileMail) evdCommand()      {}
func (DismissMail) evdCommand()   {}
func (PrepareMail) evdCommand()   {}
func (SendMail) evdCommand()      {}
func (ReconcileMail) evdCommand() {}
func (CancelMail) evdCommand()    {}

const (
	maxReason  = 1000
	maxVersion = 2147483647
)

func mailHead(key, member, id string, expected int64) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(id):
		return schema(member)
	case expected < 1 || expected > maxVersion:
		return schema("/args/expected_version")
	}
	return nil
}

// statement reports whether s is 1 to max characters of text a person wrote: more than space, and
// no control character other than those of allowed.
func statement(s string, max int, allowed string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && strings.TrimSpace(s) != "" &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune(allowed, r) })
}

// MailCommands are the commands of a person who reads and sends the company's mail.
type MailCommands interface {
	FileMail(ctx context.Context, cmd FileMail) (Receipt, error)
	DismissMail(ctx context.Context, cmd DismissMail) (Receipt, error)
	PrepareMail(ctx context.Context, cmd PrepareMail) (Receipt, error)
	SendMail(ctx context.Context, cmd SendMail) (Receipt, error)
	ReconcileMail(ctx context.Context, cmd ReconcileMail) (Receipt, error)
	CancelMail(ctx context.Context, cmd CancelMail) (Receipt, error)
}

// MailAddress is an address a message states, with the name it was written with.
type MailAddress struct {
	Name    string
	Address string
}

// MailMessageQuery asks for a page of received messages. Status is unfiled, filed or dismissed.
// CustomerID keeps those filed to a customer; ObjectType and ObjectID, which go together, those filed
// to an object; Sender those one of whose stated authors has this address, whatever its case; From
// and Until bound the time the server received them, From included and Until not (UTC timestamps).
// Search keeps those whose subject or sender contains the text. After is the Next of the previous
// page, empty for the first; Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type MailMessageQuery struct {
	Status     string
	CustomerID string
	ObjectType string
	ObjectID   string
	Sender     string
	From       string
	Until      string
	Search     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q MailMessageQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(MailMessageStatuses, q.Status):
		return schema("/status")
	case q.CustomerID != "" && !kernel.ValidIdentifier(q.CustomerID):
		return schema("/customer_id")
	case q.ObjectType != "" && !documentType.MatchString(q.ObjectType), q.ObjectType == "" && q.ObjectID != "":
		return schema("/object_type")
	case q.ObjectID != "" && !kernel.ValidIdentifier(q.ObjectID), q.ObjectID == "" && q.ObjectType != "":
		return schema("/object_id")
	case q.Sender != "" && !kernel.ValidMailAddress(q.Sender):
		return schema("/sender")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	from, ferr := instant(q.From)
	until, uerr := instant(q.Until)
	switch {
	case ferr != nil:
		return schema("/from")
	case uerr != nil || from != nil && until != nil && !from.Before(*until):
		return schema("/until")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q MailMessageQuery) Period() (from, until *time.Time) {
	from, _ = instant(q.From)
	until, _ = instant(q.Until)
	return from, until
}

func instant(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := kernel.ParseTimestamp(s)
	if err != nil {
		return nil, err
	}
	at := kernel.Instant(t)
	return &at, nil
}

// MailMessageSummary is one received message of a list. Sender is the first author it states, StatedAt
// the date it states (empty when none can be read) and ReceivedAt when the server received it, the
// order of the list. Archived and Refused count its parts: the sources and files it became, and what
// was refused. Report says it is a delivery report about AnswersMailID, a mail of ours; otherwise
// AnswersMailID is the mail it answers.
type MailMessageSummary struct {
	MessageID     string
	AccountRef    string
	Status        string `enum:"unfiled,filed,dismissed"`
	CustomerID    string
	Object        *MailObject
	Sender        MailAddress
	Subject       string
	StatedAt      time.Time
	ReceivedAt    time.Time
	Archived      int
	Refused       int
	Report        bool
	AnswersMailID string
	RowVersion    int64
	OwnerActorID  string
}

// MailMessagePage is a page of a MailMessageQuery. Next is the After of the following page, empty on
// the last.
type MailMessagePage struct {
	Messages []MailMessageSummary
	Next     string
}

// MailPart is a part of a message and what became of it. Kind is body (its text), attachment, or
// message for what holds for the message itself. Outcome archived names the source or the file;
// refused says why: type, size, encrypted, empty, parts, charset, encoding, malformed, or conflict
// (another message with the same Message-ID and another text is archived). A refused part is in the
// raw message.
type MailPart struct {
	Kind         string `enum:"message,body,attachment"`
	Path         string
	Name         string
	DeclaredType string
	Type         string
	SizeBytes    int64
	Outcome      string `enum:"archived,refused"`
	Reason       string `enum:"type,size,encrypted,empty,parts,charset,encoding,malformed,conflict"`
	Detail       string
	SourceID     string
	FileID       string
}

// MailFiling is one filing of a message. Basis is sender (the address of one customer's contact),
// report (a delivery report about a mail of ours) or person; it is empty for a message that arrived
// unfiled.
type MailFiling struct {
	Version        int64
	Status         string `enum:"unfiled,filed,dismissed"`
	Basis          string `enum:"sender,report,person"`
	CustomerID     string
	ContactID      string
	Object         *MailObject
	Reason         string
	FiledBy        kernel.ActorRef
	FiledAt        time.Time
	AuthorityEpoch int64
}

// MailAuthentication is what the message's topmost Authentication-Results header says: the server
// said to have checked it, and its results for SPF, DKIM and DMARC. Nobody here checked them, and a
// sender can write such a header too.
type MailAuthentication struct {
	StatedBy string
	SPF      string
	DKIM     string
	DMARC    string
}

// MailReport is what a delivery report says of one recipient of a mail of ours. Action is failed,
// delayed, delivered, relayed or expanded; MessageID is the received message it stands in.
type MailReport struct {
	MessageID  string
	MailID     string
	Recipient  string
	Action     string `enum:"failed,delayed,delivered,relayed,expanded"`
	StatusCode string
	Detail     string
	ReportedAt time.Time
}

// MailContact is a customer with the contact who has a message's sender's address.
type MailContact struct {
	CustomerID string
	ContactID  string
}

// MailSuggestion is what an unfiled message could be filed to, as its reader sees it now: the
// customers whose contacts have the sender's address, and the documents it answers or names.
type MailSuggestion struct {
	Customers []MailContact
	Objects   []MailObject
}

// MailMessageView is a received message. HeaderID, InReplyTo, References, From, To, Cc, Subject and
// StatedAt are what it says of itself. Text is its text as archived (the source of its body part),
// empty when it has none or it was refused; FromHTML says it was written as HTML only, and TextNote
// what of it could not be decoded. RawSHA256 is the hash of the message as the server gave it, empty
// for a message too large to keep: of that one only the header was read. Filings are in order, the
// last one the current. Suggestion is given while the message is unfiled.
type MailMessageView struct {
	MailMessageSummary
	HeaderID       string
	InReplyTo      []string
	References     []string
	From           []MailAddress
	To             []MailAddress
	Cc             []MailAddress
	Text           string
	FromHTML       bool
	TextNote       string
	Authentication *MailAuthentication
	SizeBytes      int64
	ContentSHA256  string
	RawSHA256      string
	Parts          []MailPart
	Reports        []MailReport
	Filings        []MailFiling
	Suggestion     *MailSuggestion
	ArchivedAt     time.Time
}

// RawMail is a received message as the server gave it, byte for byte (message/rfc822).
type RawMail struct {
	MessageID string
	SHA256    string
	Content   []byte
}

// OutgoingMailQuery asks for a page of outgoing mail. ObjectType and ObjectID go together; Recipient
// is an address of to or cc, whatever its case; Search keeps those whose subject contains the text.
type OutgoingMailQuery struct {
	Status     string
	ObjectType string
	ObjectID   string
	Recipient  string
	Search     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q OutgoingMailQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(OutgoingMailStatuses, q.Status):
		return schema("/status")
	case q.ObjectType != "" && !slices.Contains(mailObjectTypes, q.ObjectType), q.ObjectType == "" && q.ObjectID != "":
		return schema("/object_type")
	case q.ObjectID != "" && !kernel.ValidIdentifier(q.ObjectID), q.ObjectID == "" && q.ObjectType != "":
		return schema("/object_id")
	case q.Recipient != "" && !kernel.ValidMailAddress(q.Recipient):
		return schema("/recipient")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// OutgoingMailSummary is one mail of a list. SentAt is when the server took it (for a mail a person
// reconciled, when it was sent), ReturnedAt when a delivery report first said that it did not reach a
// recipient; both are empty otherwise. UpdatedAt is the order of the list.
type OutgoingMailSummary struct {
	MailID       string
	AccountRef   string
	Status       string `enum:"prepared,released,sending,sent,refused,not_sent,unknown,cancelled"`
	Object       MailObjectRef
	To           []string
	Cc           []string
	Subject      string
	SentAt       time.Time
	ReturnedAt   time.Time
	RowVersion   int64
	OwnerActorID string
	PreparedAt   time.Time
	UpdatedAt    time.Time
}

// OutgoingMailPage is a page of an OutgoingMailQuery.
type OutgoingMailPage struct {
	Mails []OutgoingMailSummary
	Next  string
}

// OutgoingAttachment is a file a mail carries.
type OutgoingAttachment struct {
	FileID    string
	FileName  string
	MimeType  string `enum:"text/plain,text/csv,application/xml,application/pdf,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"`
	SHA256    string
	SizeBytes int64
}

// MailCopy is the copy of a mail found in the account's mailbox of sent mail.
type MailCopy struct {
	Mailbox string
	UID     int64
	FoundAt time.Time
}

// MailReconciliation is what a person found out about an unknown result.
type MailReconciliation struct {
	Outcome        string `enum:"delivered,not_delivered"`
	Evidence       string
	By             kernel.ActorRef
	At             time.Time
	AuthorityEpoch int64
}

// MailAttempt is one release of a mail and what became of the sending: who released which content,
// when it began, its outcome (sent, refused, not_sent or unknown; empty until it is settled) and what
// the server said: the stage that decided it (check, connect, tls, auth, sender, recipient, data or
// end), its reply code (0 without a reply), its status code and text, and the recipient it refused.
type MailAttempt struct {
	Attempt        int
	OperationID    string
	ContentSHA256  string
	ReleasedBy     kernel.ActorRef
	ReleasedAt     time.Time
	AuthorityEpoch int64
	StartedAt      time.Time
	Outcome        string `enum:"sent,refused,not_sent,unknown"`
	SettledAt      time.Time
	Stage          string `enum:"check,connect,tls,auth,sender,recipient,data,end"`
	ReplyCode      int
	StatusCode     string
	Detail         string
	Recipient      string
	Copy           *MailCopy
	Reconciliation *MailReconciliation
}

// MailCancellation is who cancelled a mail, and why.
type MailCancellation struct {
	By             kernel.ActorRef
	At             time.Time
	Reason         string
	AuthorityEpoch int64
}

// OutgoingMailView is a mail with its attempts, oldest first, and what delivery reports say of it.
// ContentSHA256 is the hash of its content, HeaderID its Message-ID.
type OutgoingMailView struct {
	OutgoingMailSummary
	From           string
	Body           string
	Attachments    []OutgoingAttachment
	ContentSHA256  string
	HeaderID       string
	PreparedBy     kernel.ActorRef
	AuthorityEpoch int64
	Attempts       []MailAttempt
	Reports        []MailReport
	Cancellation   *MailCancellation
}

// MailAccount is a mailbox of the company the mail worker opened.
type MailAccount struct {
	AccountRef string
	Address    string
	Receives   bool
	Sends      bool
	OpenedAt   time.Time
}

// MailAccounts are the company's mail accounts; none until a mail worker ran for the company.
type MailAccounts struct{ Accounts []MailAccount }

// MailDocument is a formal document of an object as a mail about it can carry it: the file, what it
// holds, and whether it is in force now. Reason says why it is not.
type MailDocument struct {
	FileID    string
	Kind      string `enum:"quote,sales_contract,proforma_invoice,commercial_invoice,packing_list"`
	Number    string
	Version   int64  // a shipment document's
	Language  string `enum:"en,zh-CN"`
	FileName  string
	MimeType  string `enum:"text/plain,application/pdf,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"`
	SizeBytes int64
	InForce   bool
	Reason    string
}

// MailDocuments are the formal documents of Object.
type MailDocuments struct {
	Object    MailObjectRef
	Documents []MailDocument
}

// MailQueries are the audited reads of the company's mail (evd.read), each limited to what the caller
// sees: a message belongs to the owner of the customer it is filed to, or to the person who filed it
// without one, and to the mail worker's team until then; a mail belongs to the person who prepared it.
type MailQueries interface {
	// ListMailMessages is audited as mail_message.list, GetMailMessage as mail_message.get and
	// GetRawMail as mail_message.raw; NOT_FOUND for a message the caller does not see, and for the raw
	// message of one that was too large to keep.
	ListMailMessages(ctx context.Context, q MailMessageQuery) (MailMessagePage, error)
	GetMailMessage(ctx context.Context, messageID string) (MailMessageView, error)
	GetRawMail(ctx context.Context, messageID string) (RawMail, error)
	// ListOutgoingMails is audited as outgoing_mail.list and GetOutgoingMail as outgoing_mail.get.
	ListOutgoingMails(ctx context.Context, q OutgoingMailQuery) (OutgoingMailPage, error)
	GetOutgoingMail(ctx context.Context, mailID string) (OutgoingMailView, error)
	// ListMailAccounts is audited as mail_account.list.
	ListMailAccounts(ctx context.Context) (MailAccounts, error)
	// ListMailDocuments returns the formal documents of an object the caller sees, audited as
	// mail_document.list: the quotation of a revision, the sales contract and proforma invoice of an
	// order's revision, or the last issued commercial invoice and packing list of a document set.
	ListMailDocuments(ctx context.Context, object MailObjectRef) (MailDocuments, error)
}

// Validate checks the object of a query.
func (o MailObjectRef) Validate() error {
	if err := o.validate(o.Type != MailShipmentDocumentSet); err != nil {
		rej, _ := kernel.AsRejection(err)
		return schema("/object_" + strings.TrimPrefix(rej.Fields[0].Path, "/args/object/"))
	}
	return nil
}

// QuoteMail is what the mail channel says of a formal quotation (Context Map R16 EVD→TRD): whether
// the company sends mail, and the mails that carry the quotation's formal document, latest first,
// without an address.
type QuoteMail struct {
	Configured bool
	Mails      []DocumentMail
}

// DocumentMail is a mail that carries a document, prepared and cancelled ones left out.
type DocumentMail struct {
	MailID     string
	Status     string
	SentAt     time.Time
	ReturnedAt time.Time
}

// MailChannel answers TRD's dispatch queries.
type MailChannel interface {
	// QuoteMail needs no permission beyond an active grant: its caller has decided that the reader sees
	// the quotation. Ask before opening your own transaction.
	QuoteMail(ctx context.Context, quoteID string, businessRevision int64) (QuoteMail, error)
}

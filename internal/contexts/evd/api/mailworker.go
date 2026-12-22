package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// What the mail worker asks of EVD (WBS S7-07): brant-worker -mail reads one mailbox of one company
// over IMAP and sends what people released over SMTP (internal/transport/mailworker). It runs as a
// system actor (brant-admin mail) and no route leads here: every member needs one of the system
// commands below, which no person and no AI actor can hold.
//
// EVD keeps no server, user name or password: it knows an account by a label of the company's.
const (
	CommandOpenMailAccount = "mail_account.open"
	CommandReceiveMail     = "mail.receive"
	CommandBeginSending    = "mail.begin_sending"
	CommandSettleSending   = "mail.settle_sending"
	CommandRecordMailCopy  = "mail.record_copy"

	// MaxStoredMailBytes bounds a message kept as it came: with the Base64 of its attachments more
	// than common servers accept. Of a larger one only what its header says is archived.
	MaxStoredMailBytes = 25 << 20
	// SendingTimeout bounds one sending from its start to the server's last answer. A mail that is
	// still being sent after StaleSending was left by a worker that stopped: its result is unknown.
	SendingTimeout = 5 * time.Minute
	StaleSending   = 15 * time.Minute
	// CopySearch is how long after an unknown result a copy is looked for in the mailbox of sent mail.
	CopySearch = 24 * time.Hour
)

// MailWorkerPermissions are what the mail worker's system actor needs, and all it needs: its own
// commands, EVD's read for their stored results, and the reads of TRD and FUL that say whether an
// attached document is in force.
var MailWorkerPermissions = []string{CommandOpenMailAccount, CommandReceiveMail, CommandBeginSending, CommandSettleSending, CommandRecordMailCopy,
	"evd.read", "trd.read", "ful.read"}

// OpenMailAccount says which mailbox the worker serves under AccountRef and what it does with it:
// from then on the company's mail channel exists. The address of an account never changes
// (BUSINESS_KEY_CONFLICT): another mailbox is another account.
type OpenMailAccount struct {
	AccountRef string
	Address    string
	Receives   bool
	Sends      bool
}

// Validate checks the closed contract.
func (c OpenMailAccount) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.AccountRef):
		return schema("/args/account_ref")
	case !kernel.ValidMailAddress(c.Address):
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/address", "Write one address such as name@example.com")
	case !c.Receives && !c.Sends:
		return schema("/args/receives")
	}
	return nil
}

// ReceivedMail is a message as the server gave it: its place (mailbox, UIDVALIDITY and UID), when the
// server received it, its size and its bytes. Of a message larger than MaxStoredMailBytes Raw is only
// the header, and HeaderOnly says so.
type ReceivedMail struct {
	AccountRef  string
	Mailbox     string
	UIDValidity uint32
	UID         uint32
	ReceivedAt  time.Time
	Size        int64
	Raw         []byte
	HeaderOnly  bool
}

// Validate checks what a server can give.
func (c ReceivedMail) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.AccountRef):
		return schema("/args/account_ref")
	case !text(c.Mailbox, 255):
		return schema("/args/mailbox")
	case c.UIDValidity == 0 || c.UID == 0:
		return schema("/args/uid")
	case c.ReceivedAt.Year() < 1970 || c.ReceivedAt.Year() > 9998:
		return schema("/args/received_at")
	case c.Size < 0 || len(c.Raw) > MaxStoredMailBytes:
		return schema("/args/size")
	}
	return nil
}

// MailToSend is a mail whose sending has begun, as it is recorded: Raw goes to Recipients once, and
// SettleSending says what became of it. The sending ends by Deadline.
type MailToSend struct {
	MailID      string
	OperationID string
	From        string
	Recipients  []string
	Raw         []byte
	Deadline    time.Time
}

// SendingResult is what became of the sending OperationID: its outcome (MailSent, MailRefused,
// MailNotSent or MailUnknown), the stage that decided it (connect, tls, auth, sender, recipient, data
// or end) and what the server said.
type SendingResult struct {
	MailID      string
	OperationID string
	Outcome     string
	Stage       string
	ReplyCode   int
	StatusCode  string
	Detail      string
	Recipient   string
}

// UnknownMail is a mail of unknown result whose copy may lie in the account's mailbox of sent mail.
type UnknownMail struct {
	MailID      string
	OperationID string
	HeaderID    string
}

// FoundMailCopy is the copy of a mail in the account's mailbox of sent mail.
type FoundMailCopy struct {
	MailID      string
	OperationID string
	Mailbox     string
	UID         uint32
}

// MailWorker is EVD for the mail worker.
type MailWorker interface {
	OpenMailAccount(ctx context.Context, cmd OpenMailAccount) (Receipt, error)
	// MailPosition returns the greatest UID archived of mailbox while the server numbers it under
	// uidValidity, 0 for none: where the next fetch begins.
	MailPosition(ctx context.Context, accountRef, mailbox string, uidValidity uint32) (uint32, error)
	// ReceiveMail archives and files a message, once: a message that is archived already, whoever
	// fetched it and wherever it lies now, is only found there too. What of it cannot be archived is
	// recorded as refused; an error means nothing was archived and the message is to be fetched again.
	ReceiveMail(ctx context.Context, m ReceivedMail) (Receipt, error)
	// BeginSending begins the sending of the mail of the account that was released first, and returns
	// it once: to one worker, and never again. A released mail whose documents are no longer in force is
	// settled not_sent instead. Nil: none is released.
	BeginSending(ctx context.Context, accountRef string) (*MailToSend, error)
	// SettleSending records the result of a sending. The first result stands, except that the server's
	// answer replaces unknown until a person has reconciled the mail: the receipt's status is the
	// mail's.
	SettleSending(ctx context.Context, r SendingResult) (Receipt, error)
	// SettleStaleSendings settles as unknown what a worker that stopped left in sending, and returns
	// how many there were.
	SettleStaleSendings(ctx context.Context, accountRef string) (int, error)
	// UnknownMails returns the mails of unknown result whose copy is still looked for, and
	// RecordMailCopy records one that was found. A person reconciles the mail (mail.reconcile).
	UnknownMails(ctx context.Context, accountRef string) ([]UnknownMail, error)
	RecordMailCopy(ctx context.Context, c FoundMailCopy) (Receipt, error)
}

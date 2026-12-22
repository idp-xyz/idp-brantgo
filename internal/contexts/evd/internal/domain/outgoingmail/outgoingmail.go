// Package outgoingmail is the OutgoingMail aggregate (EVD-AGG-OutgoingMail): a mail a person
// prepared, and what became of sending it.
//
//	prepared  --mail.send--------------> released    a person confirmed exactly this content
//	released  --mail.begin_sending-----> sending     committed before anything leaves
//	          `------------------------> not_sent    a document it carries is no longer in force
//	sending   --mail.settle_sending----> sent | refused | not_sent | unknown
//	unknown   --mail.reconcile---------> sent | not_sent    what a person found out
//	          `-mail.settle_sending----> sent | refused | not_sent    the server's answer came after all
//	not_sent, refused --mail.send------> released    a new attempt, by a person
//	prepared, released, not_sent, refused --mail.cancel--> cancelled
//
// The content never changes, and nothing is sent again by itself (EVD-INV-003).
package outgoingmail

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// The states of a mail.
const (
	Prepared  = "prepared"
	Released  = "released"
	Sending   = "sending"
	Sent      = "sent"     // the server took it for every recipient
	Refused   = "refused"  // the server refused it for good; nobody got it
	NotSent   = "not_sent" // nothing left; it may be released again
	Unknown   = "unknown"  // it left and no answer came back
	Cancelled = "cancelled"
)

// Object is what a mail is about: a quotation or an order at a revision, or a shipment's document
// set (no revision).
type Object struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
}

// Attachment is a business file a mail carries.
type Attachment struct {
	FileID string `json:"file_id"`
	SHA256 string `json:"sha256"`
}

// Content is everything of a mail its recipients get, and what it is about.
type Content struct {
	AccountRef  string       `json:"account_ref"`
	From        string       `json:"from"`
	To          []string     `json:"to"`
	Cc          []string     `json:"cc"`
	Subject     string       `json:"subject"`
	Body        string       `json:"body"`
	Object      Object       `json:"object"`
	Attachments []Attachment `json:"attachments"`
}

// Hash is the SHA-256 of c. The person who releases a mail confirms the content of this hash, and
// only this content is sent.
func (c Content) Hash() string {
	c.Cc, c.Attachments = append([]string{}, c.Cc...), append([]Attachment{}, c.Attachments...) // none is [], never null
	b, err := json.Marshal(c)
	if err != nil {
		panic("outgoingmail: " + err.Error()) // a structure of strings and numbers always encodes
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// HeaderID is the Message-ID of mail mailID of a company, sent from the address from: the same at
// every attempt, so a mail that arrived twice shows as one, and its copy and its reports are found.
func HeaderID(tenant, company, mailID, from string) string {
	sum := sha256.Sum256([]byte(tenant + "\x00" + company + "\x00" + mailID))
	return "brant-" + hex.EncodeToString(sum[:20]) + from[strings.LastIndexByte(from, '@'):]
}

// NotAllowed is why a mail's state does not allow a step.
type NotAllowed struct {
	Reason string
	// ResultUnknown: what became of the sending is not known, and comes first.
	ResultUnknown bool
}

func (e NotAllowed) Error() string { return "outgoingmail: " + e.Reason }

// refusals say what the states mean for a person who wants to release, cancel or reconcile a mail.
var refusals = map[string]NotAllowed{
	Prepared:  {Reason: "The mail was not sent yet"},
	Released:  {Reason: "The mail is released and waits to be sent"},
	Sending:   {Reason: "The mail is being sent; wait for the result"},
	Sent:      {Reason: "The mail was sent; prepare another one"},
	Refused:   {Reason: "The server refused the mail: the result is known"},
	NotSent:   {Reason: "The mail was not sent: the result is known"},
	Unknown:   {Reason: "Whether the mail was sent is not known; reconcile it first", ResultUnknown: true},
	Cancelled: {Reason: "The mail is cancelled; prepare another one"},
}

func allowed(status string, from ...string) error {
	for _, s := range from {
		if s == status {
			return nil
		}
	}
	return refusals[status]
}

// Release checks that a mail in status may be released for sending.
func Release(status string) error { return allowed(status, Prepared, NotSent, Refused) }

// Cancel checks that a mail in status may be cancelled: nothing of it left, or it was refused.
func Cancel(status string) error { return allowed(status, Prepared, Released, NotSent, Refused) }

// Reconcile checks that a person may state what became of a mail in status.
func Reconcile(status string) error { return allowed(status, Unknown) }

// Settles reports whether outcome may be recorded for an attempt of a mail in status: the result of
// the sending under way, or the server's answer to one whose result was not known. A person's
// reconciliation ends the latter.
func Settles(status, outcome string) bool {
	return status == Sending || status == Unknown && outcome != Unknown
}

// Package mailmessage is the MailMessage aggregate (EVD-AGG-MailMessage): a message that came in, as
// it was archived, and what it is filed as. What was archived never changes; a filing gives way to
// another filing and every one is kept (EVD-INV-002).
//
// Everything a message says of itself is a claim: who wrote it, when, under which Message-ID. That
// its sender's address is a customer's files the message; it proves nothing about its author
// (Context Map MD-05).
package mailmessage

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The states of a message.
const (
	Unfiled   = "unfiled"   // a person files it
	Filed     = "filed"     // to a customer, an object, or both
	Dismissed = "dismissed" // a person said it is about neither
)

// What a filing rests on.
const (
	BasisSender = "sender" // the address of one customer's contact
	BasisReport = "report" // a delivery report about a mail of ours
	BasisPerson = "person"
)

// Object is what a message is about: a quotation at a revision, an order, a shipment's document
// set, or another numbered document by its type; Number is the document number it was found by.
type Object struct {
	Type     string
	ID       string
	Revision int64
	Number   string
}

// same reports whether a and b are the same object, by whatever number.
func (a Object) same(b Object) bool {
	return a.Type == b.Type && a.ID == b.ID && a.Revision == b.Revision
}

// Filing is what a message is filed as.
type Filing struct {
	Status     string
	Basis      string // "" while unfiled
	CustomerID string
	ContactID  string
	Object     *Object
	Reason     string
}

// Contact is a customer's contact who has the sender's address.
type Contact struct {
	CustomerID string
	ContactID  string
}

// Arrival is what is known of a message when it arrives.
type Arrival struct {
	// Senders are the contacts that have an address the message states as its author's.
	Senders []Contact
	// Answers is what the mail of ours is about that the message names in In-Reply-To or References, or
	// reports on; nil for none.
	Answers *Object
	// Report says the message is a delivery report about that mail.
	Report bool
	// InSubject and InBody are the documents whose numbers stand there.
	InSubject []Object
	InBody    []Object
}

// First is the filing a message gets when it is archived. A delivery report about a mail of ours is
// filed to what the mail is about. Any other message is filed when its sender is the contact of
// exactly one customer: to the customer, and to the one object it is about — that of the mail it
// answers, else the one document its subject names, else the one its body names. Nothing is guessed
// between two: the message stays unfiled, or without an object, and a person files it.
func First(a Arrival) Filing {
	if a.Report && a.Answers != nil {
		return Filing{Status: Filed, Basis: BasisReport, Object: a.Answers}
	}
	if len(a.Senders) == 0 {
		return Filing{Status: Unfiled}
	}
	f := Filing{Status: Filed, Basis: BasisSender, CustomerID: a.Senders[0].CustomerID, ContactID: a.Senders[0].ContactID, Object: a.Answers}
	for _, c := range a.Senders {
		if c.CustomerID != f.CustomerID {
			return Filing{Status: Unfiled}
		}
		if c.ContactID != f.ContactID {
			f.ContactID = "" // the customer's, but not which one
		}
	}
	for _, named := range [][]Object{a.InSubject, a.InBody} {
		if f.Object != nil || len(named) == 0 {
			continue
		}
		if slices.ContainsFunc(named, func(o Object) bool { return !o.same(named[0]) }) {
			break
		}
		f.Object = &named[0]
	}
	return f
}

var number = regexp.MustCompile(`[A-Z0-9][A-Z0-9-]*[A-Z0-9]`)

// maxNumber is the length of the longest document number.
const maxNumber = 64

// Numbers returns the words of text that have the form of a document number: letters, digits and
// hyphens with a digit among them, in upper case, each once and at most limit of them. Whether one
// is a number of ours is POL's answer.
func Numbers(text string, limit int) []string {
	var out []string
	seen := map[string]bool{}
	for rest := strings.ToUpper(text); len(out) < limit; {
		at := number.FindStringIndex(rest)
		if at == nil {
			break
		}
		w := rest[at[0]:at[1]]
		rest = rest[at[1]:]
		if len(w) <= maxNumber && strings.ContainsAny(w, "0123456789") && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// The reasons a part of a message is not archived as a source or a file; those of the mail parser
// (parts, charset, encoding, malformed) are taken over as they are.
const (
	ReasonType      = "type"      // not a type EVD keeps as a business file
	ReasonSize      = "size"      // beyond EVD's limit
	ReasonEncrypted = "encrypted" // cannot be read without a key or a password
	ReasonEmpty     = "empty"     // holds nothing
	ReasonCharset   = "charset"   // a text file that is not UTF-8
	ReasonConflict  = "conflict"  // the text of another message with the same Message-ID is archived
)

// Refusal is why a part is not archived as a source or a file. It stays in the raw message.
type Refusal struct {
	Reason string
	Detail string
}

// Attachment is a part of a message other than its text. Type is what its bytes are, whatever the
// message declares.
type Attachment struct {
	Name         string
	DeclaredType string
	Type         string
	Encrypted    bool
	Content      []byte
}

// The types EVD keeps as business files, with the extension of their names.
const (
	typeText = "text/plain"
	typePDF  = "application/pdf"
	typeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
)

// AsFile returns the name and type the n-th attachment has as a business file, or why it is not
// archived as one. The bytes stay as they came; the name gets the extension of what they are.
func (a Attachment) AsFile(n, maxBytes int) (name, mimeType string, refused *Refusal) {
	refuse := func(reason, detail string) (string, string, *Refusal) {
		return "", "", &Refusal{Reason: reason, Detail: cut(detail, 500)}
	}
	ext := map[string]string{typeText: ".txt", typePDF: ".pdf", typeXLSX: ".xlsx"}[a.Type]
	named := strings.EqualFold(path.Ext(a.Name), ext)
	switch {
	case len(a.Content) == 0:
		return refuse(ReasonEmpty, "The attachment holds nothing")
	case a.Encrypted:
		return refuse(ReasonEncrypted, "The file is encrypted; ask the sender for one without a password")
	case ext == "", a.Type == typeText && a.DeclaredType != typeText && !named:
		return refuse(ReasonType, fmt.Sprintf("Only text (.txt), PDF and XLSX files are archived; this one is %s, declared as %s", a.Type, a.DeclaredType))
	case len(a.Content) > maxBytes:
		return refuse(ReasonSize, fmt.Sprintf("The file has %d bytes; at most %d are archived", len(a.Content), maxBytes))
	case a.Type == typeText && !utf8.Valid(a.Content):
		return refuse(ReasonCharset, "The text file is not UTF-8")
	}
	if name = a.Name; name == "" {
		name = fmt.Sprintf("attachment-%d", n)
	}
	if !named {
		name = cut(name, 255-len(ext)) + ext
	}
	return name, a.Type, nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

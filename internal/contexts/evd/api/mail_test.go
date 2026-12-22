package api

import (
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

type validated interface{ Validate() error }

func verdict(v validated) string {
	if r, ok := kernel.AsRejection(v.Validate()); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	return "OK"
}

// What a person states about mail, member by member.
func TestMailCommands(t *testing.T) {
	quote := &MailObjectRef{Type: MailQuote, ID: "quote.1", Revision: 2}
	file := func(edit func(*FileMail)) validated {
		c := FileMail{IdempotencyKey: "k", MessageID: "m1", ExpectedVersion: 1, CustomerID: "cust.1"}
		edit(&c)
		return c
	}
	prepare := func(edit func(*PrepareMail)) validated {
		c := PrepareMail{IdempotencyKey: "k", MailID: "mail.1", To: []string{"ana@example.com"}, Subject: "Quotation", Body: "Dear Ana,\r\n\tplease find…",
			Attachments: []MailAttachment{{FileID: "file.1"}}, Object: *quote}
		edit(&c)
		return c
	}
	many := make([]string, MaxMailRecipients)
	for i := range many {
		many[i] = strings.Repeat("a", i+1) + "@example.com"
	}
	for name, c := range map[string]struct {
		cmd  validated
		want string
	}{
		"filed to a customer":             {file(func(*FileMail) {}), "OK"},
		"filed to an object only":         {file(func(c *FileMail) { c.CustomerID, c.Object = "", quote }), "OK"},
		"filed by a number":               {file(func(c *FileMail) { c.ObjectNumber = "QT-2026-00001" }), "OK"},
		"filed to nothing":                {file(func(c *FileMail) { c.CustomerID = "" }), "SCHEMA_INVALID /args"},
		"an object and a number":          {file(func(c *FileMail) { c.Object, c.ObjectNumber = quote, "QT-1" }), "SCHEMA_INVALID /args/object_number"},
		"no number":                       {file(func(c *FileMail) { c.ObjectNumber = "qt 1" }), "SCHEMA_INVALID /args/object_number"},
		"a quotation without a revision":  {file(func(c *FileMail) { c.Object = &MailObjectRef{Type: MailQuote, ID: "quote.1"} }), "SCHEMA_INVALID /args/object/revision"},
		"an order with a revision":        {file(func(c *FileMail) { c.Object = &MailObjectRef{Type: MailOrder, ID: "order.1", Revision: 1} }), "SCHEMA_INVALID /args/object/revision"},
		"an order":                        {file(func(c *FileMail) { c.Object = &MailObjectRef{Type: MailOrder, ID: "order.1"} }), "OK"},
		"an unknown type of object":       {file(func(c *FileMail) { c.Object = &MailObjectRef{Type: "task", ID: "task.1"} }), "SCHEMA_INVALID /args/object/type"},
		"filed without a version":         {file(func(c *FileMail) { c.ExpectedVersion = 0 }), "SCHEMA_INVALID /args/expected_version"},
		"a reason of space":               {file(func(c *FileMail) { c.Reason = "  " }), "SCHEMA_INVALID /args/reason"},
		"dismissed":                       {DismissMail{IdempotencyKey: "k", MessageID: "m1", ExpectedVersion: 1, Reason: "广告"}, "OK"},
		"dismissed for no reason":         {DismissMail{IdempotencyKey: "k", MessageID: "m1", ExpectedVersion: 1}, "SCHEMA_INVALID /args/reason"},
		"prepared":                        {prepare(func(*PrepareMail) {}), "OK"},
		"as many recipients as allowed":   {prepare(func(c *PrepareMail) { c.To = many }), "OK"},
		"one recipient too many":          {prepare(func(c *PrepareMail) { c.To, c.Cc = many, []string{"b@example.com"} }), "SCHEMA_INVALID /args/to"},
		"to nobody":                       {prepare(func(c *PrepareMail) { c.To = nil }), "SCHEMA_INVALID /args/to"},
		"to no address":                   {prepare(func(c *PrepareMail) { c.To = []string{"ana@example.com", "Ana <a@example.com>"} }), "INVALID_KNOWN_VALUE /args/to/1"},
		"a header in an address":          {prepare(func(c *PrepareMail) { c.Cc = []string{"a@example.com\r\nBcc: b@example.com"} }), "INVALID_KNOWN_VALUE /args/cc/0"},
		"twice to one":                    {prepare(func(c *PrepareMail) { c.Cc = []string{"bo@example.com", "ANA@example.com"} }), "INVALID_KNOWN_VALUE /args/cc/1"},
		"a header in the subject":         {prepare(func(c *PrepareMail) { c.Subject = "Quotation\r\nBcc: b@example.com" }), "SCHEMA_INVALID /args/subject"},
		"a subject too long":              {prepare(func(c *PrepareMail) { c.Subject = strings.Repeat("报", MaxMailSubject+1) }), "SCHEMA_INVALID /args/subject"},
		"no body":                         {prepare(func(c *PrepareMail) { c.Body = "\n" }), "SCHEMA_INVALID /args/body"},
		"a body with a control character": {prepare(func(c *PrepareMail) { c.Body = "a\x00b" }), "SCHEMA_INVALID /args/body"},
		"one file twice":                  {prepare(func(c *PrepareMail) { c.Attachments = append(c.Attachments, c.Attachments[0]) }), "SCHEMA_INVALID /args/attachments/1/file_id"},
		"too many files":                  {prepare(func(c *PrepareMail) { c.Attachments = make([]MailAttachment, MaxMailAttachments+1) }), "SCHEMA_INVALID /args/attachments"},
		"about an order at no revision":   {prepare(func(c *PrepareMail) { c.Object = MailObjectRef{Type: MailOrder, ID: "order.1"} }), "SCHEMA_INVALID /args/object/revision"},
		"about a document set":            {prepare(func(c *PrepareMail) { c.Object = MailObjectRef{Type: MailShipmentDocumentSet, ID: "docs.1"} }), "OK"},
		"sent":                            {SendMail{IdempotencyKey: "k", MailID: "mail.1", ExpectedVersion: 1}, "OK"},
		"sent whatever its version":       {SendMail{IdempotencyKey: "k", MailID: "mail.1"}, "SCHEMA_INVALID /args/expected_version"},
		"reconciled":                      {ReconcileMail{IdempotencyKey: "k", MailID: "mail.1", ExpectedVersion: 3, Outcome: MailDelivered, Evidence: "in the Sent folder"}, "OK"},
		"reconciled as unknown":           {ReconcileMail{IdempotencyKey: "k", MailID: "mail.1", ExpectedVersion: 3, Outcome: MailUnknown, Evidence: "e"}, "SCHEMA_INVALID /args/outcome"},
		"reconciled without evidence":     {ReconcileMail{IdempotencyKey: "k", MailID: "mail.1", ExpectedVersion: 3, Outcome: MailNotDelivered}, "SCHEMA_INVALID /args/evidence"},
		"cancelled":                       {CancelMail{IdempotencyKey: "k", MailID: "mail.1", ExpectedVersion: 1, Reason: "wrong price"}, "OK"},
		"cancelled for no reason":         {CancelMail{IdempotencyKey: "k", MailID: "mail.1", ExpectedVersion: 1}, "SCHEMA_INVALID /args/reason"},
		"without a key":                   {CancelMail{MailID: "mail.1", ExpectedVersion: 1, Reason: "r"}, "SCHEMA_INVALID /idempotency_key"},
	} {
		if got := verdict(c.cmd); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestMailQueries(t *testing.T) {
	const day, next = "2026-12-22T00:00:00Z", "2026-12-23T00:00:00Z"
	for name, c := range map[string]struct {
		q    validated
		want string
	}{
		"all messages":              {MailMessageQuery{}, "OK"},
		"every filter":              {MailMessageQuery{Status: MailFiled, CustomerID: "cust.1", ObjectType: "purchase_order", ObjectID: "po.1", Sender: "ana@example.com", From: day, Until: next, Search: "报价", Limit: 10}, "OK"},
		"an unknown status":         {MailMessageQuery{Status: "new"}, "SCHEMA_INVALID /status"},
		"an object without its ID":  {MailMessageQuery{ObjectType: MailOrder}, "SCHEMA_INVALID /object_id"},
		"an object of no type":      {MailMessageQuery{ObjectID: "order.1"}, "SCHEMA_INVALID /object_type"},
		"a sender by name":          {MailMessageQuery{Sender: "Ana"}, "SCHEMA_INVALID /sender"},
		"a day":                     {MailMessageQuery{From: "2026-12-22"}, "SCHEMA_INVALID /from"},
		"a time not in UTC":         {MailMessageQuery{Until: "2026-12-22T08:00:00+08:00"}, "SCHEMA_INVALID /until"},
		"an empty period":           {MailMessageQuery{From: next, Until: day}, "SCHEMA_INVALID /until"},
		"a page too long":           {MailMessageQuery{Limit: kernel.MaxListPage + 1}, "SCHEMA_INVALID /limit"},
		"all mails":                 {OutgoingMailQuery{}, "OK"},
		"every filter of mails":     {OutgoingMailQuery{Status: MailUnknown, ObjectType: MailQuote, ObjectID: "quote.1", Recipient: "ana@example.com", Search: "QT", Limit: 10}, "OK"},
		"mails about another thing": {OutgoingMailQuery{ObjectType: "purchase_order", ObjectID: "po.1"}, "SCHEMA_INVALID /object_type"},
		"mails to a name":           {OutgoingMailQuery{Recipient: "Ana"}, "SCHEMA_INVALID /recipient"},
		"mails after nothing":       {OutgoingMailQuery{After: "x"}, "SCHEMA_INVALID /after"},
		"documents of a quotation":  {MailObjectRef{Type: MailQuote, ID: "quote.1", Revision: 1}, "OK"},
		"documents of no revision":  {MailObjectRef{Type: MailOrder, ID: "order.1"}, "SCHEMA_INVALID /object_revision"},
		"documents of a set":        {MailObjectRef{Type: MailShipmentDocumentSet, ID: "docs.1"}, "OK"},
		"documents of a set at one": {MailObjectRef{Type: MailShipmentDocumentSet, ID: "docs.1", Revision: 1}, "SCHEMA_INVALID /object_revision"},
	} {
		if got := verdict(c.q); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
	from, until := MailMessageQuery{Until: day}.Period()
	if from != nil || until == nil || !until.Equal(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("period %v to %v", from, until)
	}
}

func TestWorkerStatements(t *testing.T) {
	at := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		v    validated
		want string
	}{
		"an account":              {OpenMailAccount{AccountRef: "sales", Address: "sales@brant.example", Sends: true}, "OK"},
		"an account for nothing":  {OpenMailAccount{AccountRef: "sales", Address: "sales@brant.example"}, "SCHEMA_INVALID /args/receives"},
		"an account by its name":  {OpenMailAccount{AccountRef: "sales@brant.example", Address: "sales@brant.example", Sends: true}, "SCHEMA_INVALID /args/account_ref"},
		"an account of no place":  {OpenMailAccount{AccountRef: "sales", Address: "sales", Sends: true}, "INVALID_KNOWN_VALUE /args/address"},
		"a message":               {ReceivedMail{AccountRef: "sales", Mailbox: "INBOX", UIDValidity: 1, UID: 1, ReceivedAt: at}, "OK"},
		"a message without a UID": {ReceivedMail{AccountRef: "sales", Mailbox: "INBOX", UIDValidity: 1, ReceivedAt: at}, "SCHEMA_INVALID /args/uid"},
		"a message of no time":    {ReceivedMail{AccountRef: "sales", Mailbox: "INBOX", UIDValidity: 1, UID: 1}, "SCHEMA_INVALID /args/received_at"},
		"a message above the limit": {ReceivedMail{AccountRef: "sales", Mailbox: "INBOX", UIDValidity: 1, UID: 1, ReceivedAt: at,
			Raw: make([]byte, MaxStoredMailBytes+1)}, "SCHEMA_INVALID /args/size"},
	} {
		if got := verdict(c.v); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

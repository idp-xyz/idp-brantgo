package httpapi

import (
	"net/http"

	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
)

// mailCommands are the commands of a person who reads and sends the company's mail (WBS S7-07).
func mailCommands(c evdapi.MailCommands) map[string]commandFunc {
	return map[string]commandFunc{
		evdapi.CommandFileMail:      reflected("", "", receiptOf[evdapi.Receipt](c.FileMail)),
		evdapi.CommandDismissMail:   reflected("", "", receiptOf[evdapi.Receipt](c.DismissMail)),
		evdapi.CommandPrepareMail:   reflected("", "", receiptOf[evdapi.Receipt](c.PrepareMail)),
		evdapi.CommandSendMail:      reflected("", "", receiptOf[evdapi.Receipt](c.SendMail)),
		evdapi.CommandReconcileMail: reflected("", "", receiptOf[evdapi.Receipt](c.ReconcileMail)),
		evdapi.CommandCancelMail:    reflected("", "", receiptOf[evdapi.Receipt](c.CancelMail)),
	}
}

// The reads of the company's mail.
const (
	mailMessages  = "/api/brant/v1/evd/mail_messages"
	outgoingMails = "/api/brant/v1/evd/outgoing_mails"
	mailAccounts  = "/api/brant/v1/evd/mail_accounts"
	mailDocuments = "/api/brant/v1/evd/mail_documents/{object_type}/{object_id}"
)

// mailReads are the read routes of mail in the OpenAPI document.
var mailReads = []readRoute{
	{mailMessages, "evd.mail_message.list", "evd",
		"A page of the received messages the caller sees, last received first, each with its state (unfiled, filed, dismissed), the customer and the object it is filed to, the author it states, its subject, when the server received it, how many of its parts were archived (its text as a source, its attachments as business files) and how many were refused, whether it is a delivery report, and the mail of ours it answers or reports on; sender keeps the messages that state this address as an author, from and until those received in [from, until), q those whose subject or first author contains the text (?status=, ?customer_id=, ?object_type= with ?object_id=, ?sender=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{mailMessages + "/{id}", "evd.mail_message.get", "evd",
		"A received message: what it states of itself (authors and recipients, subject, date, Message-ID, what it answers: claims, not facts), its text, every part with the source or business file it became or why it was refused (type, size, encrypted and others), what the receiving server's header says of SPF, DKIM and DMARC, what it reports of a mail of ours, its filings with who made them, and, while it is unfiled, the customers whose contact has the author's address and the documents it answers or names", []string{"id"}, false},
	{mailMessages + "/{id}/raw", "evd.mail_message.raw", "evd",
		"A received message as the server gave it, byte for byte in Base64 (message/rfc822), with its SHA-256; NOT_FOUND also for one that was too large to keep", []string{"id"}, false},
	{outgoingMails, "evd.outgoing_mail.list", "evd",
		"A page of the outgoing mails the caller sees, most recently changed first, each with its state (prepared, released, sending, sent, refused, not_sent, unknown, cancelled), the object it is about, its recipients and subject, when the mail server took it (sent_at) and when a delivery report first said that it did not reach a recipient (returned_at) (?status=, ?object_type= with ?object_id=, ?recipient=, ?q=, ?after=, ?limit=)", nil, false},
	{outgoingMails + "/{id}", "evd.outgoing_mail.get", "evd",
		"An outgoing mail: its content with the hash its sender confirms, its attachments, every attempt to send it (operation ID, who released it, when it began, its outcome with the stage and the server's answer, a copy found in the mailbox of sent mail, how a person reconciled it), what delivery reports say of it, and its cancellation", []string{"id"}, false},
	{mailAccounts, "evd.mail_account.list", "evd",
		"The company's mail accounts and whether each receives and sends; absent while no mail worker has opened one, and mail.prepare then answers EXTERNAL_CHANNEL_NOT_CONFIGURED", nil, false},
	{mailDocuments, "evd.mail_document.list", "evd",
		"The formal documents a mail about this object can carry — the quotation of a revision, the sales contract and proforma invoice of an order's revision, or the last commercial invoice and packing list of a shipment_document_set in each language — with the file to attach, and whether each is in force now or why not (?object_revision=, required for a quote and an order)", []string{"object_type", "object_id"}, false},
}

// mailRoutes registers the reads of mail.
func (s *server) mailRoutes(mux routeMux) {
	mux.Handle("GET "+mailMessages, s.authenticated(s.listMailMessages))
	mux.Handle("GET "+mailMessages+"/{id}", s.authenticated(read(s, s.cfg.EVD.GetMailMessage, okView[evdapi.MailMessageView])))
	mux.Handle("GET "+mailMessages+"/{id}/raw", s.authenticated(read(s, s.cfg.EVD.GetRawMail, okView[evdapi.RawMail])))
	mux.Handle("GET "+outgoingMails, s.authenticated(s.listOutgoingMails))
	mux.Handle("GET "+outgoingMails+"/{id}", s.authenticated(read(s, s.cfg.EVD.GetOutgoingMail, okView[evdapi.OutgoingMailView])))
	mux.Handle("GET "+mailAccounts, s.authenticated(s.listMailAccounts))
	mux.Handle("GET "+mailDocuments, s.authenticated(s.listMailDocuments))
}

func (s *server) listMailMessages(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[mailMessages].params(r)
	if err == nil {
		var page evdapi.MailMessagePage
		if page, err = s.cfg.EVD.ListMailMessages(r.Context(), evdapi.MailMessageQuery{Status: p["status"], CustomerID: p["customer_id"], ObjectType: p["object_type"],
			ObjectID: p["object_id"], Sender: p["sender"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listOutgoingMails(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[outgoingMails].params(r)
	if err == nil {
		var page evdapi.OutgoingMailPage
		if page, err = s.cfg.EVD.ListOutgoingMails(r.Context(), evdapi.OutgoingMailQuery{Status: p["status"], ObjectType: p["object_type"], ObjectID: p["object_id"],
			Recipient: p["recipient"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listMailAccounts(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.EVD.ListMailAccounts(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, okView(v))
}

func (s *server) listMailDocuments(w http.ResponseWriter, r *http.Request) {
	q, err := queryInts(r, "object_revision")
	if err == nil {
		var v evdapi.MailDocuments
		if v, err = s.cfg.EVD.ListMailDocuments(r.Context(), evdapi.MailObjectRef{Type: r.PathValue("object_type"), ID: r.PathValue("object_id"),
			Revision: q["object_revision"]}); err == nil {
			writeJSON(w, http.StatusOK, okView(v))
			return
		}
	}
	s.fail(w, r, err)
}

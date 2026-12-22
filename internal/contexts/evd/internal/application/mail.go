package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/file"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/mailmessage"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/outgoingmail"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// EVD's mail (WBS S7-07; Context Map R65, R94–R96; api/mail.go, api/mailworker.go):
//
//	mail_receive.go   what the worker archives, and the filing it gives a message
//	mail_filing.go    what a person files or dismisses
//	mail_outgoing.go  what a person prepares, releases, reconciles and cancels
//	mail_sending.go   what the worker does with a released mail
//	mail_reads.go     the reads
//
// Upstreams are read before EVD's transaction begins (Prepare), as the actor of the command: a person
// files to and writes about what they see, and the worker's own reads are its system actor's.

// The audited reads of mail (evd.read).
const (
	CommandListMessages  = "mail_message.list"
	CommandGetMessage    = "mail_message.get"
	CommandGetRawMail    = "mail_message.raw"
	CommandListOutgoing  = "outgoing_mail.list"
	CommandGetOutgoing   = "outgoing_mail.get"
	CommandListAccounts  = "mail_account.list"
	CommandListDocuments = "mail_document.list"
)

var (
	personMail = []string{api.CommandFileMail, api.CommandDismissMail, api.CommandPrepareMail, api.CommandSendMail, api.CommandReconcileMail, api.CommandCancelMail}
	workerMail = []string{api.CommandOpenMailAccount, api.CommandReceiveMail, api.CommandBeginSending, api.CommandSettleSending, api.CommandRecordMailCopy}
	mailReads  = []string{CommandListMessages, CommandGetMessage, CommandGetRawMail, CommandListOutgoing, CommandGetOutgoing, CommandListAccounts, CommandListDocuments}
)

// mailRules is the policy of mail: a person files and sends, the worker's system actor archives and
// carries out, and no AI actor does either (EVD-INV-003).
func mailRules() []authorization.Rule {
	var rules []authorization.Rule
	for _, c := range personMail {
		rules = append(rules, authorization.HumanOnly(c, c))
	}
	for _, c := range workerMail {
		rules = append(rules, authorization.Rule{Command: c, Permission: c, ActorKinds: []kernel.ActorKind{kernel.ActorSystem}})
	}
	for _, c := range mailReads {
		rules = append(rules, authorization.Rule{Command: c, Permission: PermissionRead, ActorKinds: anyActor})
	}
	return rules
}

// mailVisible is Visible for the commands of mail; known is false for any other command.
func mailVisible(ctx context.Context, exec bentopg.Executor, d authorization.Decision, command, id string) (visible, known bool, err error) {
	switch command {
	case api.CommandOpenMailAccount:
		return true, true, nil
	case api.CommandReceiveMail, api.CommandFileMail, api.CommandDismissMail:
		m, err := postgres.MailMessageByID(ctx, exec, scopeOf(ctx), id, false)
		return err == nil && m != nil && d.Sees(m.OwnerActor, m.OwnerTeam), true, err
	case api.CommandPrepareMail, api.CommandSendMail, api.CommandReconcileMail, api.CommandCancelMail, api.CommandBeginSending, api.CommandSettleSending,
		api.CommandRecordMailCopy:
		m, err := postgres.OutgoingMailByID(ctx, exec, scopeOf(ctx), id, false)
		return err == nil && m != nil && d.Sees(m.OwnerActor, m.OwnerTeam), true, err
	}
	return false, false, nil
}

// MailUpstream is what EVD asks of its upstreams about mail (R94 PTY, R95 POL, R65 TRD, R96 FUL).
type MailUpstream struct {
	Customers interface {
		FindCustomers(ctx context.Context, q ptyapi.FindCustomers) ([]ptyapi.CustomerMatch, error)
	}
	Numbers interface {
		ResolveNumbers(ctx context.Context, numbers []string) (map[string]polapi.NumberedDocument, error)
	}
	Trade interface {
		GetQuote(ctx context.Context, quoteID string) (trdapi.QuoteView, error)
		GetOrder(ctx context.Context, orderID string) (trdapi.OrderView, error)
		GetOrderDocument(ctx context.Context, orderID string, orderRevision int64, documentKind string) (trdapi.OrderDocument, error)
		DispatchPreflight(ctx context.Context, q trdapi.DispatchQuery) (trdapi.DispatchPreflight, error)
	}
	Shipments interface {
		GetDocumentSet(ctx context.Context, setID string) (fulapi.DocumentSetView, error)
		GetShipmentDocument(ctx context.Context, setID, kind string, version int64, language string) (fulapi.DocumentFile, error)
	}
}

func scopeOf(ctx context.Context) kernel.Scope {
	s, _ := bento.ScopeFromContext(ctx)
	return s
}

// personCommand runs cmd, a person's command name on object.
func (s Service) personCommand(ctx context.Context, name, object, reason string, cmd interface {
	api.Command
	Validate() error
}, h action.Handler) (api.Receipt, error) {
	if err := cmd.Validate(); err != nil {
		return api.Receipt{}, s.rejectEarly(ctx, name, object, err)
	}
	if s.Mail == nil {
		return api.Receipt{}, s.rejectEarly(ctx, name, object, errNoMail)
	}
	r, err := s.RequestOf(cmd)
	if err != nil {
		return api.Receipt{}, err
	}
	res, err := s.Ledger.Execute(ctx, action.Command{Name: name, IdempotencyKey: r.IdempotencyKey, RequestHash: r.RequestHash, ObjectID: object, Reason: reason}, h)
	return api.Receipt(res), err
}

var errNoMail = kernel.Reject(kernel.CodeUnsupportedContract, "/command", "Mail is not configured")

// workerCommand runs one of the worker's commands name on object, under key, with args in the request
// hash.
func (s Service) workerCommand(ctx context.Context, name, key, object, reason string, args any, h action.Handler) (api.Receipt, error) {
	if s.Mail == nil {
		return api.Receipt{}, s.rejectEarly(ctx, name, object, errNoMail)
	}
	hash, err := action.RequestHash(args)
	if err != nil {
		return api.Receipt{}, err
	}
	res, err := s.Ledger.Execute(ctx, action.Command{Name: name, IdempotencyKey: key, RequestHash: hash, ObjectID: object, Reason: reason}, h)
	return api.Receipt(res), err
}

// mailKey is the idempotency key of a worker's command on what parts name: the same whoever sends it.
func mailKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "evd.mail." + hex.EncodeToString(sum[:20])
}

// numbered returns the documents of the company that numbers name, by number.
func (s Service) numbered(ctx context.Context, numbers []string) (map[string]mailmessage.Object, error) {
	found, err := s.Mail().Numbers.ResolveNumbers(ctx, numbers)
	if err != nil {
		return nil, err
	}
	out := map[string]mailmessage.Object{}
	for number, d := range found {
		o := mailmessage.Object{Type: d.DocumentType, ID: d.BusinessRef, Number: number}
		switch d.DocumentType {
		case "quote":
			// POL holds "<quote_id>:<revision>", or a hash of it for a long ID: EVD's copy of the formal
			// document names the quotation then.
			id, revision, plain := strings.Cut(d.BusinessRef, ":")
			o.ID = id
			o.Revision, err = strconv.ParseInt(revision, 10, 64)
			if !plain || err != nil {
				x, err := s.formalQuote(ctx, number)
				if err != nil {
					return nil, err
				}
				if x == nil {
					continue // not filed yet
				}
				o.ID, o.Revision = x.Formal.QuoteID, x.Formal.BusinessRevision
			}
		case "order", "proforma_invoice":
			o.Type = api.MailOrder
		case "invoice", "packing_list":
			o.Type = api.MailShipmentDocumentSet
		}
		out[number] = o
	}
	return out, nil
}

func (s Service) formalQuote(ctx context.Context, number string) (x *postgres.FormalFile, err error) {
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		x, err = postgres.FormalQuoteByNumber(ctx, exec, scopeOf(ctx), number)
		return err
	})
	return x, err
}

// unseen turns an upstream's NOT_FOUND into the refusal of the reference at path. Any other answer
// stays what it is: a permission the actor lacks is not a wrong reference.
func unseen(err error, path, what string) error {
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeNotFound {
		return kernel.Reject(kernel.CodeReferenceInvalid, path, what)
	}
	return err
}

// checkObject checks, as the actor of ctx, that the object of a mail exists and is seen: a quotation
// or an order with the revision o names, when it names one, or a shipment's document set.
func (s Service) checkObject(ctx context.Context, o outgoingmail.Object) error {
	path := "/args/object/id"
	switch o.Type {
	case api.MailQuote:
		q, err := s.Mail().Trade.GetQuote(ctx, o.ID)
		if err != nil {
			return unseen(err, path, "No quotation the caller sees")
		}
		if o.Revision != 0 && !slices.ContainsFunc(q.Revisions, func(r trdapi.RevisionView) bool { return r.Revision == o.Revision }) {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/object/revision", "The quotation has no such revision")
		}
	case api.MailOrder:
		x, err := s.Mail().Trade.GetOrder(ctx, o.ID)
		if err != nil {
			return unseen(err, path, "No order the caller sees")
		}
		if o.Revision > x.OrderRevision {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/object/revision", "The order has no such revision")
		}
	case api.MailShipmentDocumentSet:
		_, err := s.Mail().Shipments.GetDocumentSet(ctx, o.ID)
		return unseen(err, path, "No document set the caller sees")
	}
	return nil
}

// document is the formal document a business file holds.
type document struct {
	object   outgoingmail.Object
	kind     string
	number   string
	version  int64
	language string
}

// documentOf returns the formal document of TRD or FUL that the file id holds, or nil.
func documentOf(ctx context.Context, exec bentopg.Executor, id string) (*document, error) {
	f, err := postgres.FormalFileByID(ctx, exec, scopeOf(ctx), id)
	if err != nil {
		return nil, err
	}
	if f != nil {
		return formalDocument(f), nil
	}
	x, err := postgres.ShipmentFileByID(ctx, exec, scopeOf(ctx), id)
	if err != nil || x == nil {
		return nil, err
	}
	return shipmentDocument(x), nil
}

func formalDocument(f *postgres.FormalFile) *document {
	d := &document{kind: f.Formal.Kind, number: f.Formal.Number, object: outgoingmail.Object{Type: api.MailOrder, ID: f.Formal.OrderID, Revision: f.Formal.OrderRevision}}
	if d.kind == file.FormalQuote {
		d.object = outgoingmail.Object{Type: api.MailQuote, ID: f.Formal.QuoteID, Revision: f.Formal.BusinessRevision}
	}
	return d
}

func shipmentDocument(x *postgres.ShipmentFile) *document {
	return &document{kind: x.Document.Kind, number: x.Document.Number, version: x.Document.Version, language: x.Document.Language,
		object: outgoingmail.Object{Type: api.MailShipmentDocumentSet, ID: x.Document.SetID}}
}

// outOfForce asks the context a formal document comes from whether it is in force, as the actor of
// ctx, and returns why it is not, "" when it is: a quotation while TRD's dispatch preflight is ready, a
// sales contract or proforma invoice while it is of the order's current revision, a commercial
// invoice or packing list while the version is the issued one.
func (s Service) outOfForce(ctx context.Context, d document) (string, error) {
	o := d.object
	switch o.Type {
	case api.MailQuote:
		p, err := s.Mail().Trade.DispatchPreflight(ctx, trdapi.DispatchQuery{QuoteID: o.ID, BusinessRevision: o.Revision})
		if err != nil || p.Ready {
			return "", err
		}
		codes := make([]string, len(p.Reasons))
		for i, r := range p.Reasons {
			codes[i] = r.Code
		}
		return "The quotation may not be sent now: " + strings.Join(slices.Compact(codes), ", "), nil
	case api.MailOrder:
		x, err := s.Mail().Trade.GetOrderDocument(ctx, o.ID, o.Revision, d.kind)
		if err != nil || x.Document.Current {
			return "", err
		}
		return "The document is of an order revision that is not the current one", nil
	}
	x, err := s.Mail().Shipments.GetShipmentDocument(ctx, o.ID, d.kind, d.version, d.language)
	if err != nil || x.Document.Status == fulapi.DocumentIssued {
		return "", err
	}
	return "The version is " + x.Document.Status + ", not the one in force", nil
}

// attachable reads the files ids as the actor of ctx and checks that a mail about o may carry them
// now: files the actor sees, together within what a mail can hold, and a formal document only when it
// is o's and in force. o's documents are seen with o, whoever owns their files (whoever sees a shipment
// sees its documents, owner 2026-12-22): outOfForce asks their context for them as the actor. refused
// is the refusal of the first file that may not; err is a failure that says nothing about the files.
// command is the one the actor holds.
func (s Service) attachable(ctx context.Context, command string, o outgoingmail.Object, ids []string, withContent bool) (files []postgres.File, refused, err error) {
	documents := map[int]document{}
	path := func(i int) string { return "/args/attachments/" + strconv.Itoa(i) + "/file_id" }
	err = s.Ledger.Lookup(ctx, command, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		size := 0
		for i, id := range ids {
			f, err := postgres.LoadFile(ctx, exec, scopeOf(ctx), id, withContent)
			if err != nil {
				return err
			}
			x, err := documentOf(ctx, exec, id)
			if err != nil {
				return err
			}
			if f == nil || (!d.Sees(f.OwnerActor, f.OwnerTeam) && (x == nil || x.object != o)) {
				refused = kernel.Reject(kernel.CodeNotFound, path(i), "No file the caller sees")
				return nil
			}
			files = append(files, *f)
			if size += f.Size; size > api.MaxMailBytes {
				refused = kernel.Reject(kernel.CodeInvalidKnownValue, path(i), fmt.Sprintf("The attached files are larger than the %d bytes a mail carries", api.MaxMailBytes))
				return nil
			}
			if x == nil {
				continue
			}
			if x.object != o {
				of := x.object.Type + " " + x.object.ID
				if x.object.Revision != 0 {
					of += fmt.Sprintf(" at revision %d", x.object.Revision)
				}
				refused = kernel.Reject(kernel.CodeReferenceInvalid, path(i), "The file is a formal document of "+of+", not of what the mail is about")
				return nil
			}
			documents[i] = *x
		}
		return nil
	})
	if err != nil || refused != nil {
		return nil, refused, err
	}
	for i := range ids {
		d, formal := documents[i]
		if !formal {
			continue
		}
		reason, err := s.outOfForce(ctx, d)
		if rej, ok := kernel.AsRejection(err); ok && rej.Code != kernel.CodePermissionDenied {
			reason, err = "Its context does not give the document: "+rej.Code, nil
		}
		if err != nil {
			return nil, nil, err
		}
		if reason != "" {
			return nil, kernel.RejectAs(api.CodeDocumentNotInForce, kernel.CategoryConflict, path(i), reason), nil
		}
	}
	return files, nil, nil
}

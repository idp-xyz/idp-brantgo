package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The paper a supplier is sent with a purchase order (采购订单单证, S8 round 2). A document is of one revision of one
// purchase commitment in one language: at most one, made while that revision is in force and never changed.
//
//	purchase.commitment.document.generate  human or AI: renders what the commitment's revision in force
//	                                       sealed with a POL purchase_order_document_template revision in
//	                                       force, in that template's language. Of a commitment issued or
//	                                       confirmed; and of one approved, as long as it could be issued
//	                                       now: the paper leaves the house before anybody records that it
//	                                       was sent, so it is refused as purchase.commitment.issue is
//	                                       (APPROVAL_EXPIRED, PURCHASE_COMMITMENT_NOT_APPROVED,
//	                                       PURCHASE_DRAFT_STALE and the upstream guards' refusals). A
//	                                       cancelled one is INVALID_STATE. The number is the purchase
//	                                       order's: POL issues it for the commitment ID (number.issue,
//	                                       document type purchase_order, by the company's rule in force),
//	                                       and this command and the issue get the same one, whichever comes
//	                                       first. The commitment's state and row version do not move, and no
//	                                       event is published.
//
// Request members in snake_case: {commitment_id, revision, template_ref {id, revision}}; revision is the
// commitment's in force (REFERENCE_STALE for another). A revision that has its document in the language is
// BUSINESS_KEY_CONFLICT.
//
// The document says who we and the supplier are, the goods by our code and the supplier's, the quantities, prices,
// taxes, amounts and days, the terms, the template's clauses and where to sign. It never names the customer or
// their order, what the goods are sold at or cost us, why the supplier was chosen, or our IDs, revisions and
// hashes; the record keeps those.
const (
	CommandGenerateCommitmentDocument = "purchase.commitment.document.generate"

	// CommandGetCommitmentDocument is the audited read of a document and its bytes (pur.read).
	CommandGetCommitmentDocument = "purchase.commitment.document.get"

	// StatusGenerated is the status of a document's receipt.
	StatusGenerated = "generated"

	// Languages of a document.
	DocumentLanguageZhCN = "zh-CN"
	DocumentLanguageEn   = "en"
)

// TemplateRef names a POL purchase_order_document_template revision.
type TemplateRef struct {
	ID       string
	Revision int64
}

// GenerateCommitmentDocument makes the document of commitment CommitmentID at Revision, the one in force, with
// template TemplateRef, whose language is the document's. Human or AI.
type GenerateCommitmentDocument struct {
	IdempotencyKey string
	CommitmentID   string
	Revision       int64
	TemplateRef    TemplateRef
}

func (GenerateCommitmentDocument) purCommand() {}

// Validate checks the closed contract.
func (c GenerateCommitmentDocument) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.CommitmentID):
		return schema("/args/commitment_id")
	case !version(c.Revision):
		return schema("/args/revision")
	case !kernel.ValidIdentifier(c.TemplateRef.ID):
		return schema("/args/template_ref/id")
	case !version(c.TemplateRef.Revision):
		return schema("/args/template_ref/revision")
	}
	return nil
}

// CommitmentDocumentReceipt is the answer of purchase.commitment.document.generate: the receipt (ObjectID the
// commitment ID, RowVersion its row version, which did not move, Status generated) and the document: the revision
// it is of, its language, its number and day, and its file.
type CommitmentDocumentReceipt struct {
	Receipt
	Revision       int64
	Language       string `enum:"zh-CN,en"`
	Number         string
	Day            string
	FileName       string
	MimeType       string
	DocumentSHA256 string
	SizeBytes      int
}

// CommitmentDocumentView is a document of a purchase commitment: the revision it is of and its hash, its language,
// number and day (YYYY-MM-DD, in the time zone the number's sequence counts in), the sequence revision that issued
// the number, the template revision and its content hash, the renderer, the file, who generated it and when, and the
// SHA-256 of its commit evidence. Current says that it may be sent: it is of the revision in force of an order that
// is issued, confirmed, or approved with the approval still valid.
type CommitmentDocumentView struct {
	Revision        int64
	RevisionHash    string
	Language        string `enum:"zh-CN,en"`
	Number          string
	Day             string
	SequenceRef     SequenceRef
	TemplateRef     TemplateRef
	TemplateHash    string
	RendererVersion string
	FileName        string
	MimeType        string
	DocumentSHA256  string
	SizeBytes       int
	GeneratedBy     kernel.ActorRef
	GeneratedAt     time.Time
	EntriesSHA256   string
	Current         bool
}

// CommitmentDocument is a document with its commit evidence and its bytes, verified against the binding.
type CommitmentDocument struct {
	CommitmentID string
	Document     CommitmentDocumentView
	Entries      map[string]string
	Content      []byte
}

// DocumentCommands are the commands of purchase order documents.
type DocumentCommands interface {
	GenerateCommitmentDocument(ctx context.Context, cmd GenerateCommitmentDocument) (CommitmentDocumentReceipt, error)
}

// DocumentQueries is the audited read of purchase order documents; a commitment's read lists them.
type DocumentQueries interface {
	// GetCommitmentDocument returns the document of commitment commitmentID at revision in language, with its bytes,
	// audited as purchase.commitment.document.get (pur.read), to who sees the commitment as GetCommitment does:
	// NOT_FOUND otherwise and for no such document, REFERENCE_INVALID when the caller no longer reads its order,
	// DOCUMENT_INTEGRITY_FAILURE for bytes that are not the bound ones.
	GetCommitmentDocument(ctx context.Context, commitmentID string, revision int64, language string) (CommitmentDocument, error)
}

package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists of EVD's sources and business files (S7-06; owner 2026-12-22), each audited under evd.read. A source or a
// file is in a page exactly when its read by ID shows it to the caller: its owner within the caller's data scope, and
// for a file extract also the owner of the file it was read from (CT16). What a received message brought belongs to whom
// the message belongs to (EVD-INV-002).
const (
	CommandListSources = "source.list"
	CommandListFiles   = "file.list"
)

// The origins of a business file: a person, an AI account or the archive of a message registered it, or EVD filed a
// formal document of TRD or FUL (formal.go, shipment_files.go).
const (
	FileOriginRegistered = "registered"
	FileOriginFormal     = "formal"
)

// The closed sets the lists filter by.
var (
	SourceKinds = []string{KindManualText, KindEmailText, KindFileExtract}
	MimeTypes   = []string{MimeText, MimeCSV, MimeXML, MimePDF, MimeXLSX}
	FileOrigins = []string{FileOriginRegistered, FileOriginFormal}
)

// ExcerptCharacters is how many characters of its text a source shows in a list.
const ExcerptCharacters = 200

// SourceListQuery asks for a page of sources, most recently registered first: a source is immutable, and registering
// it again only adds an import. FileID keeps the extracts read from one business file; Search the sources whose ID,
// author claim or external message ID contains the text; From (included) and Until (excluded) bound the registration.
type SourceListQuery struct {
	Kind     string
	Provider string
	FileID   string
	From     string
	Until    string
	Search   string
	After    string
	Limit    int
}

// Validate checks the closed contract.
func (q SourceListQuery) Validate() error {
	if err := kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Kind, "/kind", kernel.OneOf(SourceKinds...)),
		kernel.Filter(q.Provider, "/provider", kernel.ValidIdentifier),
		kernel.Filter(q.FileID, "/file_id", kernel.ValidIdentifier),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText)); err != nil {
		return err
	}
	_, _, err := kernel.ListPeriod(q.From, q.Until)
	return err
}

// SourceSummary is one source of a list. Excerpt is the first ExcerptCharacters characters of its text; FileID and
// FileName are the business file an extract was read from. OwnerActorID registered it first, at RegisteredAt;
// ImportCount counts its registrations, the first included.
type SourceSummary struct {
	SourceID          string
	SourceKind        string `enum:"manual_text,email_text,file_extract"`
	Excerpt           string
	Provider          string
	AccountRef        string
	ExternalMessageID string
	AuthorClaim       string
	ContentSHA256     string
	FileID            string
	FileName          string
	ImportCount       int
	OwnerActorID      string
	RegisteredAt      time.Time
}

// SourcePage is a page of a SourceListQuery. Next is the After of the following page, empty on the last.
type SourcePage struct {
	Sources []SourceSummary
	Next    string
}

// FileListQuery asks for a page of business files, most recently registered first: a file is immutable, and a new
// version is a file of its own. Search keeps the files whose ID, name or formal number contains the text; From
// (included) and Until (excluded) bound the registration.
type FileListQuery struct {
	MimeType string
	Origin   string
	From     string
	Until    string
	Search   string
	After    string
	Limit    int
}

// Validate checks the closed contract.
func (q FileListQuery) Validate() error {
	if err := kernel.CheckList(q.After, q.Limit, kernel.Filter(q.MimeType, "/mime_type", kernel.OneOf(MimeTypes...)),
		kernel.Filter(q.Origin, "/origin", kernel.OneOf(FileOrigins...)),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText)); err != nil {
		return err
	}
	_, _, err := kernel.ListPeriod(q.From, q.Until)
	return err
}

// FormalDocument is the document a formal file holds, by its kind and number: of TRD, with the quote revision it is of
// or came from and for a sales contract or proforma invoice the order revision; or of FUL, one language of a commercial
// invoice or packing list version, with its document set, its shipment and the order revision. What a document does not
// have is absent or 0.
type FormalDocument struct {
	Kind             string `enum:"quote,sales_contract,proforma_invoice,commercial_invoice,packing_list"`
	Number           string
	QuoteID          string
	BusinessRevision int64
	OrderID          string
	OrderRevision    int64
	DocumentSetID    string
	Version          int64
	Language         string `enum:"en,zh-CN"`
	ShipmentID       string
}

// FileSummary is one business file of a list, without its bytes. OwnerActorID registered it; a formal file, which EVD
// filed itself, belongs to the owner of its quote or document set, and what a message brought to whom the message
// belongs. Superseded says that a newer version of the file is registered, and SupersededByFileID names it when the
// caller sees that file.
type FileSummary struct {
	FileID             string
	FileName           string
	MimeType           string `enum:"text/plain,text/csv,application/xml,application/pdf,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"`
	SizeBytes          int
	ContentSHA256      string
	Origin             string `enum:"registered,formal"`
	Formal             *FormalDocument
	SupersedesFileID   string
	Superseded         bool
	SupersededByFileID string
	OwnerActorID       string
	RegisteredAt       time.Time
}

// FilePage is a page of a FileListQuery. Next is the After of the following page, empty on the last.
type FilePage struct {
	Files []FileSummary
	Next  string
}

// ListQueries is the lists of EVD.
type ListQueries interface {
	// ListSources returns a page of the sources the caller may read, audited as source.list.
	ListSources(ctx context.Context, q SourceListQuery) (SourcePage, error)
	// ListFiles returns a page of the business files the caller sees, audited as file.list.
	ListFiles(ctx context.Context, q FileListQuery) (FilePage, error)
}

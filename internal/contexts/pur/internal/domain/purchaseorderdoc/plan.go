package purchaseorderdoc

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/kernel/paper"
)

// What a document is filed as.
const (
	MimeText         = "text/plain"
	MaxDocumentBytes = 1 << 20
	maxNumber        = 64
)

// Subject is the revision of a purchase commitment a document is of, as sealed: its hash is the draft's at
// revision 1 and the applied change's after.
type Subject struct {
	CommitmentID string
	Revision     int64
	Hash         string
	Document     draft.Document
}

// Plan is a document checked up to its number: Generate succeeds for every well-formed number POL issues.
type Plan struct {
	subject  Subject
	template Template
	before   Before
	at       time.Time
	sections map[string][]string
}

// Prepare checks subject s, template t and the facts for a document generated at instant at, in this order: the
// revision is named (REFERENCE_INVALID); the template is one this package renders (Template.Supported); the
// facts are those of the references the sealed document binds and its amounts add up (REFERENCE_INVALID), with
// what the revision takes the place of from revision 2; the text is UTF-8 (REFERENCE_INVALID) and fits
// MaxDocumentBytes with the longest number (CALCULATION_LIMIT_EXCEEDED). The number is still to be issued, so a
// refusal costs none.
func Prepare(s Subject, t Template, f Facts, at time.Time) (*Plan, error) {
	if !kernel.ValidIdentifier(s.CommitmentID) || s.Revision < 1 || len(s.Hash) != 64 || len(s.Document.Lines) == 0 {
		return nil, fail(kernel.CodeReferenceInvalid, "/document", "The revision of the purchase order is needed whole")
	}
	if err := t.Supported(); err != nil {
		return nil, err
	}
	at = kernel.Instant(at)
	if at.IsZero() || s.Revision > 1 && f.Before.Day == "" && f.Before.At.IsZero() {
		return nil, fail(kernel.CodeReferenceInvalid, "/facts/before", "The day of the revision this one takes the place of is needed")
	}
	sections, err := compose(s.Document, t, f)
	if err != nil {
		return nil, err
	}
	p := &Plan{subject: s, template: t, before: f.Before, at: at, sections: sections}
	const day = "2006-01-02"
	switch body := p.text(strings.Repeat("0", maxNumber), day, day); {
	case !utf8.Valid(body):
		return nil, fail(kernel.CodeReferenceInvalid, "/", "The template and the facts are UTF-8 text")
	case len(body) > MaxDocumentBytes:
		return nil, fail(CodeCalculationLimitExceeded, "/", "A purchase order document has at most 1 MiB")
	}
	return p, nil
}

// text renders the document with number, the day and the day of the revision before.
func (p *Plan) text(number, day, before string) []byte {
	w := layouts[p.template.Language]
	identity := []string{w.number + number}
	if p.subject.Revision > 1 {
		identity = append(identity, w.revision+paper.Replaces(p.template.Language, p.subject.Revision, before))
	}
	sections := make(map[string][]string, len(p.sections)+1)
	for k, v := range p.sections {
		sections[k] = v
	}
	sections[SectionIdentity] = append(identity, w.date+day)
	return text(p.template, sections)
}

// Issued is a number POL issued, the number_sequence revision that issued it — for an order that had its number,
// the rule of the day it took it — and the time zone that sequence counts its days in, which is the document's.
type Issued struct {
	Number   string
	Sequence draft.DocRef
	TimeZone string
}

// File is a business file: its name, MIME type, bytes, SHA-256 in lower-case hex and size.
type File struct {
	Name     string
	MimeType string
	Content  []byte
	SHA256   string
	Size     int
}

// Generated is a rendered document: the file to store, and its binding.
type Generated struct {
	File    File
	Binding Binding
}

// Generate renders the plan's document with the number POL issued. A number that is not 1–64 letters, digits,
// '.', '_' or '-' starting with a letter or digit, or that no sequence issued, is an error and no refusal: POL's
// answer is at fault, not the request.
func (p *Plan) Generate(is Issued) (*Generated, error) {
	switch {
	case !kernel.ValidIdentifier(is.Number) || strings.Contains(is.Number, ":"):
		return nil, errors.New("pur: a purchase order number is 1-64 letters, digits, '.', '_' or '-'")
	case is.Sequence.Kind != KindNumberSequence || !kernel.ValidIdentifier(is.Sequence.ID) || is.Sequence.Revision < 1:
		return nil, errors.New("pur: a purchase order number is issued by a number sequence revision")
	}
	day, err := paper.Day(p.at, is.TimeZone)
	if err != nil {
		return nil, err
	}
	before := p.before.Day
	if before == "" && p.subject.Revision > 1 {
		if before, err = paper.Day(p.before.At, is.TimeZone); err != nil {
			return nil, err
		}
	}
	content := p.text(is.Number, day, before)
	file := File{Name: FileName(is.Number, p.subject.Revision, p.template.Language), MimeType: MimeText, Content: content, SHA256: draft.Hash(content),
		Size: len(content)}
	return &Generated{File: file, Binding: Binding{CommitmentID: p.subject.CommitmentID, Revision: p.subject.Revision, RevisionHash: p.subject.Hash,
		Language: p.template.Language, Number: is.Number, Sequence: is.Sequence, Template: p.template.Ref, TemplateHash: p.template.ContentHash,
		RendererVersion: p.template.RendererVersion, Day: day, GeneratedAt: p.at, FileName: file.Name, MimeType: file.MimeType, ContentSHA256: file.SHA256,
		SizeBytes: file.Size}}, nil
}

// Subject returns the commitment, revision and hash the plan is for.
func (p *Plan) Subject() (commitmentID string, revision int64, hash string) {
	return p.subject.CommitmentID, p.subject.Revision, p.subject.Hash
}

// FileName is the file of a document: <number>-r<revision>-<language>.txt.
func FileName(number string, revision int64, language string) string {
	return number + "-r" + strconv.FormatInt(revision, 10) + "-" + language + ".txt"
}

// Binding binds a document to the revision of the purchase commitment it is of: the language, the number, the
// template and the file, each with its identity, against the revision's hash.
type Binding struct {
	CommitmentID    string
	Revision        int64
	RevisionHash    string
	Language        string
	Number          string
	Sequence        draft.DocRef
	Template        draft.DocRef
	TemplateHash    string
	RendererVersion string
	Day             string // the day the document prints
	GeneratedAt     time.Time
	FileName        string
	MimeType        string
	ContentSHA256   string
	SizeBytes       int
}

// Entry is one entry of a document's commit evidence.
type Entry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Record is a document as stored: its binding, the command that made it — its actor, authority epoch, instant
// and key — and the commit evidence. Content is set when it is made; reads fetch it on its own.
type Record struct {
	Binding        Binding
	By             kernel.ActorRef
	Epoch          int64
	At             time.Time
	IdempotencyKey string
	Entries        []Entry
	Content        []byte
}

// Seal makes the record of g by actor by under epoch at instant at, sent with key. upstream are the entries of
// the guards the transaction checked and of the facts the document prints of other contexts.
func Seal(g *Generated, by kernel.ActorRef, epoch int64, at time.Time, command, key string, upstream []Entry) Record {
	at = kernel.Instant(at)
	b := g.Binding
	entries := []Entry{{"command", command}, {"idempotency_key", key}, {"commitment_id", b.CommitmentID}, {"commitment_revision", strconv.FormatInt(b.Revision, 10)},
		{"revision_hash", b.RevisionHash}, {"language", b.Language}, {"number", b.Number}, {"sequence_ref", RefText(b.Sequence)},
		{"template_ref", RefText(b.Template)}, {"template_content_hash", b.TemplateHash}, {"renderer_version", b.RendererVersion}, {"document_date", b.Day},
		{"generated_at", kernel.FormatTimestamp(b.GeneratedAt)}, {"file_name", b.FileName}, {"mime_type", b.MimeType}, {"content_sha256", b.ContentSHA256},
		{"size_bytes", strconv.Itoa(b.SizeBytes)}}
	entries = append(entries, upstream...)
	entries = append(entries, Entry{"authority_epoch", strconv.FormatInt(epoch, 10)}, Entry{"generated_by", string(by.Kind) + ":" + by.ID},
		Entry{"committed_at", kernel.FormatTimestamp(at)})
	return Record{Binding: b, By: by, Epoch: epoch, At: at, IdempotencyKey: key, Entries: entries, Content: slices.Clone(g.File.Content)}
}

// EntriesJSON returns the entries as stored: canonical JSON, the bytes their SHA-256 covers.
func (r Record) EntriesJSON() ([]byte, error) { return draft.Canonical(r.Entries) }

// RefText names a configuration revision: "number_sequence:po@3".
func RefText(r draft.DocRef) string {
	return r.Kind + ":" + r.ID + "@" + strconv.FormatInt(r.Revision, 10)
}

// Of returns the record of revision and language among records, or nil.
func Of(records []Record, revision int64, language string) *Record {
	for i := range records {
		if b := records[i].Binding; b.Revision == revision && b.Language == language {
			return &records[i]
		}
	}
	return nil
}

// Free refuses a document of revision in language that exists: BUSINESS_KEY_CONFLICT, once made it is the
// revision's.
func Free(records []Record, revision int64, language string) error {
	if r := Of(records, revision, language); r != nil {
		return fail(CodeBusinessKeyConflict, "/args/template_ref", "Revision "+strconv.FormatInt(revision, 10)+" of "+r.Binding.Number+
			" has its document in "+language)
	}
	return nil
}

// DayBefore is the day the paper of the revision before revision prints: in the same language, else in another;
// "" when it had none.
func DayBefore(records []Record, revision int64, language string) string {
	if r := Of(records, revision-1, language); r != nil {
		return r.Binding.Day
	}
	day := ""
	for _, r := range records {
		if b := r.Binding; b.Revision == revision-1 && (day == "" || b.Day < day) {
			day = b.Day
		}
	}
	return day
}

// Verify checks stored bytes against their binding, on every read: no bytes, or bytes of another size or hash,
// are DOCUMENT_INTEGRITY_FAILURE.
func Verify(b Binding, content []byte) error {
	if len(content) == 0 || len(content) != b.SizeBytes || draft.Hash(content) != b.ContentSHA256 {
		return fail(CodeDocumentIntegrityFailure, "/document", "The stored bytes are not the bound document")
	}
	return nil
}

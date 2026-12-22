package application

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/file"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// EVD's half of R96 (WBS S7-07; Context Map R96 FUL→EVD, Published Language events, no guard lock):
// the consumer evd.formal_files also files the commercial invoices and packing lists FUL issues, as
// it files TRD's formal documents (formal.go), with the same command, the same refusals for good and
// the same retries. Every language of a version is a business file of its own, owned by the owner of
// the document set. The records of external documents (bill of lading, certificate of origin) name
// EVD files already and are left alone.

// ShipmentDocuments is FUL's read of a shipment document with its bytes; ful.Module implements it.
type ShipmentDocuments interface {
	GetShipmentDocument(ctx context.Context, setID, kind string, version int64, language string) (fulapi.DocumentFile, error)
}

// IssuedDocument is a version a ShipmentDocumentIssued names.
type IssuedDocument struct {
	Kind    string
	Version int64
	Number  string
}

// ShipmentIssue is FUL's ShipmentDocumentIssued as the consumer reads it: the set and the commercial
// invoice and packing list versions the issue issued.
type ShipmentIssue struct {
	EventID   string
	SetID     string
	Documents []IssuedDocument
}

// PreparedShipmentFile is one language of an issued version, read and checked.
type PreparedShipmentFile struct {
	Document   file.Shipment
	OwnerActor string
	OwnerTeam  string
	Content    []byte
}

func shipmentRead(d fulapi.DocumentFile) PreparedShipmentFile {
	p := PreparedShipmentFile{OwnerActor: d.OwnerActorID, OwnerTeam: d.OwnerTeamID, Content: d.Content, Document: file.Shipment{
		ShipmentKey: file.ShipmentKey{SetID: d.DocumentSetID, Kind: d.Document.DocumentKind, Version: d.Document.Version, Language: d.Language},
		ShipmentID:  d.ShipmentID, OrderID: d.Order.OrderID, OrderRevision: d.Order.OrderRevision, Number: d.Document.Number}}
	for _, r := range d.Document.Renditions {
		if r.Language == d.Language {
			p.Document.FileName, p.Document.MimeType, p.Document.SHA256, p.Document.Size = r.FileName, r.MimeType, r.SHA256, r.SizeBytes
		}
	}
	return p
}

// PrepareShipmentFiles reads every language of the documents e issued through FUL's read, as the
// consumer's system actor, outside any transaction, and checks them. A *FormalRefusal refuses e for
// good; any other error is retried.
func (s Service) PrepareShipmentFiles(ctx context.Context, e ShipmentIssue) ([]PreparedShipmentFile, error) {
	docs := s.shipmentDocuments()
	if docs == nil {
		return nil, errors.New("evd: FUL's shipment document read is not wired")
	}
	var out []PreparedShipmentFile
	for _, x := range e.Documents {
		var missing error
		found := 0
		for _, language := range []string{fulapi.LanguageEn, fulapi.LanguageZhCN} {
			d, err := docs.GetShipmentDocument(ctx, e.SetID, x.Kind, x.Version, language)
			if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeNotFound {
				missing = err // a language the version was not rendered in, or a set the consumer does not see
				continue
			}
			if err != nil {
				return nil, shipmentReadFailure(err)
			}
			p := shipmentRead(d)
			if err = file.VerifyShipment(file.ShipmentKey{SetID: e.SetID, Kind: x.Kind, Version: x.Version, Language: language}, x.Number, p.Document,
				p.Content); err != nil {
				return nil, refuseFormal(FailureFormalMismatch, err.Error())
			}
			if _, _, err = file.Check(p.Document.FileName, p.Document.MimeType, p.Content, api.MaxFileBytes); err != nil {
				return nil, refuseFormal(FailureFormalNotFileable, err.Error())
			}
			if !kernel.ValidIdentifier(p.OwnerActor) {
				return nil, fmt.Errorf("evd: FUL names no owner of document set %s", e.SetID)
			}
			out = append(out, p)
			if found++; found == len(d.Document.Renditions) {
				break
			}
		}
		if found == 0 {
			return nil, missing
		}
	}
	return out, nil
}

// shipmentReadFailure is what a failed FUL read means for the event, as trdReadFailure.
func shipmentReadFailure(err error) error {
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == fulapi.CodeDocumentIntegrityFailure {
		return refuseFormal(FailureFormalMismatch, "FUL refuses to read its own document: "+rej.Code)
	}
	return err
}

// RegisterShipmentFiles files what PrepareShipmentFiles read in the consumer's transaction exec:
// nothing for a document EVD holds with the same SHA-256, a *FormalRefusal for one it holds with
// another, formal_file.register for the others.
func (s Service) RegisterShipmentFiles(ctx context.Context, exec bentopg.Executor, e ShipmentIssue, files []PreparedShipmentFile) error {
	sc, _ := bento.ScopeFromContext(ctx)
	for _, p := range files {
		held, err := postgres.ShipmentFileByDocument(ctx, exec, sc, p.Document.ShipmentKey)
		if err != nil {
			return err
		}
		if held != nil {
			if held.Document.SHA256 != p.Document.SHA256 {
				return refuseFormal(FailureFormalMismatch, "EVD holds the document as file "+held.FileID+" with SHA-256 "+held.Document.SHA256)
			}
			continue
		}
		hash, err := action.RequestHash(struct {
			EventID  string           `json:"event_id"`
			Document file.ShipmentKey `json:"document"`
			SHA256   string           `json:"document_sha256"`
		}{e.EventID, p.Document.ShipmentKey, p.Document.SHA256})
		if err != nil {
			return err
		}
		h := &registerFormal{clock: s.Clock, file: postgres.File{ID: action.NewID("file", s.Clock.Now()), Name: p.Document.FileName, MimeType: p.Document.MimeType,
			Content: p.Content, SHA256: p.Document.SHA256, OwnerActor: p.OwnerActor, OwnerTeam: p.OwnerTeam},
			record: func(ctx context.Context, exec bentopg.Executor, fileID string, at time.Time) error {
				return postgres.InsertShipmentFile(ctx, exec, sc, postgres.ShipmentFile{FileID: fileID, Document: p.Document, EventID: e.EventID, RegisteredAt: at})
			}}
		key := formalKey(e.EventID + "/" + p.Document.Kind + "/" + strconv.FormatInt(p.Document.Version, 10) + "/" + p.Document.Language)
		if _, err = s.Ledger.Execute(ctx, action.Command{Name: api.CommandRegisterFormalFile, IdempotencyKey: key, RequestHash: hash, ObjectID: h.file.ID,
			Reason: "FUL " + fulapi.EventShipmentDocumentIssued + " " + e.EventID}, h); err != nil {
			return err
		}
	}
	return nil
}

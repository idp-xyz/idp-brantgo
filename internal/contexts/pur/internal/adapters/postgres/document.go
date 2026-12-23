package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/purchaseorderdoc"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The documents of a purchase commitment (migrations/pur/000012_pur_commitment_documents.sql), written once in the
// transaction that holds the commitment, with their bytes and commit evidence, and never changed. A document's bytes
// are read by CommitmentDocumentContent alone.

const documentColumns = `commitment_id, commitment_revision, language, revision_hash, number, sequence_kind, sequence_id, sequence_revision,
	template_kind, template_id, template_revision, template_content_hash, renderer_version, to_char(document_date, 'YYYY-MM-DD'), generated_at,
	file_name, mime_type, content_sha256, size_bytes, idempotency_key, authority_epoch, generated_by_kind, generated_by_id, committed_at, entries`

func scanDocument(row pgx.CollectableRow) (purchaseorderdoc.Record, error) {
	var r purchaseorderdoc.Record
	var kind, entries string
	b := &r.Binding
	if err := row.Scan(&b.CommitmentID, &b.Revision, &b.Language, &b.RevisionHash, &b.Number, &b.Sequence.Kind, &b.Sequence.ID, &b.Sequence.Revision,
		&b.Template.Kind, &b.Template.ID, &b.Template.Revision, &b.TemplateHash, &b.RendererVersion, &b.Day, &b.GeneratedAt, &b.FileName, &b.MimeType,
		&b.ContentSHA256, &b.SizeBytes, &r.IdempotencyKey, &r.Epoch, &kind, &r.By.ID, &r.At, &entries); err != nil {
		return r, err
	}
	r.By.Kind, r.At, b.GeneratedAt = kernel.ActorKind(kind), kernel.Instant(r.At), kernel.Instant(b.GeneratedAt)
	return r, json.Unmarshal([]byte(entries), &r.Entries)
}

// CommitmentDocuments returns the documents of commitment id, by revision and language, without their bytes.
func CommitmentDocuments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) ([]purchaseorderdoc.Record, error) {
	rows, err := exec.Query(ctx, `SELECT `+documentColumns+` FROM brant_pur.purchase_commitment_document
		WHERE tenant_id = $1 AND company_id = $2 AND commitment_id = $3 ORDER BY commitment_revision, language`,
		string(scope.Tenant), string(scope.Company), id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanDocument)
}

// CommitmentDocumentContent returns the stored bytes of the document of commitment id at revision in language, nil when
// there is none.
func CommitmentDocumentContent(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string, revision int64, language string) ([]byte, error) {
	var content []byte
	err := exec.QueryRow(ctx, `SELECT content FROM brant_pur.purchase_commitment_document
		WHERE tenant_id = $1 AND company_id = $2 AND commitment_id = $3 AND commitment_revision = $4 AND language = $5`,
		string(scope.Tenant), string(scope.Company), id, revision, language).Scan(&content)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return content, err
}

// InsertCommitmentDocument stores r with its bytes.
func InsertCommitmentDocument(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, command string, r purchaseorderdoc.Record) error {
	b := r.Binding
	entries, err := r.EntriesJSON()
	if err != nil {
		return err
	}
	day, err := time.Parse(time.DateOnly, b.Day)
	if err != nil {
		return err
	}
	_, err = exec.Exec(ctx, `INSERT INTO brant_pur.purchase_commitment_document (tenant_id, company_id, commitment_id, commitment_revision, language,
		revision_hash, number, sequence_kind, sequence_id, sequence_revision, template_kind, template_id, template_revision, template_content_hash,
		renderer_version, document_date, generated_at, file_name, mime_type, content_sha256, size_bytes, content, command, idempotency_key,
		authority_epoch, generated_by_kind, generated_by_id, committed_at, entries, entries_sha256)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30)`,
		string(scope.Tenant), string(scope.Company), b.CommitmentID, b.Revision, b.Language, b.RevisionHash, b.Number, b.Sequence.Kind, b.Sequence.ID,
		b.Sequence.Revision, b.Template.Kind, b.Template.ID, b.Template.Revision, b.TemplateHash, b.RendererVersion, day, b.GeneratedAt, b.FileName,
		b.MimeType, b.ContentSHA256, b.SizeBytes, r.Content, command, r.IdempotencyKey, r.Epoch, string(r.By.Kind), r.By.ID, r.At, string(entries),
		draft.Hash(entries))
	return err
}

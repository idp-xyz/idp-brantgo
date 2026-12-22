package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/file"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/outgoingmail"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Mail people send (migration 000006): outgoing_mail with its attachments and attempts. The content
// is written once; UpdateOutgoingMail and UpdateMailAttempt write what became of it.

// OutgoingMail is a stored mail. Its Content's attachments are read apart (OutgoingAttachments).
type OutgoingMail struct {
	ID            string
	Content       outgoingmail.Content
	ContentSHA256 string
	HeaderID      string
	Status        string
	Attempt       int
	SentAt        time.Time // zero: not sent
	ReturnedAt    time.Time // zero: no report says it did not arrive
	Cancelled     MailCancellation
	RowVersion    int64
	PreparedBy    string
	PreparedEpoch int64
	PreparedAt    time.Time
	OwnerActor    string
	OwnerTeam     string
	UpdatedAt     time.Time
}

// MailCancellation is who cancelled a mail; zero while nobody did.
type MailCancellation struct {
	By     string
	Epoch  int64
	At     time.Time
	Reason string
}

const outgoingColumns = `m.mail_id, m.account_ref, m.from_address, m.to_addresses, m.cc_addresses, m.subject, m.body_text, m.object_type, m.object_id,
	coalesce(m.object_revision, 0), m.content_sha256, m.header_id, m.status, m.attempt, m.sent_at, m.returned_at, coalesce(m.cancelled_by_id, ''),
	coalesce(m.cancel_epoch, 0), m.cancelled_at, coalesce(m.cancel_reason, ''), m.row_version, m.prepared_by_id, m.prepared_epoch, m.prepared_at,
	m.owner_actor_id, coalesce(m.owner_team_id, ''), m.updated_at`

func scanOutgoing(row pgx.Row) (*OutgoingMail, error) {
	var m OutgoingMail
	c := &m.Content
	var sent, returned, cancelled *time.Time
	err := row.Scan(&m.ID, &c.AccountRef, &c.From, &c.To, &c.Cc, &c.Subject, &c.Body, &c.Object.Type, &c.Object.ID, &c.Object.Revision,
		&m.ContentSHA256, &m.HeaderID, &m.Status, &m.Attempt, &sent, &returned, &m.Cancelled.By, &m.Cancelled.Epoch, &cancelled, &m.Cancelled.Reason,
		&m.RowVersion, &m.PreparedBy, &m.PreparedEpoch, &m.PreparedAt, &m.OwnerActor, &m.OwnerTeam, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	m.SentAt, m.ReturnedAt, m.Cancelled.At = orZero(sent), orZero(returned), orZero(cancelled)
	return &m, err
}

func orZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func orNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// OutgoingMailByID returns the mail id, or nil; lock takes its row FOR UPDATE, which every step of a
// mail takes first.
func OutgoingMailByID(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string, lock bool) (*OutgoingMail, error) {
	q := `SELECT ` + outgoingColumns + ` FROM brant_evd.outgoing_mail m WHERE m.tenant_id = $1 AND m.company_id = $2 AND m.mail_id = $3`
	if lock {
		q += ` FOR UPDATE`
	}
	return scanOutgoing(exec.QueryRow(ctx, q, string(scope.Tenant), string(scope.Company), id))
}

// OutgoingMailByHeader returns the mail of ours that the latest of the Message-IDs in headerIDs
// names, or nil when none of them is of ours; lock takes its row FOR UPDATE.
func OutgoingMailByHeader(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, headerIDs []string, lock bool) (*OutgoingMail, error) {
	q := `SELECT ` + outgoingColumns + ` FROM brant_evd.outgoing_mail m WHERE m.tenant_id = $1 AND m.company_id = $2 AND m.header_id = ANY ($3)
		ORDER BY array_position($3, m.header_id) DESC LIMIT 1`
	if lock {
		q += ` FOR UPDATE`
	}
	return scanOutgoing(exec.QueryRow(ctx, q, string(scope.Tenant), string(scope.Company), list(headerIDs)))
}

// InsertOutgoingMail stores a prepared mail with its attachments.
func InsertOutgoingMail(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, m OutgoingMail) error {
	c := m.Content
	if _, err := exec.Exec(ctx, `INSERT INTO brant_evd.outgoing_mail (tenant_id, company_id, mail_id, account_ref, from_address, to_addresses, cc_addresses,
		subject, body_text, object_type, object_id, object_revision, content_sha256, header_id, status, attempt, row_version, prepared_by_id,
		prepared_epoch, prepared_at, owner_actor_id, owner_team_id, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, nullif($12::bigint, 0), $13, $14, $15, $16, $17, $18, $19, $20, $21, nullif($22, ''), $20)`,
		string(scope.Tenant), string(scope.Company), m.ID, c.AccountRef, c.From, list(c.To), list(c.Cc), c.Subject, c.Body, c.Object.Type, c.Object.ID,
		c.Object.Revision, m.ContentSHA256, m.HeaderID, m.Status, m.Attempt, m.RowVersion, m.PreparedBy, m.PreparedEpoch, m.PreparedAt, m.OwnerActor,
		m.OwnerTeam); err != nil {
		return err
	}
	for i, a := range c.Attachments {
		if _, err := exec.Exec(ctx, `INSERT INTO brant_evd.outgoing_mail_attachment (tenant_id, company_id, mail_id, seq, file_id, file_sha256)
			VALUES ($1, $2, $3, $4, $5, $6)`, string(scope.Tenant), string(scope.Company), m.ID, i+1, a.FileID, a.SHA256); err != nil {
			return err
		}
	}
	return nil
}

// UpdateOutgoingMail stores m's state: its status, its attempt, when it was sent, returned or
// cancelled, its row version and the time.
func UpdateOutgoingMail(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, m OutgoingMail) error {
	_, err := exec.Exec(ctx, `UPDATE brant_evd.outgoing_mail SET status = $4, attempt = $5, sent_at = $6, returned_at = $7, cancelled_by_id = nullif($8, ''),
		cancel_epoch = nullif($9::bigint, 0), cancelled_at = $10, cancel_reason = nullif($11, ''), row_version = $12, updated_at = $13
		WHERE tenant_id = $1 AND company_id = $2 AND mail_id = $3`,
		string(scope.Tenant), string(scope.Company), m.ID, m.Status, m.Attempt, orNull(m.SentAt), orNull(m.ReturnedAt), m.Cancelled.By, m.Cancelled.Epoch,
		orNull(m.Cancelled.At), m.Cancelled.Reason, m.RowVersion, m.UpdatedAt)
	return err
}

// OutgoingAttachments returns the files a mail carries in their order, without content and owner.
func OutgoingAttachments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, mailID string) ([]File, error) {
	rows, err := exec.Query(ctx, `SELECT f.file_id, f.file_name, f.mime_type, f.byte_size, f.sha256 FROM brant_evd.outgoing_mail_attachment a
		JOIN brant_evd.business_file f ON f.tenant_id = a.tenant_id AND f.company_id = a.company_id AND f.file_id = a.file_id
		WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.mail_id = $3 ORDER BY a.seq`, string(scope.Tenant), string(scope.Company), mailID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (File, error) {
		var f File
		err := row.Scan(&f.ID, &f.Name, &f.MimeType, &f.Size, &f.SHA256)
		return f, err
	})
}

// MailAttempt is one release of a mail and what became of the sending; empty members are not known.
type MailAttempt struct {
	Attempt       int
	OperationID   string
	ContentSHA256 string
	ReleasedBy    string
	ReleasedEpoch int64
	ReleasedAt    time.Time
	StartedAt     time.Time
	Outcome       string
	SettledAt     time.Time
	Stage         string
	ReplyCode     int
	StatusCode    string
	Detail        string
	Recipient     string
	Copy          api.MailCopy
	ReconciledAs  string
	Evidence      string
	ReconciledBy  string
	ReconciledAt  time.Time
	ReconEpoch    int64
}

const attemptColumns = `a.attempt, a.operation_id, a.content_sha256, a.released_by_id, a.released_epoch, a.released_at, a.started_at, coalesce(a.outcome, ''),
	a.settled_at, coalesce(a.stage, ''), coalesce(a.reply_code, 0), coalesce(a.status_code, ''), coalesce(a.detail, ''), coalesce(a.recipient, ''),
	coalesce(a.copy_mailbox, ''), coalesce(a.copy_uid, 0), a.copy_found_at, coalesce(a.reconciled_as, ''), coalesce(a.evidence, ''),
	coalesce(a.reconciled_by_id, ''), a.reconciled_at, coalesce(a.reconciled_epoch, 0)`

// scanAttempt reads an attempt whose columns follow those of before.
func scanAttempt(row pgx.CollectableRow, before ...any) (MailAttempt, error) {
	var a MailAttempt
	var started, settled, found, reconciled *time.Time
	err := row.Scan(append(before, &a.Attempt, &a.OperationID, &a.ContentSHA256, &a.ReleasedBy, &a.ReleasedEpoch, &a.ReleasedAt, &started, &a.Outcome,
		&settled, &a.Stage, &a.ReplyCode, &a.StatusCode, &a.Detail, &a.Recipient, &a.Copy.Mailbox, &a.Copy.UID, &found, &a.ReconciledAs, &a.Evidence,
		&a.ReconciledBy, &reconciled, &a.ReconEpoch)...)
	a.StartedAt, a.SettledAt, a.Copy.FoundAt, a.ReconciledAt = orZero(started), orZero(settled), orZero(found), orZero(reconciled)
	return a, err
}

// MailAttempts returns the attempts of a mail, the first one first.
func MailAttempts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, mailID string) ([]MailAttempt, error) {
	rows, err := exec.Query(ctx, `SELECT `+attemptColumns+` FROM brant_evd.outgoing_mail_attempt a
		WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.mail_id = $3 ORDER BY a.attempt`, string(scope.Tenant), string(scope.Company), mailID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (MailAttempt, error) { return scanAttempt(row) })
}

// InsertMailAttempt stores the release a.
func InsertMailAttempt(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, mailID string, a MailAttempt) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_evd.outgoing_mail_attempt (tenant_id, company_id, mail_id, attempt, operation_id, content_sha256,
		released_by_id, released_epoch, released_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		string(scope.Tenant), string(scope.Company), mailID, a.Attempt, a.OperationID, a.ContentSHA256, a.ReleasedBy, a.ReleasedEpoch, a.ReleasedAt)
	return err
}

// UpdateMailAttempt stores what became of the release a.
func UpdateMailAttempt(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, mailID string, a MailAttempt) error {
	_, err := exec.Exec(ctx, `UPDATE brant_evd.outgoing_mail_attempt SET started_at = $5, outcome = nullif($6, ''), settled_at = $7, stage = nullif($8, ''),
		reply_code = nullif($9::int, 0), status_code = nullif($10, ''), detail = nullif($11, ''), recipient = nullif($12, ''),
		copy_mailbox = nullif($13, ''), copy_uid = nullif($14::bigint, 0), copy_found_at = $15, reconciled_as = nullif($16, ''), evidence = nullif($17, ''),
		reconciled_by_id = nullif($18, ''), reconciled_at = $19, reconciled_epoch = nullif($20::bigint, 0)
		WHERE tenant_id = $1 AND company_id = $2 AND mail_id = $3 AND attempt = $4`,
		string(scope.Tenant), string(scope.Company), mailID, a.Attempt, orNull(a.StartedAt), a.Outcome, orNull(a.SettledAt), a.Stage, a.ReplyCode,
		a.StatusCode, a.Detail, a.Recipient, a.Copy.Mailbox, a.Copy.UID, orNull(a.Copy.FoundAt), a.ReconciledAs, a.Evidence, a.ReconciledBy,
		orNull(a.ReconciledAt), a.ReconEpoch)
	return err
}

// OutgoingMailFilter narrows a list of mails; an empty member does not narrow. Recipient is in lower
// case.
type OutgoingMailFilter struct {
	Status, ObjectType, ObjectID, Recipient, Search string
}

// ListOutgoingMails returns the mails of the scope the caller sees, in (updated_at, mail_id)
// descending order, without locks: by outgoing_mail_listing, or by the index of an object.
func ListOutgoingMails(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f OutgoingMailFilter, s listquery.Sight) ([]OutgoingMail, error) {
	var w listquery.Where
	w.Scope("m", scope)
	for _, x := range []struct{ column, value string }{{"m.status", f.Status}, {"m.object_type", f.ObjectType}, {"m.object_id", f.ObjectID}} {
		if x.value != "" {
			w.Add(x.column + " = " + w.Arg(x.value))
		}
	}
	if f.Recipient != "" {
		w.Add("EXISTS (SELECT 1 FROM unnest(m.to_addresses || m.cc_addresses) a WHERE lower(a) = " + w.Arg(f.Recipient) + ")")
	}
	if f.Search != "" {
		w.Contains(f.Search, "m.subject")
	}
	w.Sees(s, "m.owner_actor_id", "m.owner_team_id")
	w.After(s, "m.updated_at", "m.mail_id")
	rows, err := exec.Query(ctx, `SELECT `+outgoingColumns+` FROM brant_evd.outgoing_mail m WHERE `+w.SQL()+`
		ORDER BY m.updated_at DESC, m.mail_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return collectOutgoing(rows)
}

func collectOutgoing(rows pgx.Rows) ([]OutgoingMail, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (OutgoingMail, error) {
		m, err := scanOutgoing(row)
		if err != nil {
			return OutgoingMail{}, err
		}
		return *m, nil
	})
}

// OpenMail is a mail the worker has something left to do about: its Message-ID and last attempt.
type OpenMail struct {
	MailID   string
	HeaderID string
	Last     MailAttempt
}

// OpenMails returns the mails of an account in status (released, sending or unknown) with their last
// attempt, the first one released first (index outgoing_mail_open).
func OpenMails(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, accountRef, status string) ([]OpenMail, error) {
	rows, err := exec.Query(ctx, `SELECT m.mail_id, m.header_id, `+attemptColumns+` FROM brant_evd.outgoing_mail m JOIN brant_evd.outgoing_mail_attempt a
		ON a.tenant_id = m.tenant_id AND a.company_id = m.company_id AND a.mail_id = m.mail_id AND a.attempt = m.attempt
		WHERE m.tenant_id = $1 AND m.company_id = $2 AND m.account_ref = $3 AND m.status = $4 ORDER BY a.released_at, m.mail_id`,
		string(scope.Tenant), string(scope.Company), accountRef, status)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (OpenMail, error) {
		var m OpenMail
		var err error
		m.Last, err = scanAttempt(row, &m.MailID, &m.HeaderID)
		return m, err
	})
}

// MailsOfQuote returns the mails that carry the formal document of a quote revision, prepared and
// cancelled ones left out, the last one released first.
func MailsOfQuote(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, quoteID string, businessRevision int64) ([]OutgoingMail, error) {
	rows, err := exec.Query(ctx, `SELECT `+outgoingColumns+` FROM brant_evd.formal_file ff
		JOIN brant_evd.outgoing_mail_attachment a ON a.tenant_id = ff.tenant_id AND a.company_id = ff.company_id AND a.file_id = ff.file_id
		JOIN brant_evd.outgoing_mail m ON m.tenant_id = a.tenant_id AND m.company_id = a.company_id AND m.mail_id = a.mail_id
		WHERE ff.tenant_id = $1 AND ff.company_id = $2 AND ff.document_kind = 'quote' AND ff.quote_id = $3 AND ff.business_revision = $4
		AND m.status NOT IN ('prepared', 'cancelled')
		ORDER BY (SELECT max(t.released_at) FROM brant_evd.outgoing_mail_attempt t WHERE t.tenant_id = m.tenant_id AND t.company_id = m.company_id
			AND t.mail_id = m.mail_id) DESC, m.mail_id DESC`, string(scope.Tenant), string(scope.Company), quoteID, businessRevision)
	if err != nil {
		return nil, err
	}
	return collectOutgoing(rows)
}

// ShipmentFilesOfSet returns the files of the last version EVD holds of each kind and language of a
// document set's commercial invoice and packing list.
func ShipmentFilesOfSet(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, setID string) ([]ShipmentFile, error) {
	rows, err := exec.Query(ctx, `SELECT DISTINCT ON (sf.document_kind, sf.language) `+shipmentColumns+fromShipment+`
		WHERE sf.tenant_id = $1 AND sf.company_id = $2 AND sf.document_set_id = $3 ORDER BY sf.document_kind, sf.language, sf.version DESC`,
		string(scope.Tenant), string(scope.Company), setID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ShipmentFile, error) {
		x, err := scanShipment(row)
		if err != nil {
			return ShipmentFile{}, err
		}
		return *x, nil
	})
}

// FormalQuoteByNumber returns the formal file of the quotation with a number, or nil. POL's register
// names the quotation of a long ID by a hash only.
func FormalQuoteByNumber(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, number string) (*FormalFile, error) {
	return scanFormal(exec.QueryRow(ctx, `SELECT `+formalColumns+fromFormal+`
		WHERE ff.tenant_id = $1 AND ff.company_id = $2 AND ff.document_kind = $3 AND ff.number = $4 LIMIT 1`,
		string(scope.Tenant), string(scope.Company), file.FormalQuote, number))
}

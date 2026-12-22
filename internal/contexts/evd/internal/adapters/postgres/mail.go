package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/mailmessage"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/foundation/mail"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Mail that came in (migration 000006): mail_account, mail_message with its filings, parts, places,
// reports and bytes. outgoing_mail.go holds the mail people send.

// joinMail joins as m the received message whose archive registered the source or file that column
// names, matched to id. What a message brought belongs to whom the message belongs to, and that
// changes when the message is filed (EVD-INV-002): every read of a source or a file decides by
// mailOwner who sees it.
func joinMail(m, column, tenant, company, id string) string {
	return ` LEFT JOIN (brant_evd.mail_part ` + m + `_part JOIN brant_evd.mail_message ` + m + ` ON ` + m + `.tenant_id = ` + m + `_part.tenant_id
		AND ` + m + `.company_id = ` + m + `_part.company_id AND ` + m + `.message_id = ` + m + `_part.message_id)
		ON ` + m + `_part.registered AND ` + m + `_part.tenant_id = ` + tenant + ` AND ` + m + `_part.company_id = ` + company + ` AND ` + m + `_part.` + column + ` = ` + id
}

// mailActor and mailTeam are the owner of a row of table t: that of the message m joinMail joined, else its own.
func mailActor(m, t string) string {
	return `coalesce(` + m + `.owner_actor_id, ` + t + `.owner_actor_id)`
}

func mailTeam(m, t string) string {
	return `CASE WHEN ` + m + `.message_id IS NULL THEN ` + t + `.owner_team_id ELSE ` + m + `.owner_team_id END`
}

// mailOwner is that owner as a read scans it, empty text for none.
func mailOwner(m, t string) string {
	return `coalesce(` + mailActor(m, t) + `, ''), coalesce(` + mailTeam(m, t) + `, '')`
}

// MailAccount is a mailbox of the company the mail worker opened.
type MailAccount struct {
	Ref        string
	Address    string
	Receives   bool
	Sends      bool
	RowVersion int64
	OpenedAt   time.Time
}

// MailAccounts returns the company's mail accounts by their label; ref narrows to one ("" for all).
func MailAccounts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ref string) ([]MailAccount, error) {
	return mailAccounts(ctx, exec, scope, ref, "")
}

// LockMailAccount returns the account ref, locked FOR UPDATE, or nil. Whoever archives mail of an
// account takes this lock first, so a message is looked for and archived by one worker at a time.
func LockMailAccount(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ref string) (*MailAccount, error) {
	l, err := mailAccounts(ctx, exec, scope, ref, " FOR UPDATE")
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return &l[0], nil
}

func mailAccounts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ref, lock string) ([]MailAccount, error) {
	rows, err := exec.Query(ctx, `SELECT account_ref, address, receives, sends, row_version, opened_at FROM brant_evd.mail_account
		WHERE tenant_id = $1 AND company_id = $2 AND ($3 = '' OR account_ref = $3) ORDER BY account_ref`+lock,
		string(scope.Tenant), string(scope.Company), ref)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (MailAccount, error) {
		var a MailAccount
		err := row.Scan(&a.Ref, &a.Address, &a.Receives, &a.Sends, &a.RowVersion, &a.OpenedAt)
		return a, err
	})
}

// SaveMailAccount stores a new account, or what a known one is used for now.
func SaveMailAccount(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, a MailAccount, at time.Time) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_evd.mail_account (tenant_id, company_id, account_ref, address, receives, sends, row_version,
		opened_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
		ON CONFLICT (tenant_id, company_id, account_ref) DO UPDATE SET receives = excluded.receives, sends = excluded.sends,
		row_version = excluded.row_version, updated_at = excluded.updated_at`,
		string(scope.Tenant), string(scope.Company), a.Ref, a.Address, a.Receives, a.Sends, a.RowVersion, at)
	return err
}

// MailLocation is a place of a message on the server.
type MailLocation struct {
	AccountRef  string
	Mailbox     string
	UIDValidity uint32
	UID         uint32
}

// LastMailUID returns the greatest UID archived of a mailbox under uidValidity, 0 for none.
func LastMailUID(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, accountRef, mailbox string, uidValidity uint32) (uint32, error) {
	var uid int64
	err := exec.QueryRow(ctx, `SELECT coalesce(max(uid), 0) FROM brant_evd.mail_location
		WHERE tenant_id = $1 AND company_id = $2 AND account_ref = $3 AND mailbox = $4 AND uid_validity = $5`,
		string(scope.Tenant), string(scope.Company), accountRef, mailbox, int64(uidValidity)).Scan(&uid)
	return uint32(uid), err
}

// InsertMailLocation records that l holds the message.
func InsertMailLocation(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, l MailLocation, messageID string, at time.Time) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_evd.mail_location (tenant_id, company_id, account_ref, mailbox, uid_validity, uid, message_id, archived_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, string(scope.Tenant), string(scope.Company), l.AccountRef, l.Mailbox, int64(l.UIDValidity),
		int64(l.UID), messageID, at)
	return err
}

// MailMessage is a stored message with its current filing. Archived, Refused and Reported are read
// with it: how many of its parts were, and whether it reports on a mail of ours.
type MailMessage struct {
	ID             string
	AccountRef     string
	ContentSHA256  string
	HeaderID       string
	Size           int64
	ReceivedAt     time.Time
	StatedAt       time.Time // zero: none
	InReplyTo      []string
	References     []string
	From           []mail.Address
	To             []mail.Address
	Cc             []mail.Address
	Subject        string
	FromHTML       bool
	TextNote       string
	Authentication *mail.Authentication
	AnswersMailID  string
	ArchivedAt     time.Time
	Filing         MailFiling
	OwnerActor     string
	OwnerTeam      string
	Archived       int
	Refused        int
	Reported       bool
}

// Sender is the first author m states; empty when it states none.
func (m MailMessage) Sender() mail.Address {
	if len(m.From) == 0 {
		return mail.Address{}
	}
	return m.From[0]
}

// MailFiling is one filing of a message; Version is the message's row version it made.
type MailFiling struct {
	mailmessage.Filing
	Version int64
	By      kernel.ActorRef
	Epoch   int64
	At      time.Time
}

const filingColumns = `f.version, f.status, coalesce(f.basis, ''), coalesce(f.customer_id, ''), coalesce(f.contact_id, ''), coalesce(f.object_type, ''),
	coalesce(f.object_id, ''), coalesce(f.object_revision, 0), coalesce(f.object_number, ''), coalesce(f.reason, ''), f.filed_by_kind, f.filed_by_id,
	f.filed_epoch, f.filed_at`

func filingTargets(f *MailFiling, o *mailmessage.Object) []any {
	return []any{&f.Version, &f.Status, &f.Basis, &f.CustomerID, &f.ContactID, &o.Type, &o.ID, &o.Revision, &o.Number, &f.Reason, (*string)(&f.By.Kind), &f.By.ID,
		&f.Epoch, &f.At}
}

const messageColumns = `m.message_id, m.account_ref, m.content_sha256, coalesce(m.header_id, ''), m.size_bytes, m.received_at, m.stated_date,
	m.in_reply_to, m.reference_ids, m.from_list, m.to_list, m.cc_list, m.subject, m.from_html, m.text_note, m.authentication,
	coalesce(m.answers_mail_id, ''), m.archived_at, m.owner_actor_id, coalesce(m.owner_team_id, ''),
	(SELECT count(*) FROM brant_evd.mail_part p WHERE p.tenant_id = m.tenant_id AND p.company_id = m.company_id AND p.message_id = m.message_id AND p.outcome = 'archived'),
	(SELECT count(*) FROM brant_evd.mail_part p WHERE p.tenant_id = m.tenant_id AND p.company_id = m.company_id AND p.message_id = m.message_id AND p.outcome = 'refused'),
	EXISTS (SELECT 1 FROM brant_evd.mail_report r WHERE r.tenant_id = m.tenant_id AND r.company_id = m.company_id AND r.message_id = m.message_id), ` + filingColumns

const fromMessage = ` FROM brant_evd.mail_message m JOIN brant_evd.mail_filing f
	ON f.tenant_id = m.tenant_id AND f.company_id = m.company_id AND f.message_id = m.message_id AND f.version = m.row_version`

func scanMessage(row pgx.Row) (*MailMessage, error) {
	var m MailMessage
	var stated *time.Time
	var o mailmessage.Object
	err := row.Scan(append([]any{&m.ID, &m.AccountRef, &m.ContentSHA256, &m.HeaderID, &m.Size, &m.ReceivedAt, &stated, &m.InReplyTo, &m.References,
		&m.From, &m.To, &m.Cc, &m.Subject, &m.FromHTML, &m.TextNote, &m.Authentication, &m.AnswersMailID, &m.ArchivedAt, &m.OwnerActor, &m.OwnerTeam,
		&m.Archived, &m.Refused, &m.Reported}, filingTargets(&m.Filing, &o)...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if stated != nil {
		m.StatedAt = *stated
	}
	if o.ID != "" {
		m.Filing.Object = &o
	}
	return &m, nil
}

// MailMessageByID returns the message id, or nil. A caller that files it asks for the lock.
func MailMessageByID(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string, lock bool) (*MailMessage, error) {
	q := `SELECT ` + messageColumns + fromMessage + ` WHERE m.tenant_id = $1 AND m.company_id = $2 AND m.message_id = $3`
	if lock {
		q += ` FOR UPDATE OF m`
	}
	return scanMessage(exec.QueryRow(ctx, q, string(scope.Tenant), string(scope.Company), id))
}

// MailMessageByContent returns the message of an account that says exactly what contentSHA256 is
// the hash of, or nil.
func MailMessageByContent(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, accountRef, contentSHA256 string) (*MailMessage, error) {
	return scanMessage(exec.QueryRow(ctx, `SELECT `+messageColumns+fromMessage+`
		WHERE m.tenant_id = $1 AND m.company_id = $2 AND m.account_ref = $3 AND m.content_sha256 = $4`,
		string(scope.Tenant), string(scope.Company), accountRef, contentSHA256))
}

// MailMessageFilter narrows a list of messages; an empty member does not narrow. Sender is in lower
// case.
type MailMessageFilter struct {
	Status, CustomerID, ObjectType, ObjectID, Sender, Search string
	From, Until                                              *time.Time
}

// ListMailMessages returns the messages of the scope the caller sees, in (received_at, message_id)
// descending order, without locks: by mail_message_listing, or by the index of a status, a customer
// or an object.
func ListMailMessages(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f MailMessageFilter, s listquery.Sight) ([]MailMessage, error) {
	var w listquery.Where
	w.Scope("m", scope)
	for _, x := range []struct{ column, value string }{{"m.status", f.Status}, {"m.customer_id", f.CustomerID}, {"m.object_type", f.ObjectType},
		{"m.object_id", f.ObjectID}} {
		if x.value != "" {
			w.Add(x.column + " = " + w.Arg(x.value))
		}
	}
	if f.Sender != "" {
		w.Add("EXISTS (SELECT 1 FROM jsonb_array_elements(m.from_list) a WHERE lower(a ->> 'address') = " + w.Arg(f.Sender) + ")")
	}
	if f.From != nil {
		w.Add("m.received_at >= " + w.Arg(*f.From))
	}
	if f.Until != nil {
		w.Add("m.received_at < " + w.Arg(*f.Until))
	}
	if f.Search != "" {
		w.Contains(f.Search, "m.subject", "m.sender")
	}
	w.Sees(s, "m.owner_actor_id", "m.owner_team_id")
	w.After(s, "m.received_at", "m.message_id")
	rows, err := exec.Query(ctx, `SELECT `+messageColumns+fromMessage+` WHERE `+w.SQL()+`
		ORDER BY m.received_at DESC, m.message_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (MailMessage, error) {
		m, err := scanMessage(row)
		if err != nil {
			return MailMessage{}, err
		}
		return *m, nil
	})
}

// list returns l as a value jsonb and text[] columns that hold a list accept: an empty one, never null.
func list[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

// InsertMailMessage stores a message as it was archived with its first filing. sender is what a
// list finds it by.
func InsertMailMessage(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, m MailMessage) error {
	var stated *time.Time
	if !m.StatedAt.IsZero() {
		stated = &m.StatedAt
	}
	objectType, objectID := filedObject(m.Filing)
	from := m.Sender()
	sender := from.Address
	if from.Name != "" {
		sender = from.Name + " <" + from.Address + ">"
	}
	_, err := exec.Exec(ctx, `INSERT INTO brant_evd.mail_message (tenant_id, company_id, message_id, account_ref, content_sha256, header_id, size_bytes,
		received_at, stated_date, in_reply_to, reference_ids, sender, from_list, to_list, cc_list, subject, from_html, text_note, authentication,
		answers_mail_id, archived_at, status, customer_id, object_type, object_id, row_version, owner_actor_id, owner_team_id, updated_at)
		VALUES ($1, $2, $3, $4, $5, nullif($6, ''), $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, nullif($20, ''), $21, $22,
		nullif($23, ''), nullif($24, ''), nullif($25, ''), $26, $27, nullif($28, ''), $21)`,
		string(scope.Tenant), string(scope.Company), m.ID, m.AccountRef, m.ContentSHA256, m.HeaderID, m.Size, m.ReceivedAt, stated,
		list(m.InReplyTo), list(m.References), sender, list(m.From), list(m.To), list(m.Cc), m.Subject, m.FromHTML, m.TextNote, m.Authentication,
		m.AnswersMailID, m.ArchivedAt, m.Filing.Status, m.Filing.CustomerID, objectType, objectID, m.Filing.Version, m.OwnerActor, m.OwnerTeam)
	if err != nil {
		return err
	}
	return insertMailFiling(ctx, exec, scope, m.ID, m.Filing)
}

// UpdateMailFiling files the message anew: m.Filing, with the owner it has from now on.
func UpdateMailFiling(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, m MailMessage) error {
	objectType, objectID := filedObject(m.Filing)
	_, err := exec.Exec(ctx, `UPDATE brant_evd.mail_message SET status = $4, customer_id = nullif($5, ''), object_type = nullif($6, ''),
		object_id = nullif($7, ''), row_version = $8, owner_actor_id = $9, owner_team_id = nullif($10, ''), updated_at = $11
		WHERE tenant_id = $1 AND company_id = $2 AND message_id = $3`,
		string(scope.Tenant), string(scope.Company), m.ID, m.Filing.Status, m.Filing.CustomerID, objectType, objectID, m.Filing.Version, m.OwnerActor,
		m.OwnerTeam, m.Filing.At)
	if err != nil {
		return err
	}
	return insertMailFiling(ctx, exec, scope, m.ID, m.Filing)
}

func filedObject(f MailFiling) (objectType, objectID string) {
	if f.Object == nil {
		return "", ""
	}
	return f.Object.Type, f.Object.ID
}

func insertMailFiling(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID string, f MailFiling) error {
	var o mailmessage.Object
	if f.Object != nil {
		o = *f.Object
	}
	_, err := exec.Exec(ctx, `INSERT INTO brant_evd.mail_filing (tenant_id, company_id, message_id, version, status, basis, customer_id, contact_id,
		object_type, object_id, object_revision, object_number, reason, filed_by_kind, filed_by_id, filed_epoch, filed_at)
		VALUES ($1, $2, $3, $4, $5, nullif($6, ''), nullif($7, ''), nullif($8, ''), nullif($9, ''), nullif($10, ''), nullif($11::bigint, 0), nullif($12, ''),
		nullif($13, ''), $14, $15, $16, $17)`,
		string(scope.Tenant), string(scope.Company), messageID, f.Version, f.Status, f.Basis, f.CustomerID, f.ContactID, o.Type, o.ID, o.Revision,
		o.Number, f.Reason, string(f.By.Kind), f.By.ID, f.Epoch, f.At)
	return err
}

// MailFilings returns every filing of a message, the first one first.
func MailFilings(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID string) ([]MailFiling, error) {
	rows, err := exec.Query(ctx, `SELECT `+filingColumns+` FROM brant_evd.mail_filing f
		WHERE f.tenant_id = $1 AND f.company_id = $2 AND f.message_id = $3 ORDER BY f.version`, string(scope.Tenant), string(scope.Company), messageID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (MailFiling, error) {
		var f MailFiling
		var o mailmessage.Object
		err := row.Scan(filingTargets(&f, &o)...)
		if o.ID != "" {
			f.Object = &o
		}
		return f, err
	})
}

// MailPart is a part of a message and what became of it: a source, a file, or refused with a reason.
// Registered says this message's archive registered the source or the file.
type MailPart struct {
	Kind         string
	Path         string
	Name         string
	DeclaredType string
	Type         string
	Size         int64
	Reason       string
	Detail       string
	SourceID     string
	FileID       string
	Registered   bool
}

// InsertMailParts stores the parts of a message in their order.
func InsertMailParts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID string, parts []MailPart) error {
	for i, p := range parts {
		outcome := "archived"
		if p.Reason != "" {
			outcome = "refused"
		}
		if _, err := exec.Exec(ctx, `INSERT INTO brant_evd.mail_part (tenant_id, company_id, message_id, seq, kind, part_path, name, declared_type,
			content_type, size_bytes, outcome, reason, detail, source_id, file_id, registered)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, nullif($12, ''), nullif($13, ''), nullif($14, ''), nullif($15, ''), $16)`,
			string(scope.Tenant), string(scope.Company), messageID, i+1, p.Kind, p.Path, p.Name, p.DeclaredType, p.Type, p.Size, outcome, p.Reason,
			p.Detail, p.SourceID, p.FileID, p.Registered); err != nil {
			return err
		}
	}
	return nil
}

// MailParts returns the parts of a message in their order.
func MailParts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID string) ([]MailPart, error) {
	rows, err := exec.Query(ctx, `SELECT kind, part_path, name, declared_type, content_type, size_bytes, coalesce(reason, ''), coalesce(detail, ''),
		coalesce(source_id, ''), coalesce(file_id, ''), registered FROM brant_evd.mail_part
		WHERE tenant_id = $1 AND company_id = $2 AND message_id = $3 ORDER BY seq`, string(scope.Tenant), string(scope.Company), messageID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (MailPart, error) {
		var p MailPart
		err := row.Scan(&p.Kind, &p.Path, &p.Name, &p.DeclaredType, &p.Type, &p.Size, &p.Reason, &p.Detail, &p.SourceID, &p.FileID, &p.Registered)
		return p, err
	})
}

// MailText returns the text of a message as it is archived, "" when it has none or it was refused.
func MailText(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID string) (string, error) {
	var text string
	err := exec.QueryRow(ctx, `SELECT c.content_text FROM brant_evd.mail_part p
		JOIN brant_evd.source_origin o ON o.tenant_id = p.tenant_id AND o.company_id = p.company_id AND o.origin_id = p.source_id
		JOIN brant_evd.source_content c ON c.tenant_id = o.tenant_id AND c.company_id = o.company_id AND c.content_id = o.content_id
		WHERE p.tenant_id = $1 AND p.company_id = $2 AND p.message_id = $3 AND p.kind = 'body'`,
		string(scope.Tenant), string(scope.Company), messageID).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return text, err
}

// InsertRawMail stores a message as the server gave it.
func InsertRawMail(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID, sha256 string, content []byte) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_evd.mail_message_raw (tenant_id, company_id, message_id, sha256, content) VALUES ($1, $2, $3, $4, $5)`,
		string(scope.Tenant), string(scope.Company), messageID, sha256, content)
	return err
}

// RawMail returns a message as the server gave it with its SHA-256, "" for one that is not kept;
// withContent also reads the bytes.
func RawMail(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID string, withContent bool) (sha256 string, content []byte, err error) {
	column := "NULL::bytea"
	if withContent {
		column = "content"
	}
	err = exec.QueryRow(ctx, `SELECT sha256, `+column+` FROM brant_evd.mail_message_raw WHERE tenant_id = $1 AND company_id = $2 AND message_id = $3`,
		string(scope.Tenant), string(scope.Company), messageID).Scan(&sha256, &content)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil
	}
	return sha256, content, err
}

// InsertMailReports stores what the message messageID reports of a mail of ours, by recipient.
func InsertMailReports(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID string, reports []api.MailReport) error {
	for i, r := range reports {
		if _, err := exec.Exec(ctx, `INSERT INTO brant_evd.mail_report (tenant_id, company_id, message_id, seq, mail_id, recipient, action, status_code,
			detail, reported_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, string(scope.Tenant), string(scope.Company), messageID, i+1,
			r.MailID, r.Recipient, r.Action, r.StatusCode, r.Detail, r.ReportedAt); err != nil {
			return err
		}
	}
	return nil
}

// MailReports returns the reports that stand in the message messageID, or, with mailID, those on
// that mail of ours, in the order they came.
func MailReports(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, messageID, mailID string) ([]api.MailReport, error) {
	rows, err := exec.Query(ctx, `SELECT message_id, mail_id, recipient, action, status_code, detail, reported_at FROM brant_evd.mail_report
		WHERE tenant_id = $1 AND company_id = $2 AND ($3 = '' OR message_id = $3) AND ($4 = '' OR mail_id = $4)
		ORDER BY reported_at, message_id, seq`, string(scope.Tenant), string(scope.Company), messageID, mailID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.MailReport, error) {
		var r api.MailReport
		err := row.Scan(&r.MessageID, &r.MailID, &r.Recipient, &r.Action, &r.StatusCode, &r.Detail, &r.ReportedAt)
		return r, err
	})
}

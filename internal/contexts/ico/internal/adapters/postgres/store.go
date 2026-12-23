// Package postgres stores ICO's copies in schema brant_ico, on the executor of ICO's own transaction, which is bound to
// one company.
package postgres

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Schema is ICO's schema.
const Schema = "brant_ico"

// table is a table whose rows are written whole: its fixed columns, the key first, and those that change.
type table struct {
	name           string
	fixed, mutable []string
}

var (
	counterparts = table{"counterpart", []string{"counterpart_company_id"},
		[]string{"row_version", "version", "state", "party_id", "side", "their_state", "their_side", "sent", "received", "updated_at"}}
	agreements = table{"agreement", []string{"agreement_id", "counterpart_company_id", "side"},
		[]string{"row_version", "state", "version", "number", "currency", "price_rule", "valid_from", "valid_until", "ends_at", "waiting_version", "to_sign", "updated_at"}}
	orders = table{"internal_order", []string{"internal_order_id", "counterpart_company_id", "side", "agreement_id", "external_order_id", "currency", "minor_units"},
		[]string{"row_version", "state", "order_id", "total_minor", "version", "current_version", "waiting_version", "seller_binding", "buyer_binding", "cancel_requested",
			"updated_at"}}
	bindings    = table{"binding", []string{"internal_order_id"}, []string{"row_version", "party_id", "facts", "updated_at"}}
	settlements = table{"internal_settlement", []string{"internal_order_id", "accepted_at", "group_currency", "group_minor_units"},
		[]string{"state", "internal_sale_minor", "internal_purchase_minor", "differences", "accepted_until", "revenue_minor", "buyer_costs_minor",
			"seller_costs_minor", "held_minor", "unrealised_minor", "margin_minor", "open", "updated_at"}}
)

// save writes a row of t: a new one, or the columns that change of the one there is, whose row_version is then one less
// than the new row's. Of two first versions the second is a unique violation. values are those of the fixed columns and
// then of the others.
func (t table) save(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, values ...any) error {
	columns := slices.Concat([]string{"tenant_id", "company_id"}, t.fixed, t.mutable)
	places, sets := make([]string, len(columns)), make([]string, len(t.mutable))
	for i := range columns {
		places[i] = "$" + strconv.Itoa(i+1)
	}
	for i, c := range t.mutable {
		sets[i] = c + " = excluded." + c
	}
	sql := "INSERT INTO " + Schema + "." + t.name + " (" + strings.Join(columns, ", ") + ") VALUES (" + strings.Join(places, ", ") + ")"
	version, versioned := values[len(t.fixed)].(int64)
	if !versioned || version > 1 {
		sql += " ON CONFLICT (tenant_id, company_id, " + t.fixed[0] + ") DO UPDATE SET " + strings.Join(sets, ", ")
	}
	if versioned && version > 1 {
		sql += " WHERE " + t.name + ".row_version = excluded.row_version - 1"
	}
	tag, err := exec.Exec(ctx, sql, append([]any{string(scope.Tenant), string(scope.Company)}, values...)...)
	if err == nil && tag.RowsAffected() != 1 {
		err = fmt.Errorf("ico: %s %v is not the version read", t.name, values[0])
	}
	return err
}

// null is s, NULL when it is empty.
func null(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// query reads rows of the company as R, whose fields are the columns selected.
func query[R any](ctx context.Context, exec bentopg.Executor, scope kernel.Scope, sql string, args ...any) ([]R, error) {
	rows, err := exec.Query(ctx, sql, append([]any{string(scope.Tenant), string(scope.Company)}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[R])
}

// one reads the row of the company, nil when there is none.
func one[R any](ctx context.Context, exec bentopg.Executor, scope kernel.Scope, sql string, args ...any) (*R, error) {
	rows, err := query[R](ctx, exec, scope, sql, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// names reads one text column.
func names(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, sql string, args ...any) ([]string, error) {
	rows, err := exec.Query(ctx, sql, append([]any{string(scope.Tenant), string(scope.Company)}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Counterpart is a registration and the channel to it.
type Counterpart struct {
	Company    string
	RowVersion int64 // 0 before it is saved
	Version    int64
	State      string
	PartyID    string
	Side       string
	TheirState string
	TheirSide  string
	Sent       int64
	Received   int64
	UpdatedAt  time.Time
}

const counterpartColumns = `counterpart_company_id, row_version, version, state, party_id, side, coalesce(their_state, ''),
	coalesce(their_side, ''), sent, received, updated_at`

// LoadCounterpart reads the registration of company, nil when there is none.
func LoadCounterpart(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, company string) (*Counterpart, error) {
	return one[Counterpart](ctx, exec, scope, `SELECT `+counterpartColumns+` FROM brant_ico.counterpart
		WHERE tenant_id = $1 AND company_id = $2 AND counterpart_company_id = $3`, company)
}

// LockCounterparts locks the registrations of companies FOR UPDATE, in the order of their IDs.
func LockCounterparts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, companies []string) (map[string]*Counterpart, error) {
	rows, err := query[Counterpart](ctx, exec, scope, `SELECT `+counterpartColumns+` FROM brant_ico.counterpart
		WHERE tenant_id = $1 AND company_id = $2 AND counterpart_company_id = ANY ($3) ORDER BY counterpart_company_id COLLATE "C" FOR UPDATE`, companies)
	out := make(map[string]*Counterpart, len(rows))
	for i := range rows {
		out[rows[i].Company] = &rows[i]
	}
	return out, err
}

// SaveCounterpart writes c as its next version.
func SaveCounterpart(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, c *Counterpart) error {
	c.RowVersion++
	return counterparts.save(ctx, exec, scope, c.Company, c.RowVersion, c.Version, c.State, c.PartyID, c.Side, null(c.TheirState), null(c.TheirSide),
		c.Sent, c.Received, c.UpdatedAt)
}

// Registration is one change of a registration.
type Registration struct {
	Version      int64
	State        string
	PartyID      string
	PartyVersion int64
	Side         string
	EvidenceIDs  []string
	Reason       string
	ByKind       string
	ByID         string
	Epoch        int64
	At           time.Time
}

// AddRegistration adds change r to the history of company's registration.
func AddRegistration(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, company string, r Registration) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_ico.counterpart_version (tenant_id, company_id, counterpart_company_id, version, state, party_id,
		party_version, side, evidence_ids, reason, by_kind, by_id, epoch, at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
		string(scope.Tenant), string(scope.Company), company, r.Version, r.State, r.PartyID, r.PartyVersion, r.Side, r.EvidenceIDs, null(r.Reason),
		r.ByKind, r.ByID, r.Epoch, r.At)
	return err
}

// Registrations reads the history of company's registration.
func Registrations(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, company string) ([]Registration, error) {
	return query[Registration](ctx, exec, scope, `SELECT version, state, party_id, party_version, side, evidence_ids, coalesce(reason, ''), by_kind, by_id,
		epoch, at FROM brant_ico.counterpart_version WHERE tenant_id = $1 AND company_id = $2 AND counterpart_company_id = $3 ORDER BY version`, company)
}

// Message is a message of the channel as this company holds it. Kept, of its own only, is what it keeps to itself of it.
// Position orders the messages of both directions.
type Message struct {
	ID            string
	Counterpart   string
	Sequence      int64
	Position      int64
	Kind          string
	ObjectID      string
	Content       string
	SHA256        string
	Kept          []byte
	SealedByKind  string
	SealedByID    string
	SealedAt      time.Time
	RowVersion    int64
	State         string
	Attempts      int64
	RefusalCode   string
	RefusalReason string
	UpdatedAt     time.Time
}

// States of an outgoing message, and that of every incoming one.
const (
	Sealed    = "sealed"
	Delivered = "delivered"
	Refused   = "refused"
	Received  = "received"
)

const (
	messageHead     = `message_id, counterpart_company_id, sequence, position, kind, object_id, content, content_sha256`
	outgoingColumns = messageHead + `, kept, sealed_by_kind, sealed_by_id, sealed_at, row_version, state, attempts, coalesce(refusal_code, ''),
	coalesce(refusal_reason, ''), updated_at`
	incomingColumns = messageHead + `, NULL::jsonb, sealed_by_kind, sealed_by_id, sealed_at, 1::bigint, 'received', 1::bigint, '', '', received_at`
)

// AddOutgoing adds a message this company sealed.
func AddOutgoing(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, m Message) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_ico.outgoing_message (tenant_id, company_id, message_id, counterpart_company_id, sequence, position,
		kind, object_id, content, content_sha256, kept, sealed_by_kind, sealed_by_id, sealed_at, row_version, state, attempts, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, 1, 'sealed', 0, $14)`, string(scope.Tenant), string(scope.Company), m.ID,
		m.Counterpart, m.Sequence, m.Position, m.Kind, m.ObjectID, m.Content, m.SHA256, m.Kept, m.SealedByKind, m.SealedByID, m.SealedAt)
	return err
}

// AddIncoming adds a message this company received at at.
func AddIncoming(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, m Message, at time.Time) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_ico.incoming_message (tenant_id, company_id, message_id, counterpart_company_id, sequence, position,
		kind, object_id, content, content_sha256, sealed_by_kind, sealed_by_id, sealed_at, received_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`, string(scope.Tenant), string(scope.Company), m.ID, m.Counterpart,
		m.Sequence, m.Position, m.Kind, m.ObjectID, m.Content, m.SHA256, m.SealedByKind, m.SealedByID, m.SealedAt, at)
	return err
}

// Messages reads the messages about object objectID in the order this company took them.
func Messages(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, objectID string) ([]Message, error) {
	return query[Message](ctx, exec, scope, `SELECT `+outgoingColumns+` FROM brant_ico.outgoing_message
		WHERE tenant_id = $1 AND company_id = $2 AND object_id = $3 UNION ALL SELECT `+incomingColumns+` FROM brant_ico.incoming_message
		WHERE tenant_id = $1 AND company_id = $2 AND object_id = $3 ORDER BY 4`, objectID)
}

// NextOutgoing reads the first message to company that is not delivered, nil when all are.
func NextOutgoing(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, company string) (*Message, error) {
	return one[Message](ctx, exec, scope, `SELECT `+outgoingColumns+` FROM brant_ico.outgoing_message WHERE tenant_id = $1 AND company_id = $2
		AND counterpart_company_id = $3 AND state <> 'delivered' ORDER BY sequence LIMIT 1`, company)
}

// LockOutgoing reads message id of this company and locks it, nil when there is none.
func LockOutgoing(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) (*Message, error) {
	return one[Message](ctx, exec, scope, `SELECT `+outgoingColumns+` FROM brant_ico.outgoing_message WHERE tenant_id = $1 AND company_id = $2
		AND message_id = $3 FOR UPDATE`, id)
}

// LoadIncoming reads the received message id, nil when there is none.
func LoadIncoming(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) (*Message, error) {
	return one[Message](ctx, exec, scope, `SELECT `+incomingColumns+` FROM brant_ico.incoming_message WHERE tenant_id = $1 AND company_id = $2
		AND message_id = $3`, id)
}

// SettleOutgoing writes the delivery of m, one attempt more, as its next version.
func SettleOutgoing(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, m *Message) error {
	m.RowVersion, m.Attempts = m.RowVersion+1, m.Attempts+1
	_, err := exec.Exec(ctx, `UPDATE brant_ico.outgoing_message SET row_version = $4, state = $5, attempts = $6, refusal_code = $7, refusal_reason = $8,
		updated_at = $9 WHERE tenant_id = $1 AND company_id = $2 AND message_id = $3`, string(scope.Tenant), string(scope.Company), m.ID, m.RowVersion,
		m.State, m.Attempts, null(m.RefusalCode), null(m.RefusalReason), m.UpdatedAt)
	return err
}

// Agreement is what lists read of an agreement. Waiting is its latest version while it waits for a signature, 0 when none
// does; ToSign is whether it waits for this company's.
type Agreement struct {
	ID          string
	Counterpart string
	Side        string
	RowVersion  int64 // 0 before it is saved
	State       string
	Version     int64
	Number      string
	Currency    string
	PriceRule   string
	ValidFrom   time.Time
	ValidUntil  time.Time
	EndsAt      *time.Time
	Waiting     int64
	ToSign      bool
	UpdatedAt   time.Time
}

// LoadAgreement reads agreement id, nil when there is none.
func LoadAgreement(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) (*Agreement, error) {
	return one[Agreement](ctx, exec, scope, `SELECT agreement_id, counterpart_company_id, side, row_version, state, version, number, currency, price_rule,
		valid_from, valid_until, ends_at, waiting_version, to_sign, updated_at FROM brant_ico.agreement WHERE tenant_id = $1 AND company_id = $2 AND agreement_id = $3`, id)
}

// AgreementsWith returns the IDs of the agreements with company in which this company does side.
func AgreementsWith(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, company, side string) ([]string, error) {
	return names(ctx, exec, scope, `SELECT agreement_id FROM brant_ico.agreement WHERE tenant_id = $1 AND company_id = $2
		AND counterpart_company_id = $3 AND side = $4 ORDER BY agreement_id`, company, side)
}

// SaveAgreement writes a as its next version.
func SaveAgreement(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, a *Agreement) error {
	a.RowVersion++
	return agreements.save(ctx, exec, scope, a.ID, a.Counterpart, a.Side, a.RowVersion, a.State, a.Version, a.Number, a.Currency, a.PriceRule, a.ValidFrom,
		a.ValidUntil, a.EndsAt, a.Waiting, a.ToSign, a.UpdatedAt)
}

// Order is what lists read of an internal order; see migrations ico/000001 and ico/000002 for each column.
type Order struct {
	ID              string
	Counterpart     string
	Side            string
	AgreementID     string
	ExternalOrderID string
	Currency        string
	MinorUnits      int
	RowVersion      int64 // 0 before it is saved
	State           string
	OrderID         string
	TotalMinor      string
	Version         int64
	Current         int64
	Waiting         int64
	SellerBinding   string
	BuyerBinding    string
	CancelRequested bool
	UpdatedAt       time.Time
}

// LoadOrder reads internal order id, nil when there is none.
func LoadOrder(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) (*Order, error) {
	return one[Order](ctx, exec, scope, `SELECT internal_order_id, counterpart_company_id, side, agreement_id, external_order_id, currency, minor_units,
		row_version, state, coalesce(order_id, ''), total_minor::text, version, current_version, waiting_version, coalesce(seller_binding, ''),
		coalesce(buyer_binding, ''), cancel_requested, updated_at FROM brant_ico.internal_order WHERE tenant_id = $1 AND company_id = $2 AND internal_order_id = $3`, id)
}

// SaveOrder writes o as its next version.
func SaveOrder(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, o *Order) error {
	o.RowVersion++
	return orders.save(ctx, exec, scope, o.ID, o.Counterpart, o.Side, o.AgreementID, o.ExternalOrderID, o.Currency, o.MinorUnits, o.RowVersion, o.State,
		null(o.OrderID), o.TotalMinor, o.Version, o.Current, o.Waiting, null(o.SellerBinding), null(o.BuyerBinding), o.CancelRequested, o.UpdatedAt)
}

// LockExternalOrder locks what this company's internal orders hold of its external order orderID.
func LockExternalOrder(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, orderID string) error {
	t, c := string(scope.Tenant), string(scope.Company)
	if _, err := exec.Exec(ctx, `INSERT INTO brant_ico.external_order (tenant_id, company_id, order_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		t, c, orderID); err != nil {
		return err
	}
	_, err := exec.Exec(ctx, `SELECT 1 FROM brant_ico.external_order WHERE tenant_id = $1 AND company_id = $2 AND order_id = $3 FOR UPDATE`, t, c, orderID)
	return err
}

// OrdersOn returns the IDs of the buyer's internal orders on external order orderID.
func OrdersOn(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, orderID string) ([]string, error) {
	return names(ctx, exec, scope, `SELECT internal_order_id FROM brant_ico.internal_order WHERE tenant_id = $1 AND company_id = $2
		AND external_order_id = $3 AND side = 'buys' ORDER BY internal_order_id`, orderID)
}

// CounterpartsOn returns the sellers of the buyer's internal orders on external order orderID.
func CounterpartsOn(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, orderID string) ([]string, error) {
	return names(ctx, exec, scope, `SELECT DISTINCT counterpart_company_id FROM brant_ico.internal_order WHERE tenant_id = $1 AND company_id = $2
		AND external_order_id = $3 AND side = 'buys'`, orderID)
}

// Binding is this company's own documents of an internal order: the party they are compared with and the facts read of
// them last (internalorder.Facts in JSON).
type Binding struct {
	InternalOrderID string
	RowVersion      int64 // 0 before it is saved
	PartyID         string
	Facts           []byte
}

// LoadBinding reads the binding of internal order id, nil when this company bound nothing.
func LoadBinding(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) (*Binding, error) {
	return one[Binding](ctx, exec, scope, `SELECT internal_order_id, row_version, party_id, facts FROM brant_ico.binding WHERE tenant_id = $1
		AND company_id = $2 AND internal_order_id = $3`, id)
}

// SaveBinding writes b as its next version.
func SaveBinding(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, b *Binding, at time.Time) error {
	b.RowVersion++
	return bindings.save(ctx, exec, scope, b.InternalOrderID, b.RowVersion, b.PartyID, b.Facts, at)
}

// BindDocuments makes refs the documents of internal order id; one of another internal order is a unique violation.
func BindDocuments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string, refs []internalorder.DocumentRef) error {
	t, c := string(scope.Tenant), string(scope.Company)
	kinds, documents := make([]string, len(refs)), make([]string, len(refs))
	for i, r := range refs {
		kinds[i], documents[i] = r.Kind, r.ID
	}
	if _, err := exec.Exec(ctx, `UPDATE brant_ico.bound_document d SET standing = false WHERE tenant_id = $1 AND company_id = $2 AND internal_order_id = $3
		AND standing AND NOT EXISTS (SELECT 1 FROM unnest($4::text[], $5::text[]) AS r (kind, document_id)
			WHERE r.kind = d.kind AND r.document_id = d.document_id)`, t, c, id, kinds, documents); err != nil {
		return err
	}
	_, err := exec.Exec(ctx, `INSERT INTO brant_ico.bound_document (tenant_id, company_id, internal_order_id, kind, document_id, standing)
		SELECT $1, $2, $3, kind, document_id, true FROM unnest($4::text[], $5::text[]) AS r (kind, document_id)
		ON CONFLICT (tenant_id, company_id, internal_order_id, kind, document_id) DO UPDATE SET standing = true`, t, c, id, kinds, documents)
	return err
}

// BoundTo returns the internal order document id of kind is bound to, "" for none.
func BoundTo(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, kind, id string) (string, error) {
	got, err := names(ctx, exec, scope, `SELECT internal_order_id FROM brant_ico.bound_document WHERE tenant_id = $1 AND company_id = $2 AND kind = $3
		AND document_id = $4 AND standing`, kind, id)
	if err != nil || len(got) == 0 {
		return "", err
	}
	return got[0], nil
}

// Settlement is what lists read of the settlement of an internal order and of the group's margin on it. An amount that
// is not known is nil.
type Settlement struct {
	InternalOrderID  string
	AcceptedAt       time.Time
	GroupCurrency    string
	GroupMinorUnits  int
	State            string
	InternalSale     *string
	InternalPurchase *string
	Differences      int
	AcceptedUntil    *time.Time
	Revenue          *string
	BuyerCosts       *string
	SellerCosts      *string
	Held             *string
	Unrealised       *string
	Margin           *string
	Open             []string
	UpdatedAt        time.Time
}

// SaveSettlement writes s.
func SaveSettlement(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, s Settlement) error {
	return settlements.save(ctx, exec, scope, s.InternalOrderID, s.AcceptedAt, s.GroupCurrency, s.GroupMinorUnits, s.State, s.InternalSale,
		s.InternalPurchase, s.Differences, s.AcceptedUntil, s.Revenue, s.BuyerCosts, s.SellerCosts, s.Held, s.Unrealised, s.Margin, s.Open, s.UpdatedAt)
}

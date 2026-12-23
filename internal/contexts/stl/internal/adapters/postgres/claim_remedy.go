package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// RemedySettlement is one approved remedy STL has settled, by credit note or by refund.
type RemedySettlement struct {
	ClaimID      string
	RemedyID     string
	Kind         string
	SettlementID string
	OrderID      string
	AmountMinor  int64
	Currency     string
	RecordedAt   time.Time
}

// InsertRemedySettlement inserts the uniqueness row. A second insert of the same remedy is a
// unique violation (23505).
func InsertRemedySettlement(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, row RemedySettlement) error {
	t, c := ts(scope)
	_, err := exec.Exec(ctx, `INSERT INTO brant_stl.claim_remedy_settlement (tenant_id, company_id, claim_id, remedy_id, kind,
		settlement_id, order_id, amount_minor, currency, recorded_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		t, c, row.ClaimID, row.RemedyID, row.Kind, row.SettlementID, row.OrderID, row.AmountMinor, row.Currency, row.RecordedAt)
	return err
}

// RemedySettled reports whether remedy remedyID of claim claimID is settled already, without a lock (S7-12
// batch 4: a refund's preparation judges it on STL's own row before it asks for a number; two settlements at
// once still meet at the primary key).
func RemedySettled(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, claimID, remedyID string) (bool, error) {
	t, c := ts(scope)
	var settled bool
	err := exec.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM brant_stl.claim_remedy_settlement WHERE tenant_id = $1 AND company_id = $2
		AND claim_id = $3 AND remedy_id = $4)`, t, c, claimID, remedyID).Scan(&settled)
	return settled, err
}

// RemedyOf returns the claim and the remedy that settlement settlementID of kind settles, empty when it settles none.
func RemedyOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, kind, settlementID string) (claimID, remedyID string, err error) {
	t, c := ts(scope)
	err = exec.QueryRow(ctx, `SELECT claim_id, remedy_id FROM brant_stl.claim_remedy_settlement WHERE tenant_id = $1 AND company_id = $2
		AND settlement_id = $3 AND kind = $4`, t, c, settlementID, kind).Scan(&claimID, &remedyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return claimID, remedyID, err
}

// UniqueViolation reports a primary-key collision.
func UniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

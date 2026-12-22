package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/crm/api"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ListLeads returns the leads of the scope the caller sees, in (created_at, lead_id) descending order (index
// lead_listing, 000002), without locks.
func ListLeads(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.LeadListQuery, s listquery.Sight) ([]api.LeadSummary, error) {
	var w listquery.Where
	w.Scope("", scope)
	w.Is("status", q.Status)
	w.Is("owner_actor_id", q.OwnerID)
	w.Contains(q.Search, "lead_id", "company_name", "contact_name")
	w.Sees(s, "owner_actor_id", "owner_team_id")
	return listquery.Rows(ctx, exec, &w, s, `lead_id, source_channel, company_name, contact_name, status, row_version, owner_actor_id, created_at`,
		`brant_crm.lead`, "created_at", "lead_id", func(row pgx.CollectableRow) (api.LeadSummary, error) {
			var l api.LeadSummary
			err := row.Scan(&l.LeadID, &l.SourceChannel, &l.CompanyName, &l.ContactName, &l.Status, &l.RowVersion, &l.OwnerActorID,
				listquery.At(&l.CapturedAt))
			return l, err
		})
}

// ListOpportunities returns the opportunities of the scope the caller sees, in (updated_at, opportunity_id) descending
// order (index opportunity_listing), without locks; the lead and the customer are found through opportunity_of_lead
// and opportunity_of_customer (000002).
func ListOpportunities(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.OpportunityListQuery, s listquery.Sight) ([]api.OpportunitySummary, error) {
	var w listquery.Where
	w.Scope("", scope)
	w.Is("stage", q.Stage)
	w.Is("lead_id", q.LeadID)
	w.Is("customer_id", q.CustomerID)
	w.Is("owner_actor_id", q.OwnerID)
	w.Contains(q.Search, "opportunity_id", "title")
	w.Sees(s, "owner_actor_id", "owner_team_id")
	return listquery.Rows(ctx, exec, &w, s, `opportunity_id, coalesce(lead_id, ''), coalesce(customer_id, ''), title, stage,
		coalesce(expected_amount_minor, 0), coalesce(currency, ''), row_version, owner_actor_id, created_at, updated_at`,
		`brant_crm.opportunity`, "updated_at", "opportunity_id", func(row pgx.CollectableRow) (api.OpportunitySummary, error) {
			var o api.OpportunitySummary
			err := row.Scan(&o.OpportunityID, &o.LeadID, &o.CustomerID, &o.Title, &o.Stage, &o.ExpectedAmountMinor, &o.Currency, &o.RowVersion,
				&o.OwnerActorID, listquery.At(&o.CreatedAt), listquery.At(&o.UpdatedAt))
			return o, err
		})
}

// ListFollowUps returns the follow-ups of the opportunities the caller sees, in (recorded_at, follow_up_id) descending
// order (index follow_up_listing; those of one opportunity through follow_up_opportunity, 000001), without locks.
func ListFollowUps(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.FollowUpListQuery, s listquery.Sight) ([]api.FollowUpSummary, error) {
	var w listquery.Where
	w.Scope("f", scope)
	w.Is("f.opportunity_id", q.OpportunityID)
	w.Is("o.lead_id", q.LeadID)
	w.Sees(s, "o.owner_actor_id", "o.owner_team_id")
	return listquery.Rows(ctx, exec, &w, s, `f.follow_up_id, f.opportunity_id, o.title, f.summary, f.next_step, f.recorded_at`,
		`brant_crm.follow_up f JOIN brant_crm.opportunity o USING (tenant_id, company_id, opportunity_id)`, "f.recorded_at", "f.follow_up_id",
		func(row pgx.CollectableRow) (api.FollowUpSummary, error) {
			var f api.FollowUpSummary
			err := row.Scan(&f.FollowUpID, &f.OpportunityID, &f.OpportunityTitle, &f.Summary, &f.NextStep, listquery.At(&f.RecordedAt))
			return f, err
		})
}

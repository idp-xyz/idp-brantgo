package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists of CRM's leads, opportunities and follow-ups (S7-06; owner 2026-12-22), each audited under crm.read. A
// lead or an opportunity is in a page exactly when its read by ID shows it to the caller: its own owner within the
// caller's data scope. A follow-up is seen with its opportunity.
const (
	CommandListLeads         = "lead.list"
	CommandListOpportunities = "opportunity.list"
	CommandListFollowUps     = "follow_up.list"
)

// LeadStatuses are the statuses of a lead.
var LeadStatuses = []string{StatusCaptured}

// LeadListQuery asks for a page of leads, most recently captured first (a lead is never revised). OwnerID keeps the
// leads one actor captured; Search those whose ID, company or contact contains the text. After is the Next of the
// previous page, empty for the first; Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type LeadListQuery struct {
	Status  string
	OwnerID string
	Search  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q LeadListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Status, "/status", kernel.OneOf(LeadStatuses...)),
		kernel.Filter(q.OwnerID, "/owner_id", kernel.ValidIdentifier),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// LeadSummary is one lead of a list: LeadView without the summary.
type LeadSummary struct {
	LeadID        string
	SourceChannel string
	CompanyName   string
	ContactName   string
	Status        string `enum:"captured"`
	RowVersion    int64
	OwnerActorID  string
	CapturedAt    time.Time
}

// LeadPage is a page of a LeadListQuery. Next is the After of the following page, empty on the last.
type LeadPage struct {
	Leads []LeadSummary
	Next  string
}

// OpportunityListQuery asks for a page of opportunities, most recently changed first: an opportunity changes when its
// stage moves and when a follow-up is recorded. LeadID keeps those that came from one lead, CustomerID those of one
// customer, OwnerID those of one actor; Search those whose ID or title contains the text. DueBefore (YYYY-MM-DD) keeps
// those whose next step is due before that day; an opportunity that was lost or abandoned has nothing left to do and is
// not among them.
type OpportunityListQuery struct {
	Stage      string
	LeadID     string
	CustomerID string
	OwnerID    string
	DueBefore  string
	Search     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q OpportunityListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Stage, "/stage", kernel.OneOf(Stages...)),
		kernel.Filter(q.LeadID, "/lead_id", kernel.ValidIdentifier),
		kernel.Filter(q.CustomerID, "/customer_id", kernel.ValidIdentifier),
		kernel.Filter(q.OwnerID, "/owner_id", kernel.ValidIdentifier),
		kernel.Filter(q.DueBefore, "/due_before", day),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// OpportunitySummary is one opportunity of a list: OpportunityView with the next step of its latest follow-up in place
// of the follow-ups. NextStep is empty when there is no follow-up or the latest names no next step, NextStepDueOn when
// it gives no day. ExpectedAmountMinor is 0, and Currency empty, when no amount was stated.
type OpportunitySummary struct {
	OpportunityID       string
	LeadID              string
	CustomerID          string
	Title               string
	Stage               string `enum:"qualified,proposal,negotiation,won,lost,abandoned"`
	CloseReason         string
	ExpectedAmountMinor int64
	Currency            string
	NextStep            string
	NextStepDueOn       string
	RowVersion          int64
	OwnerActorID        string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// OpportunityPage is a page of an OpportunityListQuery. Next is the After of the following page, empty on the last.
type OpportunityPage struct {
	Opportunities []OpportunitySummary
	Next          string
}

// FollowUpListQuery asks for a page of follow-ups across opportunities, most recently recorded first. OpportunityID
// keeps those of one opportunity, LeadID those of the opportunities that came from one lead.
type FollowUpListQuery struct {
	LeadID        string
	OpportunityID string
	After         string
	Limit         int
}

// Validate checks the closed contract.
func (q FollowUpListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.LeadID, "/lead_id", kernel.ValidIdentifier),
		kernel.Filter(q.OpportunityID, "/opportunity_id", kernel.ValidIdentifier))
}

// FollowUpSummary is one follow-up of a list, with the opportunity it belongs to. RecordedByID and DueOn are as in
// FollowUpView.
type FollowUpSummary struct {
	FollowUpID       string
	OpportunityID    string
	OpportunityTitle string
	Summary          string
	NextStep         string
	DueOn            string
	RecordedByID     string
	RecordedAt       time.Time
}

// FollowUpPage is a page of a FollowUpListQuery. Next is the After of the following page, empty on the last.
type FollowUpPage struct {
	FollowUps []FollowUpSummary
	Next      string
}

// ListQueries is the lists of CRM.
type ListQueries interface {
	// ListLeads returns a page of the leads the caller sees, audited as lead.list.
	ListLeads(ctx context.Context, q LeadListQuery) (LeadPage, error)
	// ListOpportunities returns a page of the opportunities the caller sees, audited as opportunity.list.
	ListOpportunities(ctx context.Context, q OpportunityListQuery) (OpportunityPage, error)
	// ListFollowUps returns a page of the follow-ups of the opportunities the caller sees, audited as follow_up.list.
	ListFollowUps(ctx context.Context, q FollowUpListQuery) (FollowUpPage, error)
}

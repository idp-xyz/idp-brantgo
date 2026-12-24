package api

import (
	"context"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list queries (S7-06 read models): a page of the costing contexts, the cost scenarios, the
// cost snapshots or the cost BOMs the caller sees, most recently changed first
// (kernel.ListCursor), audited under cst.read. Each object is seen as its read by ID decides it
// (the owner of its root within the caller's data scope); the data scope is applied in the query.
// An entry states what the stored rows hold and computes nothing: whether a snapshot may be
// adopted now is cost_snapshot.query, which runs AdoptabilityGuard v1. A snapshot the caller sees
// and may not read is listed restricted (SnapshotSummary).

// Statuses a list query may name.
var (
	ContextListStatuses  = []string{StatusWorking, StatusActive, StatusSuperseded, StatusWithdrawn, StatusDiscarded}
	ScenarioListStatuses = []string{ScenarioDraft, ScenarioFrozen}
	CostBOMListStatuses  = []string{"draft", "verified", "withdrawn"}
)

// ContextListQuery asks for a page of costing contexts. Status is the status of the context's
// latest revision; RfqID is the customer RFQ that revision names. After is the Next of the
// previous page, empty for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type ContextListQuery struct {
	RfqID  string
	Status string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q ContextListQuery) Validate() error {
	switch {
	case q.RfqID != "" && !kernel.ValidIdentifier(q.RfqID):
		return schema("/rfq_id")
	case q.Status != "" && !slices.Contains(ContextListStatuses, q.Status):
		return schema("/status")
	}
	return paging(q.After, q.Limit)
}

// ContextSummary is one costing context of a list. Status, RfqID, ContextKind and Lines (the
// number of demand lines) are those of the latest revision (LastRevision), which a draft may still
// lack; ActiveRevision is the revision in force, 0 when none is.
type ContextSummary struct {
	ContextID      string
	RootVersion    int64
	LastRevision   int64
	Status         string `enum:"working,active,superseded,withdrawn,discarded"`
	ActiveRevision int64
	RfqID          string
	ContextKind    string `enum:"actual,what_if"`
	Lines          int
	OwnerActorID   string
	UpdatedAt      time.Time
}

// ContextPage is a page of a ContextListQuery. Next is the After of the following page, empty on the last.
type ContextPage struct {
	Contexts []ContextSummary
	Next     string
}

// ScenarioListQuery asks for a page of cost scenarios. ContextID narrows to the scenarios that
// name one costing context; RfqID to those whose costing context revision names one customer RFQ,
// when the caller sees that costing context.
type ScenarioListQuery struct {
	ContextID string
	RfqID     string
	Status    string
	After     string
	Limit     int
}

// Validate checks the closed contract.
func (q ScenarioListQuery) Validate() error {
	switch {
	case q.ContextID != "" && !kernel.ValidIdentifier(q.ContextID):
		return schema("/context_id")
	case q.RfqID != "" && !kernel.ValidIdentifier(q.RfqID):
		return schema("/rfq_id")
	case q.Status != "" && !slices.Contains(ScenarioListStatuses, q.Status):
		return schema("/status")
	}
	return paging(q.After, q.Limit)
}

// ScenarioSummary is one cost scenario of a list. ContextID and ContextRevision are the costing
// context revision its draft names (empty and 0 while it names none), SourcingMode and the cost
// BOM revision what an industry scenario states (empty and 0 for a generic one). RfqID is the
// customer RFQ that costing context revision names, empty when the caller does not see the
// costing context. LastEvaluation is the number of its latest evaluation, 0 for none; SnapshotID
// is the snapshot that froze it, empty while it is a draft.
type ScenarioSummary struct {
	ScenarioID      string
	RootVersion     int64
	Status          string `enum:"draft,frozen"`
	ContextID       string
	ContextRevision int64
	RfqID           string
	LastEvaluation  int64
	SourcingMode    string `enum:"full_package,cut_make_trim"`
	CostBomID       string
	CostBomRevision int64
	// FurtherCostBoms is how many further cost BOMs the scenario cites, one for each further style.
	FurtherCostBoms int
	SnapshotID      string
	OwnerActorID    string
	UpdatedAt       time.Time
}

// ScenarioPage is a page of a ScenarioListQuery. Next is the After of the following page, empty on the last.
type ScenarioPage struct {
	Scenarios []ScenarioSummary
	Next      string
}

// SnapshotListQuery asks for a page of cost snapshots, most recently frozen first (a snapshot
// never changes). RfqID narrows to the snapshots whose frozen costing context revision names one
// customer RFQ, when the caller sees that costing context; ScenarioID to the snapshot of one
// scenario.
type SnapshotListQuery struct {
	RfqID      string
	ScenarioID string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q SnapshotListQuery) Validate() error {
	switch {
	case q.RfqID != "" && !kernel.ValidIdentifier(q.RfqID):
		return schema("/rfq_id")
	case q.ScenarioID != "" && !kernel.ValidIdentifier(q.ScenarioID):
		return schema("/scenario_id")
	}
	return paging(q.After, q.Limit)
}

// SnapshotSummary is one cost snapshot of a list, in one of two forms.
//
// A snapshot cost_snapshot.get would show the caller is listed in full: what a person needs to
// choose one for a quote without opening it. ResultHash is what a CostSnapshotRef v1 binds;
// Currency and TotalMinor (integer minor units as a decimal string) are those of cost_snapshot.get.
// RfqID and RfqRowVersion are what the frozen costing context revision bound. SourcingMode and the
// cost BOM revision are what the frozen scenario states: empty and 0 for a generic costing, set
// for an industry one. The three revisions and the count are always set in this form. Restricted is false.
//
// A snapshot the caller sees and cost_snapshot.get would refuse with PERMISSION_DENIED (the caller
// does not read an input of the frozen evaluation) is listed with Restricted true and only what
// identifies it: SnapshotID, ScenarioID, OwnerActorID, FrozenAt and the supersession links. Every
// other member is empty and the three revisions and the count are nil: the caller may know the snapshot exists,
// as the read by ID tells it, and not what it costs or what it was computed from.
//
// SupersededBySnapshotID names the snapshot that superseded this one. The entry does not say
// whether the snapshot may be adopted now (cost_snapshot.query), and its document, inputs and
// result stay with cost_snapshot.get.
type SnapshotSummary struct {
	SnapshotID             string
	ScenarioID             string
	Restricted             bool
	EvaluationID           string
	ContextID              string
	ContextRevision        *int64
	RfqID                  string
	RfqRowVersion          *int64
	ResultHash             string
	Currency               string
	TotalMinor             string
	SourcingMode           string `enum:"full_package,cut_make_trim"`
	CostBomID              string
	CostBomRevision        *int64
	FurtherCostBoms        *int // further cost BOMs of a costing of several styles; nil when restricted
	SupersedesSnapshotID   string
	SupersededBySnapshotID string
	FrozenByID             string
	OwnerActorID           string
	FrozenAt               time.Time
}

// SnapshotPage is a page of a SnapshotListQuery. Next is the After of the following page, empty on the last.
type SnapshotPage struct {
	Snapshots []SnapshotSummary
	Next      string
}

// CostBOMListQuery asks for a page of cost BOMs. ItemID and SkuID narrow to the BOMs bound to one
// style or one SKU; Search keeps those whose ID contains the text, whatever its case.
type CostBOMListQuery struct {
	Status          string
	ItemID          string
	SkuID           string
	DocumentProfile string
	Search          string
	After           string
	Limit           int
}

// Validate checks the closed contract.
func (q CostBOMListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(CostBOMListStatuses, q.Status):
		return schema("/status")
	case q.ItemID != "" && !kernel.ValidIdentifier(q.ItemID):
		return schema("/item_id")
	case q.SkuID != "" && !kernel.ValidIdentifier(q.SkuID):
		return schema("/sku_id")
	case q.DocumentProfile != "" && q.DocumentProfile != "generic" && q.DocumentProfile != "apparel":
		return schema("/document_profile")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	return paging(q.After, q.Limit)
}

// CostBOMSummary is one cost BOM of a list: the root as cost_bom.get shows it, without its
// revisions. ActiveRevision is the verified revision, 0 when none is.
type CostBOMSummary struct {
	BomID           string
	Status          string `enum:"draft,verified,withdrawn"`
	DocumentProfile string `enum:"generic,apparel"`
	BaseSizeCode    string
	ItemID          string
	SkuID           string
	SpecRevision    int64
	RootVersion     int64
	ActiveRevision  int64
	LastRevision    int64
	OwnerActorID    string
	UpdatedAt       time.Time
}

// CostBOMPage is a page of a CostBOMListQuery. Next is the After of the following page, empty on the last.
type CostBOMPage struct {
	CostBoms []CostBOMSummary
	Next     string
}

// SubstitutionStatuses are the statuses a SubstitutionListQuery may name; cost_bom.substitution.decide
// takes the requested ones.
var SubstitutionStatuses = []string{"requested", "approved", "rejected"}

// SubstitutionListQuery asks for a page of material substitutions across cost BOMs, most recently
// requested first: a request's time never changes, so a decided one keeps its place. BomID keeps those
// of one cost BOM.
type SubstitutionListQuery struct {
	Status string
	BomID  string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q SubstitutionListQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(SubstitutionStatuses, q.Status):
		return schema("/status")
	case q.BomID != "" && !kernel.ValidIdentifier(q.BomID):
		return schema("/bom_id")
	}
	return paging(q.After, q.Limit)
}

// SubstitutionSummary is one substitution of a list, as cost_bom.get shows it in the BOM it is
// requested of, with that BOM's style or SKU; a substitution is seen by whoever sees its BOM.
// CallerInvolved says the caller requested it, so the decision is someone else's.
type SubstitutionSummary struct {
	SubstitutionView
	BomID          string
	ItemID         string
	SkuID          string
	CallerInvolved bool
}

// SubstitutionPage is a page of a SubstitutionListQuery. Next is the After of the following page, empty
// on the last.
type SubstitutionPage struct {
	Substitutions []SubstitutionSummary
	Next          string
}

// MeasurementStatuses are the statuses the latest revision of a measurement can have: a superseded revision is never
// the latest.
var MeasurementStatuses = []string{StatusActive, StatusWithdrawn}

// MeasurementKinds are the kinds of a measurement.
var MeasurementKinds = []string{MeasurementMeasured, MeasurementEstimated}

// MeasurementListQuery asks for a page of measurements, most recently changed first. Status and Kind are those of the
// latest revision, and LineID keeps the measurements whose latest revision has packages with goods of the RFQ line: a
// measurement names lines, not an RFQ and not a SKU. Search keeps those whose ID contains the text.
type MeasurementListQuery struct {
	Status string
	Kind   string
	LineID string
	Search string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q MeasurementListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Status, "/status", kernel.OneOf(MeasurementStatuses...)),
		kernel.Filter(q.Kind, "/kind", kernel.OneOf(MeasurementKinds...)), kernel.Filter(q.LineID, "/line_id", kernel.ValidIdentifier),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// MeasurementSummary is one measurement of a list with what its latest revision (LastRevision) states: Packages counts
// its packages, VolumeM3 and GrossKG are their exact totals, LineIDs the RFQ lines they hold. ActiveRevision is the
// revision in force, 0 when none is. The packages and the evidence are in measurement.get.
type MeasurementSummary struct {
	MeasurementID  string
	RootVersion    int64
	LastRevision   int64
	Status         string `enum:"active,withdrawn"`
	ActiveRevision int64
	Kind           string `enum:"measured,estimated"`
	ObservedAt     time.Time
	Packages       int64
	VolumeM3       string
	GrossKG        string
	LineIDs        []string
	RecordedBy     kernel.ActorRef
	RecordedAt     time.Time
	OwnerActorID   string
	UpdatedAt      time.Time
}

// MeasurementPage is a page of a MeasurementListQuery. Next is the After of the following page, empty on the last.
type MeasurementPage struct {
	Measurements []MeasurementSummary
	Next         string
}

// AttestationVerdicts are the verdicts of a source attestation.
var AttestationVerdicts = []string{VerdictAttested, VerdictDenied}

// AttestationListQuery asks for a page of source attestations, most recently recorded first: an attestation never
// changes. SourceID keeps those of one source.
type AttestationListQuery struct {
	SourceID string
	Verdict  string
	After    string
	Limit    int
}

// Validate checks the closed contract.
func (q AttestationListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.SourceID, "/source_id", kernel.ValidIdentifier),
		kernel.Filter(q.Verdict, "/verdict", kernel.OneOf(AttestationVerdicts...)))
}

// AttestationSummary is one attestation of a list: who said what of which source, why and when. Its evidence is in
// source_attestation.get.
type AttestationSummary struct {
	AttestationID string
	SourceID      string
	Verdict       string `enum:"attested,denied"`
	Reason        string
	AttestedBy    kernel.ActorRef
	AttestedAt    time.Time
}

// AttestationPage is a page of an AttestationListQuery. Next is the After of the following page, empty on the last.
type AttestationPage struct {
	Attestations []AttestationSummary
	Next         string
}

func paging(after string, limit int) error {
	if _, field := kernel.ListPosition(after, limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ListQueries are CST's audited list reads (cst.read).
type ListQueries interface {
	// ListContexts is audited as costing_context.list.
	ListContexts(ctx context.Context, q ContextListQuery) (ContextPage, error)
	// ListScenarios is audited as cost_scenario.list.
	ListScenarios(ctx context.Context, q ScenarioListQuery) (ScenarioPage, error)
	// ListSnapshots is audited as cost_snapshot.list, like SnapshotsOfRfq: both list the cost
	// snapshots the caller sees. An entry is full exactly when cost_snapshot.get would show the
	// snapshot, and restricted exactly when it would answer PERMISSION_DENIED.
	ListSnapshots(ctx context.Context, q SnapshotListQuery) (SnapshotPage, error)
	// ListCostBOMs is audited as cost_bom.list.
	ListCostBOMs(ctx context.Context, q CostBOMListQuery) (CostBOMPage, error)
	// ListSubstitutions is audited as cost_bom.substitution.list.
	ListSubstitutions(ctx context.Context, q SubstitutionListQuery) (SubstitutionPage, error)
	// ListMeasurements is audited as measurement.list.
	ListMeasurements(ctx context.Context, q MeasurementListQuery) (MeasurementPage, error)
	// ListAttestations is audited as source_attestation.list.
	ListAttestations(ctx context.Context, q AttestationListQuery) (AttestationPage, error)
}

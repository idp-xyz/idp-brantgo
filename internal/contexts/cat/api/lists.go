package api

import (
	"context"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// SkuStatuses are the statuses a SkuQuery may name.
var SkuStatuses = []string{"draft", "confirmed", "inactive"}

// SkuQuery asks for a page of the SKUs the caller sees, most recently changed first
// (kernel.ListCursor), audited as sku.list under cat.read (S7-06 read models). A SKU is seen as
// sku.get decides it; the data scope is applied in the query. Status narrows; Search keeps the
// SKUs whose name or ID contains the text, whatever its case. After is the Next of the previous
// page, empty for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type SkuQuery struct {
	Status string
	Search string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q SkuQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(SkuStatuses, q.Status):
		return schema("/status")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// SkuSummary is one SKU of a list.
type SkuSummary struct {
	SkuID        string
	Name         string
	Status       string `enum:"draft,confirmed,inactive"`
	BaseUnit     string
	SpecRevision int64
	RowVersion   int64
	OwnerActorID string
	UpdatedAt    time.Time
}

// SkuPage is a page of a SkuQuery. Next is the After of the following page, empty on the last.
type SkuPage struct {
	Skus []SkuSummary
	Next string
}

// The style and sample approval lists (S7-06 read models): a page of the styles or the sample
// approvals of the company, most recently changed first (kernel.ListCursor), audited as item.list
// and sample_approval.list under cat.read. A style and a sample approval belong to the company:
// item.get and sample_approval.get show them to every holder of cat.read whatever the data scope,
// and so do the lists.

// Statuses an ItemQuery or a SampleApprovalQuery may name.
var (
	ItemStatuses           = []string{"draft", "confirmed", StatusRetired}
	SampleApprovalStatuses = []string{"draft", "approved", "revoked"}
)

// ItemQuery asks for a page of styles. Status is retired for a retired style and otherwise the
// status of the style's latest revision; Search keeps the styles whose style code or ID contains
// the text, whatever its case (a style has no name). After is the Next of the previous page, empty
// for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type ItemQuery struct {
	Status          string
	DocumentProfile string
	Search          string
	After           string
	Limit           int
}

// Validate checks the closed contract.
func (q ItemQuery) Validate() error {
	switch {
	case q.Status != "" && !slices.Contains(ItemStatuses, q.Status):
		return schema("/status")
	case q.DocumentProfile != "" && q.DocumentProfile != ProfileGeneric && q.DocumentProfile != ProfileApparel:
		return schema("/document_profile")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ItemSummary is one style of a list. Status is retired for a retired style and otherwise, like
// FabricComposition always, that of the latest revision (LastRevision); CurrentRevision is the
// confirmed revision, 0 when none is.
type ItemSummary struct {
	ItemID            string
	DocumentProfile   string `enum:"generic,apparel"`
	StyleCode         string
	Status            string `enum:"draft,confirmed,retired"`
	RootVersion       int64
	LastRevision      int64
	CurrentRevision   int64
	FabricComposition string
	OwnerActorID      string
	UpdatedAt         time.Time
}

// ItemPage is a page of an ItemQuery. Next is the After of the following page, empty on the last.
type ItemPage struct {
	Items []ItemSummary
	Next  string
}

// SampleApprovalQuery asks for a page of sample approvals. SkuID narrows to one SKU's, Stage to
// one sample stage (proto, fit, pp_sample or shipment).
type SampleApprovalQuery struct {
	SkuID  string
	Status string
	Stage  string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q SampleApprovalQuery) Validate() error {
	switch {
	case q.SkuID != "" && !kernel.ValidIdentifier(q.SkuID):
		return schema("/sku_id")
	case q.Status != "" && !slices.Contains(SampleApprovalStatuses, q.Status):
		return schema("/status")
	case q.Stage != "" && !sampleStage(q.Stage):
		return schema("/stage")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// SampleApprovalSummary is one sample approval of a list: the root as sample_approval.get shows
// it. SpecRevision is the SKU specification revision its latest revision (LastRevision) names, which
// may be a draft beside the approval. CurrentRevision is the revision approved last, 0 when none was;
// while it is approved, ApprovedSpecRevision is the specification revision it binds and ApprovedAt
// when it was approved (0 and zero otherwise, as SampleGuard v1 answers).
type SampleApprovalSummary struct {
	SampleApprovalID     string
	SkuID                string
	SampleStage          string `enum:"proto,fit,pp_sample,shipment"`
	Status               string `enum:"draft,approved,revoked"`
	RootVersion          int64
	LastRevision         int64
	CurrentRevision      int64
	SpecRevision         int64
	ApprovedSpecRevision int64
	ApprovedAt           time.Time
	OwnerActorID         string
	UpdatedAt            time.Time
}

// SampleApprovalPage is a page of a SampleApprovalQuery. Next is the After of the following page,
// empty on the last.
type SampleApprovalPage struct {
	SampleApprovals []SampleApprovalSummary
	Next            string
}

// The declaration profile and item code mapping lists (S7-06; owner 2026-12-22): a page of the company's, most recently
// changed first, audited under cat.read as declaration_profile.list, like the profiles of one SKU, and
// item_code_mapping.list. Both belong to the company: their reads by ID show them to every holder of cat.read whatever
// the data scope, and so do the lists.
const (
	CommandListDeclarationProfiles = "declaration_profile.list"
	CommandListItemCodeMappings    = "item_code_mapping.list"
)

// Statuses the latest revision of a declaration profile or of an item code mapping can have: a superseded revision is
// never the latest.
var (
	DeclarationProfileStatuses = []string{"draft", "verified"}
	ItemCodeMappingStatuses    = []string{"draft", "active"}
)

// DeclarationProfileQuery asks for a page of declaration profiles. Status is the status of the latest revision; Search
// keeps the profiles whose ID, or whose latest revision's commodity code or declaration name, contains the text.
type DeclarationProfileQuery struct {
	SkuID  string
	Status string
	Search string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q DeclarationProfileQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.SkuID, "/sku_id", kernel.ValidIdentifier),
		kernel.Filter(q.Status, "/status", kernel.OneOf(DeclarationProfileStatuses...)),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// DeclarationProfileEntry is one profile of the company's list: where its revisions stand (VerifiedRevision is the one
// in force) and what the latest, the draft when there is one, declares.
type DeclarationProfileEntry struct {
	DeclarationProfileSummary
	Status              string `enum:"draft,verified"`
	CommodityCode       string
	DeclarationName     string
	OriginCountry       string
	ExportControlStatus string `enum:"not_controlled,controlled"`
	SavedBy             kernel.ActorRef
	UpdatedAt           time.Time
}

// DeclarationProfilePage is a page of a DeclarationProfileQuery. Next is the After of the following page, empty on the
// last.
type DeclarationProfilePage struct {
	Profiles []DeclarationProfileEntry
	Next     string
}

// ItemCodeMappingQuery asks for a page of item code mappings. Status is the status of the latest revision; SkuID keeps
// the mappings whose latest revision or revision in force maps to the SKU; Search those whose ID or external code
// contains the text.
type ItemCodeMappingQuery struct {
	PartyID string
	SkuID   string
	Status  string
	Search  string
	After   string
	Limit   int
}

// Validate checks the closed contract.
func (q ItemCodeMappingQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.PartyID, "/party_id", kernel.ValidIdentifier),
		kernel.Filter(q.SkuID, "/sku_id", kernel.ValidIdentifier),
		kernel.Filter(q.Status, "/status", kernel.OneOf(ItemCodeMappingStatuses...)),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// ItemCodeMappingSummary is one mapping of a list: its code, where its revisions stand, the SKU specification its
// latest revision maps to (Sku) and the one in force (ActiveSku, nil when none is).
type ItemCodeMappingSummary struct {
	MappingID      string
	Code           ItemCode
	RootVersion    int64
	DraftRevision  int64  // 0: none
	ActiveRevision int64  // 0: none
	Status         string `enum:"draft,active"`
	Sku            SpecRef
	ActiveSku      *SpecRef
	SavedBy        kernel.ActorRef
	UpdatedAt      time.Time
}

// ItemCodeMappingPage is a page of an ItemCodeMappingQuery. Next is the After of the following page, empty on the last.
type ItemCodeMappingPage struct {
	Mappings []ItemCodeMappingSummary
	Next     string
}

// ListQueries is the company's lists of declaration profiles and item code mappings, and the read of names.
type ListQueries interface {
	PageDeclarationProfiles(ctx context.Context, q DeclarationProfileQuery) (DeclarationProfilePage, error)
	ListItemCodeMappings(ctx context.Context, q ItemCodeMappingQuery) (ItemCodeMappingPage, error)
	// ListNames returns what the asked SKUs the caller sees and the asked styles are called, audited as name.list
	// (cat.read).
	ListNames(ctx context.Context, q NameQuery) (Names, error)
}

// NameQuery asks what the SKUs and styles with these IDs are called: what a page that shows such IDs needs to show
// names in their place, without reading each. 1 to kernel.MaxAsked IDs, each once.
type NameQuery struct {
	IDs []string
}

// Validate checks the closed contract.
func (q NameQuery) Validate() error { return kernel.CheckAsked(q.IDs, kernel.MaxAsked, "/id") }

// Names is the answer to a NameQuery: among the asked IDs, the SKUs the caller sees as ListSkus shows them and the
// company's styles, each in the order of their IDs. Every ID is looked for in both. An ID that is in neither does not
// exist or is not shown to the caller: the answer does not say which.
type Names struct {
	Skus  []SkuName
	Items []ItemName
}

// SkuName is what a SKU is called. A draft may have no name yet.
type SkuName struct {
	SkuID  string
	Name   string
	Status string `enum:"draft,confirmed,inactive"`
}

// ItemName is a style's code (a style has no name) and its status, as ListItems shows it: retired, or that of its latest
// revision.
type ItemName struct {
	ItemID    string
	StyleCode string
	Status    string `enum:"draft,confirmed,retired"`
}

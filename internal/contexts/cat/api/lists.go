package api

import (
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
	Status       string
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
	ItemStatuses           = []string{"draft", "confirmed"}
	SampleApprovalStatuses = []string{"draft", "approved", "revoked"}
)

// ItemQuery asks for a page of styles. Status is the status of the style's latest revision;
// Search keeps the styles whose style code or ID contains the text, whatever its case (a style
// has no name). After is the Next of the previous page, empty for the first. Limit is 0
// (kernel.DefaultListPage) to kernel.MaxListPage.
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

// ItemSummary is one style of a list. Status and FabricComposition are those of the latest
// revision (LastRevision); CurrentRevision is the confirmed revision, 0 when none is.
type ItemSummary struct {
	ItemID            string
	DocumentProfile   string
	StyleCode         string
	Status            string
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
// it. SpecRevision is the SKU specification revision its latest revision (LastRevision) names;
// CurrentRevision is the approved revision, 0 when none is.
type SampleApprovalSummary struct {
	SampleApprovalID string
	SkuID            string
	SampleStage      string
	Status           string
	RootVersion      int64
	LastRevision     int64
	CurrentRevision  int64
	SpecRevision     int64
	OwnerActorID     string
	UpdatedAt        time.Time
}

// SampleApprovalPage is a page of a SampleApprovalQuery. Next is the After of the following page,
// empty on the last.
type SampleApprovalPage struct {
	SampleApprovals []SampleApprovalSummary
	Next            string
}

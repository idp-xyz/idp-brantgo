package api

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Styles (CAT-AGG-Item). A style is the company's style code and a matrix of colour, size and
// confirmed SKU. Technical parameters live on the revision, each with a unit, a measured flag and
// a source. item.save_draft is open to a human or an AI agent. item.confirm is human only and
// publishes an immutable revision. item.retire is human only, for who may confirm styles, and
// closes a style for new business. None of them requires the apparel plugin to be active.
const (
	EventItemConfirmed = "idp-brant.cat.item_confirmed.v1"
	EventItemRetired   = "idp-brant.cat.item_retired.v1"

	CommandSaveItem    = "item.save_draft"
	CommandConfirmItem = "item.confirm"
	CommandRetireItem  = "item.retire"

	// StatusRetired is the status of a style item.retire closed.
	StatusRetired = "retired"

	ProfileGeneric = "generic"
	ProfileApparel = "apparel"

	DyeLotNone      = "none"
	DyeLotSameColor = "same_lot_per_color"
	DyeLotSameOrder = "same_lot_per_order"

	UnitCentimetre = "cm"
	UnitGSM        = "g/m2"
	UnitPercent    = "pct"

	// MaxVariants is the most colour and size cells one revision holds.
	MaxVariants = 400
)

// ColorFastnessGrades are the grey scale grades of colour fastness, worst first: what an inspection
// records of a dye lot (qltapi.ColorFastnessGrades) and what a style may ask for. CAT is no
// downstream of QLT, so the list stands here too; a test of the apparel plugin keeps the two equal.
func ColorFastnessGrades() []string {
	return []string{"1", "1-2", "2", "2-3", "3", "3-4", "4", "4-5", "5"}
}

// MeasuredValue is one technical parameter. Value is a QuantityFormat decimal. Measured false is
// an estimate and is stored as an estimate.
type MeasuredValue struct {
	Value            string
	Unit             string
	Measured         bool
	SourceEvidenceID string
}

// ItemVariant is one cell of the matrix.
type ItemVariant struct {
	ColorCode    string
	SizeCode     string
	SkuID        string
	SpecRevision int64
}

// SaveItem creates a style at ExpectedVersion 0 or replaces its draft revision at the current root
// version. DocumentProfile and StyleCode are fixed by the first save. StyleCode is unique in the
// company (BUSINESS_KEY_CONFLICT). Each cell's SKU specification must be that SKU's current
// confirmed revision.
//
// ColorFastnessGradeMin is the lowest grade the style accepts of a dye lot's colour fastness, one of
// ColorFastnessGrades; empty when the style asks for none, and then a grade an inspection records
// decides nothing. An inspection binds it with the style cell when it is recorded, as it binds the
// shrinkage specification; a quality release is refused for a lot below it and for a lot whose
// colour fastness was not measured.
type SaveItem struct {
	IdempotencyKey        string
	ItemID                string
	ExpectedVersion       int64
	DocumentProfile       string
	StyleCode             string
	FabricComposition     string
	FabricSpec            string
	FabricWidth           MeasuredValue
	FabricGSM             MeasuredValue
	WarpShrinkage         MeasuredValue
	WeftShrinkage         MeasuredValue
	DyeLotPolicy          string
	ColorFastnessGradeMin string `json:",omitempty" enum:"1,1-2,2,2-3,3,3-4,4,4-5,5"`
	SizeChartEvidenceID   string
	Variants              []ItemVariant
}

// ConfirmItem publishes draft revision Revision. Human only.
type ConfirmItem struct {
	IdempotencyKey  string
	ItemID          string
	ExpectedVersion int64
	Revision        int64
	EvidenceIDs     []string
}

// RetireItem closes a style for new business, for the reason and on the evidence it names. Human
// only, on the permission item.confirm. It is final. A retired style takes no new revision
// (INVALID_STATE), and its SKUs are cells of no style any more: no document of its profile takes a
// line of them, no estimate and no new cost BOM is made of the style, no new sample approval is
// opened for them, and they may stand on documents of the generic profile. A SKU that is a cell of
// another style in use stays that style's. What was frozen on the style keeps the revision it
// bound: a frozen quote is approved and activated, its order is made, inspected, packed and
// shipped, and a sample approval that exists is completed or given again.
type RetireItem struct {
	IdempotencyKey  string
	ItemID          string
	ExpectedVersion int64
	Reason          string
	EvidenceIDs     []string
}

// ItemRevisionView is one stored revision. ColorFastnessGradeMin is absent when the style asks for no
// colour fastness.
type ItemRevisionView struct {
	Revision              int64
	Status                string `enum:"draft,confirmed,superseded"`
	ContentHash           string
	FabricComposition     string
	FabricSpec            string
	FabricWidth           MeasuredValue
	FabricGSM             MeasuredValue
	WarpShrinkage         MeasuredValue
	WeftShrinkage         MeasuredValue
	DyeLotPolicy          string `enum:"none,same_lot_per_color,same_lot_per_order"`
	ColorFastnessGradeMin string `enum:"1,1-2,2,2-3,3,3-4,4,4-5,5"`
	SizeChartEvidenceID   string
	Variants              []ItemVariant
	EvidenceIDs           []string
	SavedBy               kernel.ActorRef
	ConfirmedBy           kernel.ActorRef
}

// ItemView is a style and its revisions, current revision last among the confirmed ones by number.
// Retirement is null while the style is in use; a retired style's confirmed revision stays readable.
type ItemView struct {
	ItemID          string
	DocumentProfile string `enum:"generic,apparel"`
	StyleCode       string
	RootVersion     int64
	CurrentRevision int64
	Revisions       []ItemRevisionView
	Retirement      *ItemRetirement
}

// ItemRetirement says who retired a style, when, why and on what evidence.
type ItemRetirement struct {
	RetiredBy   kernel.ActorRef
	RetiredAt   time.Time
	Reason      string
	EvidenceIDs []string
}

// ItemCommands is the style command entry point.
type ItemCommands interface {
	SaveItem(ctx context.Context, cmd SaveItem) (Receipt, error)
	ConfirmItem(ctx context.Context, cmd ConfirmItem) (Receipt, error)
	RetireItem(ctx context.Context, cmd RetireItem) (Receipt, error)
}

// ItemQueries is the style read.
type ItemQueries interface {
	GetItem(ctx context.Context, itemID string) (ItemView, error)
	// ListItems returns a page of the company's styles, most recently changed first, audited as
	// item.list (cat.read); lists.go.
	ListItems(ctx context.Context, q ItemQuery) (ItemPage, error)
}

func (c SaveItem) Validate() error {
	if err := head(c.IdempotencyKey, c.ItemID, c.ExpectedVersion, 0); err != nil {
		return err
	}
	switch c.DocumentProfile {
	case "", ProfileGeneric, ProfileApparel:
	default:
		return schema("/args/document_profile")
	}
	if !kernel.ValidIdentifier(c.StyleCode) {
		return schema("/args/style_code")
	}
	if !text(c.FabricComposition, 200) {
		return schema("/args/fabric_composition")
	}
	if c.FabricSpec != "" && !text(c.FabricSpec, 200) {
		return schema("/args/fabric_spec")
	}
	if err := measured(c.FabricWidth, UnitCentimetre, true, "/args/fabric_width"); err != nil {
		return err
	}
	if err := measured(c.FabricGSM, UnitGSM, true, "/args/fabric_gsm"); err != nil {
		return err
	}
	if err := measured(c.WarpShrinkage, UnitPercent, false, "/args/warp_shrinkage"); err != nil {
		return err
	}
	if err := measured(c.WeftShrinkage, UnitPercent, false, "/args/weft_shrinkage"); err != nil {
		return err
	}
	switch c.DyeLotPolicy {
	case DyeLotNone, DyeLotSameColor, DyeLotSameOrder:
	default:
		return schema("/args/dye_lot_policy")
	}
	if c.ColorFastnessGradeMin != "" && !slices.Contains(ColorFastnessGrades(), c.ColorFastnessGradeMin) {
		return schema("/args/color_fastness_grade_min")
	}
	if c.SizeChartEvidenceID != "" && !kernel.ValidIdentifier(c.SizeChartEvidenceID) {
		return schema("/args/size_chart_evidence_id")
	}
	if len(c.Variants) < 1 || len(c.Variants) > MaxVariants {
		return schema("/args/variants")
	}
	colors := map[string]bool{}
	skus := map[string]bool{}
	for i, v := range c.Variants {
		p := "/args/variants/" + strconv.Itoa(i)
		if !kernel.ValidIdentifier(v.ColorCode) || !kernel.ValidIdentifier(v.SizeCode) {
			return schema(p)
		}
		if !kernel.ValidIdentifier(v.SkuID) || v.SpecRevision < 1 {
			return schema(p + "/sku_id")
		}
		cell := v.ColorCode + "\x00" + v.SizeCode
		if colors[cell] || skus[v.SkuID] {
			return schema(p)
		}
		colors[cell], skus[v.SkuID] = true, true
	}
	return nil
}

func (c ConfirmItem) Validate() error {
	if err := head(c.IdempotencyKey, c.ItemID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if c.Revision < 1 {
		return schema("/args/revision")
	}
	return evidenceIDs(c.EvidenceIDs, "/args/evidence_ids")
}

func (c RetireItem) Validate() error {
	if err := head(c.IdempotencyKey, c.ItemID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if !text(c.Reason, 1000) || strings.TrimSpace(c.Reason) == "" {
		return schema("/args/reason")
	}
	return evidenceIDs(c.EvidenceIDs, "/args/evidence_ids")
}

func measured(v MeasuredValue, unit string, positive bool, path string) error {
	d, err := kernel.ParseDecimal(v.Value, kernel.QuantityFormat)
	if err != nil || v.Unit != unit || !kernel.ValidIdentifier(v.SourceEvidenceID) {
		return schema(path)
	}
	if positive {
		if d.Sign() <= 0 {
			return schema(path)
		}
		return nil
	}
	hundred, err := kernel.ParseDecimal("100", kernel.QuantityFormat)
	if err != nil || d.Sign() < 0 || d.Cmp(hundred) > 0 {
		return schema(path)
	}
	return nil
}

func evidenceIDs(ids []string, path string) error {
	if len(ids) < 1 || len(ids) > MaxEvidence {
		return schema(path)
	}
	for i, id := range ids {
		if !kernel.ValidIdentifier(id) || slices.Index(ids, id) != i {
			return schema(path)
		}
	}
	return nil
}

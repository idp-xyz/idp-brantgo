package charge

import (
	"slices"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Consolidation is a loaded container consolidation as FUL's ConsolidationLoadRef v1 states it (Context Map R30):
// at Version, its container in words ("40HQ CSQU3054383"), when it was loaded and what was measured of each of its
// shipments then, which never changes, and whether a review of it is open.
type Consolidation struct {
	ID         string
	Version    int64
	Container  string
	LoadedAt   time.Time
	ReviewOpen bool
	Loads      []Load
}

// Load is what was measured of one shipment of a consolidation: its figure by measure, and the unit its pieces are
// counted in ("" for goods in several units, which have no figure in pieces).
type Load struct {
	Shipment Target
	Figures  map[string]string
	UnitID   string
}

// Measured says what measured the weights of an allocation: a consolidation at its version, by a measure.
type Measured struct {
	ConsolidationID string
	Version         int64
	Measure         string
}

// basisOf is the basis of an allocation by each measure.
var basisOf = map[string]string{MeasureVolume: BasisVolume, MeasureGrossWeight: BasisWeight, MeasureCartons: BasisQuantity,
	MeasurePieces: BasisQuantity}

// covers reports whether a charge that benefits t benefits shipment s: t is the shipment or its order.
func (t Target) covers(s Target) bool {
	return t == s || t.Kind == TargetOrder && t.OrderID == s.OrderID
}

// ByConsolidation is charge.allocate's rule for the charge of a container several shipments shared (STL-INV-018): one
// line per shipment of consolidation k, named after it, weighing what was measured of it by measure. The bill is for
// the whole container, so the charge benefits every shipment of it, by itself or through its order, and nothing
// else. It refuses a consolidation with an open review (INVALID_STATE: what a shipment of it stands for is in
// question) and pieces in several units (they do not compare).
func (c *Charge) ByConsolidation(k Consolidation, measure string) (AllocateInput, error) {
	const at = "/args/consolidation/consolidation_id"
	in := AllocateInput{Basis: basisOf[measure], Measured: &Measured{ConsolidationID: k.ID, Version: k.Version, Measure: measure},
		DataBasis: "FUL consolidation " + k.ID + " at version " + strconv.FormatInt(k.Version, 10) + ": " + measure +
			" of each shipment as measured when " + k.Container + " was loaded at " + kernel.FormatTimestamp(k.LoadedAt),
		Allowed: map[string]bool{}}
	if k.ReviewOpen {
		return in, state(at, "A review of the consolidation is open: settle it in fulfilment first, or state the lines")
	}
	for _, b := range c.Beneficiaries {
		if !slices.ContainsFunc(k.Loads, func(l Load) bool { return b.covers(l.Shipment) }) {
			what := "order " + b.OrderID
			if b.Kind == TargetShipment {
				what = "shipment " + b.ShipmentID
			}
			return in, invalid(at, "The charge benefits "+what+", which was not in the container: state the lines")
		}
	}
	for _, l := range k.Loads {
		s := l.Shipment
		switch {
		case !slices.ContainsFunc(c.Beneficiaries, func(b Target) bool { return b.covers(s) }):
			return in, invalid(at, "Shipment "+s.ShipmentID+" of order "+s.OrderID+" was in the container and the charge does not benefit it: "+
				"state the lines")
		case measure == MeasurePieces && (l.UnitID == "" || l.UnitID != k.Loads[0].UnitID):
			return in, invalid("/args/consolidation/measure", "The goods in the container are counted in several units: split by volume_cbm, "+
				"gross_weight_kg or cartons")
		}
		in.Lines = append(in.Lines, LineInput{LineID: s.ShipmentID, Target: s, Weight: l.Figures[measure]})
		in.Allowed[s.Key()] = true
	}
	return in, nil
}

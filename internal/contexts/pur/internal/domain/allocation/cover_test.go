package allocation

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The order's current quantity decides how a line stands, whatever order revision its root was last
// allocated at (its Demand): a line raised since is allocated in part, one reduced since in excess, one
// removed since is counted apart while something is allocated of it.
func TestCoverSetsTheOrdersNeedsAgainstWhatIsAllocated(t *testing.T) {
	pcs, set := Unit{ID: "PCS", Revision: 1}, Unit{ID: "SET", Revision: 1}
	d := func(s string) kernel.Decimal {
		v, err := kernel.ParseDecimal(s, kernel.QuantityFormat)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	need := func(line, quantity string, unit Unit) Need {
		return Need{LineID: line, Quantity: d(quantity), Unit: unit}
	}
	root := func(line, demand, allocated string) *Allocation {
		return &Allocation{Key: Key{OrderID: "o", LineID: line}, OrderRevision: 1, Unit: pcs, Demand: d(demand), Allocated: d(allocated), RowVersion: 1}
	}
	for name, c := range map[string]struct {
		needs []Need
		roots []*Allocation
		want  Coverage
	}{
		"nothing was ever allocated":            {[]Need{need("L1", "120", pcs), need("L2", "5", pcs)}, nil, Coverage{None: 2}},
		"every allocation was given back":       {[]Need{need("L1", "120", pcs)}, []*Allocation{root("L1", "120", "0")}, Coverage{None: 1}},
		"in full, in part and not at all":       {[]Need{need("L1", "120", pcs), need("L2", "5", pcs), need("L3", "1", pcs)}, []*Allocation{root("L1", "120", "120"), root("L2", "5", "4.5")}, Coverage{Full: 1, Partly: 1, None: 1}},
		"raised since it was allocated in full": {[]Need{need("L1", "150", pcs)}, []*Allocation{root("L1", "120", "120")}, Coverage{Partly: 1}},
		"reduced below what is allocated":       {[]Need{need("L1", "80", pcs)}, []*Allocation{root("L1", "120", "100")}, Coverage{Excess: 1}},
		"reduced to what is allocated":          {[]Need{need("L1", "100", pcs)}, []*Allocation{root("L1", "120", "100")}, Coverage{Full: 1}},
		"in another unit than its allocations":  {[]Need{need("L1", "200", set)}, []*Allocation{root("L1", "120", "100")}, Coverage{Excess: 1}},
		"removed, and removed with nothing left": {[]Need{need("L1", "120", pcs)},
			[]*Allocation{root("L1", "120", "120"), root("L2", "5", "5"), root("L3", "5", "0")}, Coverage{Full: 1, Removed: 1}},
	} {
		if got := Cover(c.needs, c.roots); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

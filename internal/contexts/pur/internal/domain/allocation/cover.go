package allocation

import "go.idp.xyz/idp-brant/internal/kernel"

// Need is what an order's current revision asks of one of its lines, in the line's unit.
type Need struct {
	LineID   string
	Quantity kernel.Decimal
	Unit     Unit
}

// Coverage counts the lines of an order at its current revision by what is allocated of them now, each
// once: in full, in part, not at all, or more than the order needs — a line an amendment reduced, or one
// whose unit is no longer the one its allocations are in, which takes no new allocation (TakeAt). Removed
// are the lines the revision no longer has of which something is still allocated.
type Coverage struct {
	Full, Partly, None, Excess, Removed int
}

// Cover sets needs against roots, the order's lines ever allocated. The need decides, not the root's
// Demand: a root keeps the demand of the order revision it was last allocated at.
func Cover(needs []Need, roots []*Allocation) Coverage {
	held := map[string]*Allocation{}
	for _, a := range roots {
		if a.Allocated.Sign() > 0 {
			held[a.Key.LineID] = a
		}
	}
	var c Coverage
	for _, n := range needs {
		a := held[n.LineID]
		delete(held, n.LineID)
		switch {
		case a == nil:
			c.None++
		case a.Unit != n.Unit || a.Allocated.Cmp(n.Quantity) > 0:
			c.Excess++
		case a.Allocated.Cmp(n.Quantity) == 0:
			c.Full++
		default:
			c.Partly++
		}
	}
	c.Removed = len(held)
	return c
}

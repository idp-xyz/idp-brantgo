package execution

import (
	"context"
	"strings"
	"testing"
	"time"

	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
)

type listedSnapshots []cstapi.RfqSnapshot

func (l listedSnapshots) SnapshotsOfRfq(context.Context, string) (cstapi.RfqSnapshotList, error) {
	return cstapi.RfqSnapshotList{RfqID: "rfq.1", Snapshots: l}, nil
}

// resolver answers every reference it is asked, as CST's lookup answers a reference without a
// result hash by the snapshot's ID alone, and remembers what it was asked.
type resolver struct{ asked []cstapi.CostSnapshotRef }

func (r *resolver) ResolveSnapshots(_ context.Context, refs []cstapi.CostSnapshotRef, _ time.Time) (map[cstapi.CostSnapshotRef]cstapi.ResolvedSnapshot, error) {
	out := map[cstapi.CostSnapshotRef]cstapi.ResolvedSnapshot{}
	for _, ref := range refs {
		r.asked = append(r.asked, ref)
		out[ref] = cstapi.ResolvedSnapshot{Ref: ref, Estimate: &cstapi.EvaluatedEstimate{SourcingMode: cstapi.SourcingFullPackage,
			BOM: cstapi.EvaluatedBOM{BomID: "bom." + ref.SnapshotID, Revision: 1}}}
	}
	return out, nil
}

// A cost snapshot the agent sees and may not read is listed Restricted, without a result hash
// (cst cost_snapshot.list). The industry facts take no cost basis from it and do not ask CST about
// it: a reference without a result hash would be resolved by the snapshot's ID alone.
func TestARestrictedSnapshotGivesTheFactsNoCostBasis(t *testing.T) {
	estimates := &resolver{}
	reads := IndustryReads{Estimates: estimates, Snapshots: listedSnapshots{
		{SnapshotID: "snap.restricted", ScenarioID: "scenario.r", Restricted: true},
		{SnapshotID: "snap.read", ResultHash: strings.Repeat("ab", 32), ScenarioID: "scenario.1", Adoptability: cstapi.AdoptionAdoptable},
	}}
	bases, err := costBases(context.Background(), reads, "rfq.1", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(bases) != 1 || bases[0].SnapshotID != "snap.read" || !bases[0].Adoptable || bases[0].BomID != "bom.snap.read" {
		t.Fatalf("cost bases %+v", bases)
	}
	if len(estimates.asked) != 1 || estimates.asked[0].SnapshotID != "snap.read" {
		t.Fatalf("CST was asked about %+v", estimates.asked)
	}
	// Only restricted snapshots: no cost basis, and nothing asked.
	reads.Snapshots, estimates.asked = listedSnapshots{{SnapshotID: "snap.restricted", ScenarioID: "scenario.r", Restricted: true}}, nil
	if bases, err = costBases(context.Background(), reads, "rfq.1", time.Unix(1, 0)); err != nil || len(bases) != 0 || len(estimates.asked) != 0 {
		t.Fatalf("cost bases %+v, asked %+v, %v", bases, estimates.asked, err)
	}
}

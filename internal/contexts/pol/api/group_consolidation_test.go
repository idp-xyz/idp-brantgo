package api

import (
	"slices"
	"testing"
)

// A rate that brings a company's figures to the currency of its group has its own purpose (S8-02, R102), and no
// calculation snapshot is captured for it.
func TestGroupConsolidationIsARatePurpose(t *testing.T) {
	d := valid()[KindFXRate]
	x := *d.FXRate
	x.Purpose = PurposeGroupConsolidation
	d.FXRate = &x
	if got := code(save(KindFXRate, d).Validate()); got != "OK" {
		t.Fatal(got)
	}
	if slices.Contains(snapshotPurposes, PurposeGroupConsolidation) {
		t.Fatal("group_consolidation is not a snapshot purpose")
	}
}

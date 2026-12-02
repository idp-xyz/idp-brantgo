package order

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/amendment"
)

// An order takes its own number once (S7-12): the number POL issued for it. Given the same number
// again — the S/C generated after the activation, or the activation after the S/C — it keeps it and
// has nothing to write; another number is a fault, never a renumbering.
func TestAnOrderTakesItsNumberOnce(t *testing.T) {
	o := &Order{ID: "order.1"}
	for _, bad := range []string{"", "sc-2026-1", "SC 1", "-SC1"} {
		if err := o.TakeNumber(bad); err == nil || o.Number != "" || o.NumberFresh {
			t.Fatalf("%q was taken as a number", bad)
		}
	}
	if err := o.TakeNumber("SC-2026-00001"); err != nil || o.Number != "SC-2026-00001" || !o.NumberFresh {
		t.Fatalf("%+v, %v", o, err)
	}
	o.NumberFresh = false // written
	if err := o.TakeNumber("SC-2026-00001"); err != nil || o.NumberFresh {
		t.Fatalf("the same number again: fresh %v, %v", o.NumberFresh, err)
	}
	if err := o.TakeNumber("SC-2026-00002"); err == nil || o.Number != "SC-2026-00001" {
		t.Fatalf("another number: %q, %v", o.Number, err)
	}
}

// An amendment takes its number once, as it is applied.
func TestAnAmendmentTakesItsNumberOnceWhenApplied(t *testing.T) {
	a := &amendment.Amendment{ID: "amendment.1", Status: amendment.Approved}
	if err := a.TakeNumber("SCA-2026-00001"); err == nil || a.Number != "" {
		t.Fatal("an amendment that is not applied took a number")
	}
	a.Status = amendment.Applied
	if err := a.TakeNumber("sca 1"); err == nil || a.Number != "" {
		t.Fatal("something that is no document number was taken")
	}
	if err := a.TakeNumber("SCA-2026-00001"); err != nil || a.Number != "SCA-2026-00001" || !a.Changed {
		t.Fatalf("%+v, %v", a, err)
	}
	if err := a.TakeNumber("SCA-2026-00002"); err == nil || a.Number != "SCA-2026-00001" {
		t.Fatalf("a second number: %q, %v", a.Number, err)
	}
}

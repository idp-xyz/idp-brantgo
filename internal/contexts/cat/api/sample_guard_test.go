package api

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func TestSampleGuardCheck(t *testing.T) {
	ref := SampleRef{SkuID: "sku.1", SpecRevision: 2, Stage: StagePPSample}
	if err := (SampleGuardVerdict{Ref: ref, Known: true, Approved: true}).Check("/x"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		v    SampleGuardVerdict
		code string
	}{
		{SampleGuardVerdict{Ref: ref, Known: true, Code: CodeSampleApprovalRequired}, CodeSampleApprovalRequired},
		{SampleGuardVerdict{Ref: ref, Known: true, Code: CodeSampleSpecMismatch, ApprovedSpec: 1}, CodeSampleSpecMismatch},
		{SampleGuardVerdict{Ref: ref, Known: false, Code: kernel.CodeReferenceInvalid}, kernel.CodeReferenceInvalid},
		{SampleGuardVerdict{Ref: ref, Known: true, Code: kernel.CodeReferenceInvalid}, kernel.CodeReferenceInvalid},
	} {
		rej, ok := kernel.AsRejection(c.v.Check("/args/data/lines/0/sample_stage"))
		if !ok || rej.Code != c.code || rej.Fields[0].Path != "/args/data/lines/0/sample_stage" {
			t.Fatalf("%s: %+v", c.code, rej)
		}
		if want, declared := Category(c.code); c.code != kernel.CodeReferenceInvalid && (!declared || rej.Category != want) {
			t.Errorf("%s category %s declared %v %s", c.code, rej.Category, declared, want)
		}
	}
}

func TestScanSampleGuard(t *testing.T) {
	id, code := "sample.1", CodeSampleSpecMismatch
	spec := int64(1)
	v, err := ScanSampleGuard(SampleRef{SkuID: "sku.1", SpecRevision: 2, Stage: StagePPSample}, func(dest ...any) error {
		*(dest[0].(*bool)) = true
		*(dest[1].(*bool)) = false
		*(dest[2].(**string)) = &id
		*(dest[3].(**int64)) = &spec
		*(dest[4].(**string)) = &code
		return nil
	})
	if err != nil || !v.Known || v.Approved || v.ApprovalID != id || v.ApprovedSpec != 1 || v.Code != code {
		t.Fatalf("%+v %v", v, err)
	}
}

// S7-03 unit C (design 4.3): the guard's sixth column is when the current approval was given, in
// UTC at microsecond precision; NULL is the zero time.
func TestScanSampleGuardReadsWhenTheApprovalWasGiven(t *testing.T) {
	id := "sample.1"
	spec := int64(2)
	given := time.Date(2026, 11, 26, 17, 30, 0, 123456789, time.FixedZone("CST", 8*3600))
	scan := func(at *time.Time) func(dest ...any) error {
		return func(dest ...any) error {
			*(dest[0].(*bool)), *(dest[1].(*bool)) = true, true
			*(dest[2].(**string)), *(dest[3].(**int64)) = &id, &spec
			*(dest[5].(**time.Time)) = at
			return nil
		}
	}
	ref := SampleRef{SkuID: "sku.1", SpecRevision: 2, Stage: StagePPSample}
	v, err := ScanSampleGuard(ref, scan(&given))
	if err != nil || !v.Approved || !v.ApprovedAt.Equal(time.Date(2026, 11, 26, 9, 30, 0, 123456000, time.UTC)) || v.ApprovedAt.Location() != time.UTC {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err = ScanSampleGuard(ref, scan(nil)); err != nil || !v.ApprovedAt.IsZero() {
		t.Fatalf("%+v %v", v, err)
	}
}

package api

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func ledgerProfile() ConfigRef {
	return ConfigRef{Kind: KindGLPostingProfile, ConfigID: "ledger.cn", Revision: 1}
}

// The closed contract of the export commands: each member is refused at its own path.
func TestGLExportContract(t *testing.T) {
	rate := ConfigRef{Kind: KindFXRate, ConfigID: "usd.cny", Revision: 1}
	prepare := func(change func(*PrepareGLExport)) interface{ Validate() error } {
		c := PrepareGLExport{IdempotencyKey: "k", BatchID: "gl.2026-11", PostingProfile: ledgerProfile(), From: "2026-10-31T16:00:00Z",
			Until: "2026-11-30T16:00:00Z", Rates: []ConfigRef{rate}}
		change(&c)
		return c
	}
	discard := func(change func(*DiscardGLExport)) interface{ Validate() error } {
		c := DiscardGLExport{IdempotencyKey: "k", BatchID: "gl.2026-11", ExpectedVersion: 1, Reason: "Wrong rate"}
		change(&c)
		return c
	}
	release := func(change func(*ReleaseGLExport)) interface{ Validate() error } {
		c := ReleaseGLExport{IdempotencyKey: "k", BatchID: "gl.2026-11", ExpectedVersion: 1}
		change(&c)
		return c
	}
	posted := func(change func(*RecordGLPosted)) interface{ Validate() error } {
		c := RecordGLPosted{IdempotencyKey: "k", BatchID: "gl.2026-11", ExpectedVersion: 2, Vouchers: []GLVoucherNumber{
			{VoucherID: "gl.2026-11:0001", ExternalNumber: "记-0012", PostedOn: "2026-11-30"},
			{VoucherID: "gl.2026-11:0002", ExternalNumber: "记-0012", PostedOn: "2026-11-30"}}}
		change(&c)
		return c
	}
	for name, c := range map[string]struct {
		cmd  interface{ Validate() error }
		path string
	}{
		"prepare":                {prepare(func(*PrepareGLExport) {}), ""},
		"prepare without rates":  {prepare(func(c *PrepareGLExport) { c.Rates = nil }), ""},
		"prepare key":            {prepare(func(c *PrepareGLExport) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"prepare batch":          {prepare(func(c *PrepareGLExport) { c.BatchID = strings.Repeat("b", MaxGLBatchID+1) }), "/args/batch_id"},
		"prepare profile kind":   {prepare(func(c *PrepareGLExport) { c.PostingProfile.Kind = KindFXRate }), "/args/posting_profile/kind"},
		"prepare no from":        {prepare(func(c *PrepareGLExport) { c.From = "" }), "/args/from"},
		"prepare from a date":    {prepare(func(c *PrepareGLExport) { c.From = "2026-11-01" }), "/args/from"},
		"prepare no until":       {prepare(func(c *PrepareGLExport) { c.Until = "" }), "/args/until"},
		"prepare empty interval": {prepare(func(c *PrepareGLExport) { c.Until = c.From }), "/args/until"},
		"prepare rate kind":      {prepare(func(c *PrepareGLExport) { c.Rates = []ConfigRef{rate, ledgerProfile()} }), "/args/rates/1/kind"},
		"prepare many rates":     {prepare(func(c *PrepareGLExport) { c.Rates = make([]ConfigRef, maxGLRates+1) }), "/args/rates"},
		"discard":                {discard(func(*DiscardGLExport) {}), ""},
		"discard key":            {discard(func(c *DiscardGLExport) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"discard batch":          {discard(func(c *DiscardGLExport) { c.BatchID = "" }), "/args/batch_id"},
		"discard version":        {discard(func(c *DiscardGLExport) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"discard reason":         {discard(func(c *DiscardGLExport) { c.Reason = " " }), "/args/reason"},
		"release":                {release(func(*ReleaseGLExport) {}), ""},
		"release key":            {release(func(c *ReleaseGLExport) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"release batch":          {release(func(c *ReleaseGLExport) { c.BatchID = "a b" }), "/args/batch_id"},
		"release version":        {release(func(c *ReleaseGLExport) { c.ExpectedVersion = -1 }), "/args/expected_version"},
		"posted, one number":     {posted(func(*RecordGLPosted) {}), ""},
		"posted key":             {posted(func(c *RecordGLPosted) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"posted batch":           {posted(func(c *RecordGLPosted) { c.BatchID = "" }), "/args/batch_id"},
		"posted version":         {posted(func(c *RecordGLPosted) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"posted nothing":         {posted(func(c *RecordGLPosted) { c.Vouchers = nil }), "/args/vouchers"},
		"posted twice":           {posted(func(c *RecordGLPosted) { c.Vouchers[1].VoucherID = c.Vouchers[0].VoucherID }), "/args/vouchers/1/voucher_id"},
		"posted no number":       {posted(func(c *RecordGLPosted) { c.Vouchers[1].ExternalNumber = " " }), "/args/vouchers/1/external_number"},
		"posted long number": {posted(func(c *RecordGLPosted) { c.Vouchers[0].ExternalNumber = strings.Repeat("记", maxLedgerNumber+1) }),
			"/args/vouchers/0/external_number"},
		"posted no day": {posted(func(c *RecordGLPosted) { c.Vouchers[0].PostedOn = "2026-11-31" }), "/args/vouchers/0/posted_on"},
	} {
		err := c.cmd.Validate()
		r, refused := kernel.AsRejection(err)
		switch {
		case c.path == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.path != "" && (!refused || r.Code != kernel.CodeSchemaInvalid || r.Fields[0].Path != c.path):
			t.Errorf("%s: %v, want SCHEMA_INVALID at %s", name, err, c.path)
		}
	}
	if err := (GLExportListQuery{Status: "open"}).Validate(); err == nil {
		t.Error("a list of batches in no known state")
	}
	if err := (GLExportListQuery{Status: GLExportPosted, From: "2026-10-31T16:00:00Z", Search: "记-0012", Limit: 5}).Validate(); err != nil {
		t.Error(err)
	}
}

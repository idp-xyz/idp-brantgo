package api

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The closed contract of the list queries of the pages 贸易合规, 出口许可 and 退税与进项发票 (lists_compliance_tax.go): a
// query that names nothing is valid; every filter that is set is of its closed set or form, and is refused at the
// member it names; a period that holds nothing is refused at until — of instants for checks, licences and cases, of
// calendar dates for invoices; the paging is refused at after or limit.
func TestComplianceAndTaxListQueriesRefuseWhatTheyDoNotAccept(t *testing.T) {
	const at, later = "2026-12-01T00:00:00Z", "2026-12-02T00:00:00.000001Z"
	for name, c := range map[string]struct {
		q    interface{ Validate() error }
		want string
	}{
		"no filter: checks":   {CheckListQuery{}, ""},
		"no filter: licences": {LicenseListQuery{}, ""},
		"no filter: invoices": {InvoiceListQuery{}, ""},
		"no filter: cases":    {TaxCaseListQuery{}, ""},
		"no filter: openings": {TaxOpeningListQuery{}, ""},
		"every filter: checks": {CheckListQuery{Status: StatusBlocked, Outcome: OutcomeIncomplete, OrderID: "order.1", RegulationID: "screening",
			ListCode: "cn.programmes", From: at, Until: later, Search: "order", Limit: kernel.MaxListPage}, ""},
		"every filter: licences": {LicenseListQuery{State: LicenseNotYetValid, Number: "SYN EL 2026/001 号", Destination: "DE", ShipmentID: "ship.1",
			From: at, Until: later, Search: "发证机关", Limit: 1}, ""},
		"every filter: invoices": {InvoiceListQuery{Status: InvoiceReversed, Kind: InvoiceDigitalOrdinary, Colour: ColourRed, SupplierID: "supplier.1",
			Number: "SYN-0001", CommitmentID: "commitment.1", From: "2026-11-01", Until: "2026-11-02", Search: "供应商"}, ""},
		"every filter: cases": {TaxCaseListQuery{Status: TaxNotReceived, ExportLotID: "223320260001234567", OrderID: "order.1", TaxPeriod: "2026-12",
			From: at, Until: later, Search: "lot"}, ""},
		"every filter: openings": {TaxOpeningListQuery{Kind: OpeningRefundCase, CutoffAt: at, PurchaseInvoiceID: "pin-1", CaseID: "trc-1",
			SourceDocument: "TR-REG/0042", Search: "TR-REG"}, ""},
		"until the zero instant": {TaxCaseListQuery{Until: "0001-01-01T00:00:00Z"}, ""},

		"check status":           {CheckListQuery{Status: StatusExpired}, "/status"},
		"check outcome":          {CheckListQuery{Outcome: "clear"}, "/outcome"},
		"check order":            {CheckListQuery{OrderID: "o/1"}, "/order_id"},
		"check regulation":       {CheckListQuery{RegulationID: strings.Repeat("r", MaxRegulationIDLen+1)}, "/regulation_id"},
		"check regulation, form": {CheckListQuery{RegulationID: "a b"}, "/regulation_id"},
		"check list code":        {CheckListQuery{ListCode: strings.Repeat("c", MaxListCodeLength+1)}, "/list_code"},
		"check from, a date":     {CheckListQuery{From: "2026-12-01"}, "/from"},
		"check empty period":     {CheckListQuery{From: at, Until: at}, "/until"},
		"check search":           {CheckListQuery{Search: "\t"}, "/q"},
		"check after":            {CheckListQuery{After: "x"}, "/after"},
		"check limit":            {CheckListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},

		"licence state":                 {LicenseListQuery{State: LicenseStatusRegistered}, "/state"},
		"licence number":                {LicenseListQuery{Number: " "}, "/number"},
		"licence number, long":          {LicenseListQuery{Number: strings.Repeat("9", MaxLicenseNumber+1)}, "/number"},
		"licence destination":           {LicenseListQuery{Destination: "de"}, "/destination"},
		"licence destination, unknown":  {LicenseListQuery{Destination: "XX"}, "/destination"},
		"licence shipment":              {LicenseListQuery{ShipmentID: "a b"}, "/shipment_id"},
		"licence until":                 {LicenseListQuery{Until: "2026-12-01"}, "/until"},
		"licence period back":           {LicenseListQuery{From: later, Until: at}, "/until"},
		"licence limit":                 {LicenseListQuery{Limit: -1}, "/limit"},
		"invoice status":                {InvoiceListQuery{Status: "matched"}, "/status"},
		"invoice kind":                  {InvoiceListQuery{Kind: "vat"}, "/kind"},
		"invoice colour":                {InvoiceListQuery{Colour: "green"}, "/colour"},
		"invoice supplier":              {InvoiceListQuery{SupplierID: "-s"}, "/supplier_id"},
		"invoice number":                {InvoiceListQuery{Number: "SYN 1"}, "/number"},
		"invoice commitment":            {InvoiceListQuery{CommitmentID: "c/1"}, "/commitment_id"},
		"invoice from, an instant":      {InvoiceListQuery{From: at}, "/from"},
		"invoice until, no day":         {InvoiceListQuery{Until: "2026-02-30"}, "/until"},
		"invoice empty period":          {InvoiceListQuery{From: "2026-11-02", Until: "2026-11-02"}, "/until"},
		"invoice period back":           {InvoiceListQuery{From: "2026-11-02", Until: "2026-11-01"}, "/until"},
		"invoice search before period":  {InvoiceListQuery{Search: " ", From: "x"}, "/q"},
		"invoice after":                 {InvoiceListQuery{After: "x"}, "/after"},
		"case status":                   {TaxCaseListQuery{Status: TaxEvidenceRolledBack}, "/status"},
		"case export lot":               {TaxCaseListQuery{ExportLotID: "a b"}, "/export_lot_id"},
		"case order":                    {TaxCaseListQuery{OrderID: "-o"}, "/order_id"},
		"case tax period":               {TaxCaseListQuery{TaxPeriod: "2026-13"}, "/tax_period"},
		"case tax period, a date":       {TaxCaseListQuery{TaxPeriod: "2026-12-01"}, "/tax_period"},
		"case empty period":             {TaxCaseListQuery{From: at, Until: at}, "/until"},
		"case limit":                    {TaxCaseListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},
		"opening kind":                  {TaxOpeningListQuery{Kind: "balance"}, "/kind"},
		"opening cutoff, a date":        {TaxOpeningListQuery{CutoffAt: "2026-12-01"}, "/cutoff_at"},
		"opening invoice":               {TaxOpeningListQuery{PurchaseInvoiceID: "a b"}, "/purchase_invoice_id"},
		"opening case":                  {TaxOpeningListQuery{CaseID: "-c"}, "/case_id"},
		"opening source document":       {TaxOpeningListQuery{SourceDocument: "TR REG"}, "/source_document"},
		"opening source document, long": {TaxOpeningListQuery{SourceDocument: strings.Repeat("D", 65)}, "/source_document"},
		"opening search":                {TaxOpeningListQuery{Search: strings.Repeat("x", kernel.MaxSearchText+1)}, "/q"},
		"opening after":                 {TaxOpeningListQuery{After: "x"}, "/after"},
	} {
		want := "OK"
		if c.want != "" {
			want = kernel.CodeSchemaInvalid + " " + c.want
		}
		if got := pathOf(c.q.Validate()); got != want {
			t.Errorf("%s: answered %q, want %q", name, got, want)
		}
	}
	if from, until := (CheckListQuery{}).Period(); from != nil || until != nil {
		t.Errorf("a query without a period bounds %v, %v", from, until)
	}
	if from, until := (LicenseListQuery{From: at}).Period(); from == nil || !from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || until != nil {
		t.Errorf("from an instant bounds %v, %v", from, until)
	}
	if from, until := (TaxCaseListQuery{Until: "0001-01-01T00:00:00Z"}).Period(); from != nil || until == nil || !until.IsZero() {
		t.Errorf("until the zero instant bounds %v, %v", from, until)
	}
	if c := (TaxOpeningListQuery{}).Cutoff(); c != nil {
		t.Errorf("no cutoff is %v", c)
	}
	if c := (TaxOpeningListQuery{CutoffAt: "2026-12-01T00:00:00.000001Z"}).Cutoff(); c == nil ||
		!c.Equal(time.Date(2026, 12, 1, 0, 0, 0, 1000, time.UTC)) || c.Location() != time.UTC {
		t.Errorf("a cutoff is the instant it names, in UTC: %v", c)
	}
}

// The closed sets the contract states are the sets the queries accept, each without repeats; the patterns are those
// the queries apply.
func TestComplianceAndTaxListFiltersAreClosedSets(t *testing.T) {
	for name, set := range map[string][]string{"check status": CheckStatuses, "check outcome": CheckOutcomes, "licence state": LicenseStates,
		"invoice status": InvoiceStatuses, "invoice kind": InvoiceKinds, "invoice colour": InvoiceColours, "case status": TaxCaseStatuses,
		"opening kind": OpeningKinds} {
		if len(set) == 0 || len(slices.Compact(slices.Sorted(slices.Values(set)))) != len(set) {
			t.Errorf("%s: %v", name, set)
		}
	}
	for _, s := range CheckStatuses {
		if (CheckListQuery{Status: s}).Validate() != nil {
			t.Errorf("check status %s refused", s)
		}
	}
	for _, s := range TaxCaseStatuses {
		if (TaxCaseListQuery{Status: s}).Validate() != nil {
			t.Errorf("case status %s refused", s)
		}
	}
	tax, country := regexp.MustCompile(TaxPeriodPattern), regexp.MustCompile(CountryPattern)
	for _, p := range []string{"2026-01", "2026-12", "2026-00", "2026-13", "26-01", "2026-1"} {
		if tax.MatchString(p) != (TaxCaseListQuery{TaxPeriod: p}.Validate() == nil) {
			t.Errorf("tax period %q: the pattern and the query disagree", p)
		}
	}
	for _, c := range []string{"DE", "CN", "de", "DEU", "D1"} {
		if !country.MatchString(c) && (LicenseListQuery{Destination: c}).Validate() == nil {
			t.Errorf("destination %q: accepted outside the pattern", c)
		}
	}
}

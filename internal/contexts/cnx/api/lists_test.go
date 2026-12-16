package api

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The closed contract of CNX's list queries (lists.go): a query that names nothing is valid; every filter that is
// set is of its closed set or form, and is refused at the member it names; a period that holds nothing is refused
// at until; the paging is refused at after or limit.
func TestListQueriesRefuseWhatTheyDoNotAccept(t *testing.T) {
	const at, later = "2026-12-01T00:00:00Z", "2026-12-02T00:00:00.000001Z"
	for name, c := range map[string]struct {
		q    interface{ Validate() error }
		want string
	}{
		"no filter: declarations": {DeclarationListQuery{}, ""},
		"no filter: bundles":      {BundleListQuery{}, ""},
		"no filter: certificates": {CertificateListQuery{}, ""},
		"every filter: declarations": {DeclarationListQuery{Status: DeclarationNotReceived, ShipmentID: "shipment.1", ExportLotID: "lot.1", OrderID: "order.1",
			Number: "DEC-2026-000001", From: at, Until: later, Search: "310120260000000001", Limit: kernel.MaxListPage}, ""},
		"every filter: bundles": {BundleListQuery{Status: BundleComplete, ExportLotID: "lot.1", OrderID: "order.1", From: at, Until: later, Search: "lot"}, ""},
		"every filter: certificates": {CertificateListQuery{Kind: CertificatePreferentialOrigin, Market: "JP", ObjectKind: ObjectExportLot, ObjectID: "lot.1",
			Number: "CO 2026/001 号", Search: "贸促会", Limit: 1}, ""},
		"until the zero instant": {BundleListQuery{Until: "0001-01-01T00:00:00Z"}, ""},

		"declaration status":       {DeclarationListQuery{Status: "open"}, "/status"},
		"declaration shipment":     {DeclarationListQuery{ShipmentID: "a b"}, "/shipment_id"},
		"declaration export lot":   {DeclarationListQuery{ExportLotID: "-l"}, "/export_lot_id"},
		"declaration order":        {DeclarationListQuery{OrderID: "o/1"}, "/order_id"},
		"declaration number":       {DeclarationListQuery{Number: "dec-1"}, "/number"},
		"declaration from, a date": {DeclarationListQuery{From: "2026-12-01"}, "/from"},
		"declaration until":        {DeclarationListQuery{Until: "x"}, "/until"},
		"declaration empty period": {DeclarationListQuery{From: at, Until: at}, "/until"},
		"declaration period back":  {DeclarationListQuery{From: later, Until: at}, "/until"},
		"declaration search":       {DeclarationListQuery{Search: "\t"}, "/q"},
		"declaration after":        {DeclarationListQuery{After: "x"}, "/after"},
		"declaration limit":        {DeclarationListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},

		"bundle status":       {BundleListQuery{Status: "open"}, "/status"},
		"bundle export lot":   {BundleListQuery{ExportLotID: "a b"}, "/export_lot_id"},
		"bundle order":        {BundleListQuery{OrderID: "-o"}, "/order_id"},
		"bundle empty period": {BundleListQuery{From: at, Until: at}, "/until"},
		"bundle limit":        {BundleListQuery{Limit: -1}, "/limit"},

		"certificate kind":         {CertificateListQuery{Kind: "permit"}, "/kind"},
		"certificate market":       {CertificateListQuery{Market: "de"}, "/market"},
		"certificate market, long": {CertificateListQuery{Market: "DEU"}, "/market"},
		"certificate object kind":  {CertificateListQuery{ObjectKind: "order"}, "/object_kind"},
		"certificate object":       {CertificateListQuery{ObjectID: "a b"}, "/object_id"},
		"certificate number":       {CertificateListQuery{Number: strings.Repeat("9", kernel.MaxSearchText+1)}, "/number"},
		"certificate search":       {CertificateListQuery{Search: " "}, "/q"},
		"certificate after":        {CertificateListQuery{After: "x"}, "/after"},
	} {
		want := "OK"
		if c.want != "" {
			want = kernel.CodeSchemaInvalid + " " + c.want
		}
		if got := pathOf(c.q.Validate()); got != want {
			t.Errorf("%s: answered %q, want %q", name, got, want)
		}
	}
	if from, until := (DeclarationListQuery{}).Period(); from != nil || until != nil {
		t.Errorf("a query without a period bounds %v, %v", from, until)
	}
	if from, until := (BundleListQuery{Until: "0001-01-01T00:00:00Z"}).Period(); from != nil || until == nil || !until.IsZero() {
		t.Errorf("until the zero instant bounds %v, %v", from, until)
	}
}

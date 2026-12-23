package api

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The catalogue is the register: the same document types, each once. And it is the table of the
// numbering design (chapter 02), which the archive is built from: code, name, context, the commands
// at which the number is taken, the standard template and its reset. Two places hold the 26; this
// test holds them equal.
func TestTheCatalogueIsTheRegisterAndTheDesignsTable(t *testing.T) {
	catalogue := DocumentTypes()
	var codes []string
	for _, d := range catalogue {
		codes = append(codes, d.Code)
		if !DocumentTypeKnown(d.Code) || !documentTypeCode(d.Code) || d.Name == "" || len(d.Commands) == 0 || !slices.Contains(resets, d.StandardReset) {
			t.Errorf("%+v", d)
		}
	}
	registered := slices.Clone(documentTypes)
	slices.Sort(codes)
	slices.Sort(registered)
	if !slices.Equal(codes, registered) || len(codes) != 26 {
		t.Fatalf("the catalogue has %v, the register %v", codes, registered)
	}

	raw, err := os.ReadFile("../../../../docs/00_START_HERE/tools/data/document_numbering_design.json")
	if err != nil {
		t.Fatal(err)
	}
	var design struct {
		Types []struct {
			Code, Name, Context, Reset, Template string
			Command                              []string
		}
	}
	if err = json.Unmarshal(raw, &design); err != nil {
		t.Fatal(err)
	}
	if len(design.Types) != len(catalogue) {
		t.Fatalf("the design numbers %d documents, the catalogue %d", len(design.Types), len(catalogue))
	}
	for i, want := range design.Types {
		got := catalogue[i]
		if got.Code != want.Code || got.Name != want.Name || got.Context != strings.ToLower(want.Context) || !slices.Equal(got.Commands, want.Command) ||
			got.StandardTemplate != want.Template || got.StandardReset != want.Reset {
			t.Errorf("row %d: the catalogue says %+v, the design %+v", i, got, want)
		}
	}
}

// Which documents take a number today, as the code of TRD, PUR, FUL, INQ, SUP, MFG, QLT, CNX, STK and CLM has it: the
// quote at its formalization, the purchase order at its issue or when its paper is generated (one number,
// whichever comes first; S8 round 2), the commercial invoice and the packing
// list when the shipment documents are prepared, the proforma invoice when it is generated; from the
// first batch of S7-12, the customer inquiry when its scope is confirmed, the sales order when it is
// activated or its sales contract generated (one number, whichever comes first) and the contract
// amendment when it is applied; from the second batch, the supplier RFQ when a draft without a
// number is saved or issued, the purchase order change when it is applied, the supplier delivery note when a
// claim of a delivery without a number is verified and the subcontract order when it is issued;
// from the third batch, the inspection report when it is recorded, the shipment when it is first
// prepared, the export declaration when its case is confirmed, and the goods receipt, goods issue
// and stock adjustment when their movement is recorded, and the claim when it is opened.
// S7-12 changes the rest row by row.
func TestWhatIsNumberedToday(t *testing.T) {
	want := map[string][]string{
		DocumentTypeQuote:               {"quote.activate", "quote.replace"},
		DocumentTypePurchaseOrder:       {"purchase.commitment.issue", "purchase.commitment.document.generate"},
		DocumentTypeInvoice:             {"shipment_document.prepare"},
		DocumentTypePackingList:         {"shipment_document.prepare"},
		DocumentTypeProformaInvoice:     {"order.document.generate"},
		DocumentTypeRfq:                 {"rfq.confirm_scope"},
		DocumentTypeOrder:               {"order.activate", "order.opening.decide", "order.document.generate"},
		DocumentTypeOrderAmendment:      {"order.amendment.apply"},
		DocumentTypeSupplierRfq:         {"supplier_rfq.save_draft", "supplier_rfq.record_issued"},
		DocumentTypePurchaseOrderChange: {"purchase.commitment.change.apply"},
		DocumentTypeSupplierDelivery:    {"supplier_delivery.verify"},
		DocumentTypeSubcontractOrder:    {"subcontract_order.issue"},
		DocumentTypeInspection:          {"inspection.record"},
		DocumentTypeShipment:            {"shipment.prepare"},
		DocumentTypeExportDeclaration:   {"declaration_case.confirm"},
		DocumentTypeStockReceipt:        {"stock.receive"},
		DocumentTypeStockIssue:          {"stock.issue"},
		DocumentTypeStockAdjustment:     {"stock.adjust"},
		DocumentTypeClaim:               {"claim.open"},
		// S7-12 batch 4: STL's seven; one command numbers each pair by the document's kind or direction.
		DocumentTypeSalesStatement:    {"settlement.confirm"},
		DocumentTypePurchaseStatement: {"settlement.confirm"},
		DocumentTypeCreditNote:        {"credit.confirm"},
		DocumentTypeFundReceipt:       {"fund.record"},
		DocumentTypeFundPayment:       {"fund.record"},
		DocumentTypeCharge:            {"charge.confirm"},
		DocumentTypePayableAdjustment: {"payable_adjustment.confirm"},
	}
	for _, d := range DocumentTypes() {
		if !slices.Equal(d.NumberedBy, want[d.Code]) {
			t.Errorf("%s is numbered by %v, want %v", d.Code, d.NumberedBy, want[d.Code])
		}
	}
	// The catalogue is handed out as a copy.
	DocumentTypes()[0].Commands[0] = "changed"
	if DocumentTypes()[0].Commands[0] == "changed" {
		t.Fatal("the catalogue is shared")
	}
}

func TestNumberingQueryContracts(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"all counters":              {CounterQuery{}.Validate(), "OK"},
		"counters of a type":        {CounterQuery{DocumentType: "fund_receipt", Limit: 200}.Validate(), "OK"},
		"a type that is no code":    {CounterQuery{DocumentType: "Quote"}.Validate(), "SCHEMA_INVALID /document_type"},
		"counters, a limit":         {CounterQuery{Limit: 201}.Validate(), "SCHEMA_INVALID /limit"},
		"counters, a cursor":        {CounterQuery{After: "x"}.Validate(), "SCHEMA_INVALID /after"},
		"all numbers":               {IssuedNumberQuery{}.Validate(), "OK"},
		"a number":                  {IssuedNumberQuery{Number: "QT-2026-000001"}.Validate(), "OK"},
		"a reference of a type":     {IssuedNumberQuery{DocumentType: "quote", BusinessRef: "quote.1:1"}.Validate(), "OK"},
		"a reference without type":  {IssuedNumberQuery{BusinessRef: "quote.1:1"}.Validate(), "SCHEMA_INVALID /document_type"},
		"a lower-case number":       {IssuedNumberQuery{Number: "qt-2026-1"}.Validate(), "SCHEMA_INVALID /number"},
		"a number of 65 characters": {IssuedNumberQuery{Number: strings.Repeat("9", 65)}.Validate(), "SCHEMA_INVALID /number"},
		"a reference with a space":  {IssuedNumberQuery{DocumentType: "quote", BusinessRef: "quote 1"}.Validate(), "SCHEMA_INVALID /business_ref"},
		"a period":                  {IssuedNumberQuery{Period: "2026Q4", SequenceID: "number.quote"}.Validate(), "OK"},
		"a period that is no key":   {IssuedNumberQuery{Period: "2026-12"}.Validate(), "SCHEMA_INVALID /period"},
		"a sequence that is no ID":  {IssuedNumberQuery{SequenceID: "number quote"}.Validate(), "SCHEMA_INVALID /sequence_id"},
		"numbers, a limit":          {IssuedNumberQuery{Limit: -1}.Validate(), "SCHEMA_INVALID /limit"},
	} {
		if got := code(c.err); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// A reference to a numbered document is a document type, a colon and everything after it: a quote's business reference
// has a colon of its own. The query is refused as a whole: at the reference whose document type the catalogue does not
// have, and at the parameter for references that are none, too many, repeated or not of the form.
func TestDocumentNumberQueryReadsItsReferences(t *testing.T) {
	got, err := DocumentNumberQuery{Refs: []string{"quote:quote.1:2", "order:order.1", "purchase_order:order.1", "order_amendment:7:order.1:am.1"}}.Documents()
	want := []NumberedDocument{{"quote", "quote.1:2"}, {"order", "order.1"}, {"purchase_order", "order.1"}, {"order_amendment", "7:order.1:am.1"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v, %v; want %v", got, err, want)
	}
	many := make([]string, kernel.MaxAsked+1)
	for i := range many {
		many[i] = "claim:claim." + strconv.Itoa(i)
	}
	if got, err = (DocumentNumberQuery{Refs: many[:kernel.MaxAsked]}).Documents(); err != nil || len(got) != kernel.MaxAsked {
		t.Errorf("as many as one query takes: %d documents, %v", len(got), err)
	}
	for _, c := range []struct {
		refs       []string
		code, path string
	}{
		{nil, kernel.CodeSchemaInvalid, "/ref"},
		{many, kernel.CodeSchemaInvalid, "/ref"},
		{[]string{"order:order.1", "order"}, kernel.CodeSchemaInvalid, "/ref"},
		{[]string{"order:"}, kernel.CodeSchemaInvalid, "/ref"},
		{[]string{"order:has space"}, kernel.CodeSchemaInvalid, "/ref"},
		{[]string{"order:order.1", "order:order.2", "order:order.1"}, kernel.CodeSchemaInvalid, "/ref"},
		{[]string{"order:order.1", "sales_contract:order.1"}, kernel.CodeInvalidKnownValue, "/ref/1"},
		{[]string{":order.1"}, kernel.CodeInvalidKnownValue, "/ref/0"},
	} {
		_, err := DocumentNumberQuery{Refs: c.refs}.Documents()
		rej, ok := kernel.AsRejection(err)
		if !ok || rej.Code != c.code || rej.Fields[0].Path != c.path || rej.Fields[0].Reason == "" {
			t.Errorf("%d references %.4v: %v, want %s at %s", len(c.refs), c.refs, err, c.code, c.path)
		}
	}
}

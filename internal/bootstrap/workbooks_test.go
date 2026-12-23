package bootstrap

import (
	"errors"
	"reflect"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai/ingest/ingesttest"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
)

// STL gets the rows of the first sheet that hold a value, by their number in the sheet, a date as the workbook means it;
// what it cannot take is told apart from what is no workbook.
func TestWorkbooksFirstSheet(t *testing.T) {
	book := func(cells ...ingesttest.Cell) []byte {
		return ingesttest.Workbook{Sheets: []ingesttest.Sheet{{Name: "Umsätze", Cells: cells}, {Name: "Hinweise", Cells: []ingesttest.Cell{{Ref: "A1", Text: "x"}}}}}.Bytes()
	}
	got, err := workbooks{}.FirstSheet(book(ingesttest.Cell{Ref: "A2", Text: "日期"}, ingesttest.Cell{Ref: "C2", Text: "金额"},
		ingesttest.Cell{Ref: "A5", Number: "46339", Style: ingesttest.DateZH}, ingesttest.Cell{Ref: "C5", Number: "1234.5599999999999"}), 5, 3)
	want := []stl.SheetRow{{Number: 2, Cells: []stl.SheetCell{{Text: "日期"}, {}, {Text: "金额"}}},
		{Number: 5, Cells: []stl.SheetCell{{Text: "2026-11-13", Date: true}, {}, {Text: "1234.56"}}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, %v", got, err)
	}
	a, b := ingesttest.Cell{Ref: "A1", Text: "a"}, ingesttest.Cell{Ref: "A2", Text: "b"}
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"rows":           {book(a, b), stl.ErrSheetTooLarge},
		"a far column":   {book(ingesttest.Cell{Ref: "XFD1", Text: "a"}), stl.ErrSheetTooLarge},
		"formula":        {book(ingesttest.Cell{Ref: "A1", Formula: "1+1"}), stl.ErrNoResult},
		"not a workbook": {[]byte("a;b"), nil},
	} {
		rows, err := workbooks{}.FirstSheet(c.data, 1, 3)
		if rows != nil || err == nil || c.want != nil && !errors.Is(err, c.want) || c.want == nil && (errors.Is(err, stl.ErrSheetTooLarge) || errors.Is(err, stl.ErrNoResult)) {
			t.Errorf("%s: %v, %v", name, rows, err)
		}
	}
}

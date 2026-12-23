package bootstrap

import (
	"errors"

	"go.idp.xyz/idp-brant/internal/ai/ingest/xlsx"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
)

// workbooks answers STL's port for the table a bank gives as a workbook (S8-03) with the reader that reads the workbooks of
// inquiries. A context imports nothing of internal/ai, so the composition root adapts it.
type workbooks struct{}

var _ stl.Workbooks = workbooks{}

// What a workbook may hold in all, beside the bounds of the sheet that is read.
const (
	workbookSheets     = 50
	workbookCharacters = 4 << 20
)

func (workbooks) FirstSheet(workbook []byte, rows, columns int) ([]stl.SheetRow, error) {
	wb, err := xlsx.Read(workbook, xlsx.DefaultLimits(workbookSheets, rows, columns, workbookCharacters))
	if e := (*xlsx.Error)(nil); errors.As(err, &e) {
		switch e.Reason {
		case xlsx.ReasonSheets, xlsx.ReasonRows, xlsx.ReasonColumns, xlsx.ReasonCharacters:
			return nil, stl.ErrSheetTooLarge
		case xlsx.ReasonFormula:
			return nil, stl.ErrNoResult
		}
	}
	if err != nil {
		return nil, err
	}
	var out []stl.SheetRow
	for _, c := range wb.Sheets[0].Cells {
		if c.Col > columns { // the reader counts the columns that hold a value, not how far to the right they stand
			return nil, stl.ErrSheetTooLarge
		}
		if len(out) == 0 || out[len(out)-1].Number != c.Row {
			out = append(out, stl.SheetRow{Number: c.Row})
		}
		r := &out[len(out)-1]
		for len(r.Cells) < c.Col {
			r.Cells = append(r.Cells, stl.SheetCell{})
		}
		r.Cells[c.Col-1] = stl.SheetCell{Text: c.Value, Date: c.Date}
	}
	return out, nil
}

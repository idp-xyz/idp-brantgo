// Package glfile writes the files of a released batch of posting vouchers (package api, glexport.go): STL's standard
// JSON and CSV for every batch, and for a posting profile of Kingdee or Yonyou the column layout of that product's
// voucher import.
//
// The CSV layouts are data: layouts/<format>.json names the columns in order and what fills each. kingdee.json follows
// the standard-format voucher import (标准格式凭证引入) of Kingdee K/3 WISE, yonyou.json the voucher text of the ledger
// tool (总账工具) of Yonyou U8. Both are written from general knowledge of the products and NOT VERIFIED against a real
// import: a company tries a file with its own software and version first, and what that asks for besides (a workbook
// instead of CSV, another text encoding, its own codes of currencies, customers, suppliers and projects) is not done
// here. The auxiliary items carry Brant's party and order IDs.
//
// Every CSV is UTF-8 with a byte-order mark, all fields quoted, rows ended by CR LF. A text cell that a spreadsheet
// would read as a formula gets a leading apostrophe; amounts are numbers and keep their sign. A file is a function of
// the batch alone, so the same batch gives the same bytes.
package glfile

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/glexport"
	"go.idp.xyz/idp-brant/internal/kernel"
)

//go:embed layouts/*.json
var layouts embed.FS

// layout is a CSV file's form. Title is a first row of its own, Header whether the column names are the next.
type layout struct {
	Follows string   `json:"follows"`
	Title   []string `json:"title"`
	Header  bool     `json:"header"`
	Columns []column `json:"columns"`
}

// column takes what cells names by Value, or is Constant on every row.
type column struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Constant string `json:"constant"`
}

// row is one line of a voucher in its batch.
type row struct {
	b *glexport.Batch
	v *glexport.Voucher
	l *glexport.Line
}

// cells are the values a column can take of a row.
var cells = map[string]func(r row) string{
	"batch_id":        func(r row) string { return text(r.b.ID) },
	"prepared_by":     func(r row) string { return text(r.b.Prepared.By.ID) },
	"voucher_word":    func(r row) string { return text(r.b.Profile.VoucherWord) },
	"book_currency":   func(r row) string { return text(r.b.Profile.Book.Code()) },
	"voucher_id":      func(r row) string { return text(r.v.ID) },
	"voucher_seq":     func(r row) string { return strconv.Itoa(r.v.Seq) },
	"voucher_date":    func(r row) string { return r.v.Date },
	"year":            func(r row) string { return r.v.Date[:4] },
	"month":           func(r row) string { return strings.TrimPrefix(r.v.Date[5:7], "0") },
	"business_date":   func(r row) string { return r.v.BusinessDate },
	"source":          func(r row) string { return text(r.v.Key.Source) },
	"source_id":       func(r row) string { return text(r.v.Key.ID) },
	"source_seq":      func(r row) string { return strconv.Itoa(r.v.Key.Seq) },
	"source_number":   func(r row) string { return text(r.v.Number) },
	"event":           func(r row) string { return text(r.v.Key.Event) },
	"summary":         func(r row) string { return text(r.v.Summary) },
	"reverses":        func(r row) string { return text(r.v.Reverses) },
	"reverses_number": func(r row) string { return text(reversedNumber(r.v)) },
	"line_seq":        func(r row) string { return strconv.Itoa(r.l.Seq) },
	"side":            func(r row) string { return text(r.l.Side) },
	"role":            func(r row) string { return text(r.l.Role) },
	"account":         func(r row) string { return text(r.l.Account) },
	"currency":        func(r row) string { return text(r.l.Amount.Currency().Code()) },
	"rate":            func(r row) string { return r.rate() },
	"amount":          func(r row) string { return r.l.Amount.Amount() },
	"book_amount":     func(r row) string { return r.l.Book.Amount() },
	"book_debit":      func(r row) string { return r.booked(glexport.Debit) },
	"book_credit":     func(r row) string { return r.booked(glexport.Credit) },
	"foreign_amount":  func(r row) string { return r.foreign() },
	"customer_id":     func(r row) string { return text(r.l.Customer) },
	"supplier_id":     func(r row) string { return text(r.l.Supplier) },
	"order_id":        func(r row) string { return text(r.l.Order) },
	"missing":         func(r row) string { return text(strings.Join(r.l.Missing, ",")) },
	"kingdee_items":   func(r row) string { return text(kingdeeItems(r.l)) },
}

// text is a cell of text: one that begins as a formula does is marked as text with an apostrophe.
func text(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func reversedNumber(v *glexport.Voucher) string {
	if v.ReversesPosted == nil {
		return ""
	}
	return v.ReversesPosted.Number
}

// rate is the rate the batch states the line's currency at, 1 for the book currency.
func (r row) rate() string {
	for _, x := range r.b.Rates {
		if x.Value.From() == r.l.Amount.Currency() {
			return x.Value.Rate().String()
		}
	}
	return "1"
}

// booked is the line's amount in the book currency when it is on side, 0 when it is on the other.
func (r row) booked(side string) string {
	if r.l.Side != side {
		return "0"
	}
	return r.l.Book.Amount()
}

// foreign is the line's amount in its currency, 0 when that is the book currency.
func (r row) foreign() string {
	if r.l.Amount.Currency() == r.b.Profile.Book {
		return "0"
	}
	return r.l.Amount.Amount()
}

// kingdeeItems states the auxiliary items (核算项目) of a line: 类别---代码---名称, the name left to the ledger.
func kingdeeItems(l *glexport.Line) string {
	var items []string
	for _, x := range [][2]string{{"客户", l.Customer}, {"供应商", l.Supplier}, {"订单", l.Order}} {
		if x[1] != "" {
			items = append(items, x[0]+"---"+x[1]+"---")
		}
	}
	return strings.Join(items, ";")
}

// Render returns the files of released batch b: json and csv, and the layout of its target system.
func Render(b *glexport.Batch) ([]glexport.File, error) {
	content, err := standard(b)
	if err != nil {
		return nil, err
	}
	files := []glexport.File{file(b, glexport.FormatJSON, ".json", "application/json", content)}
	formats := []string{glexport.FormatCSV}
	if t := b.Profile.TargetSystem; t == glexport.FormatKingdee || t == glexport.FormatYonyou {
		formats = append(formats, t)
	}
	for _, format := range formats {
		if content, err = csv(b, format); err != nil {
			return nil, err
		}
		suffix := ".csv"
		if format != glexport.FormatCSV {
			suffix = "_" + format + suffix
		}
		files = append(files, file(b, format, suffix, "text/csv", content))
	}
	return files, nil
}

// file names a file after its batch; a colon is no character of a file name everywhere.
func file(b *glexport.Batch, format, suffix, mediaType string, content []byte) glexport.File {
	digest := sha256.Sum256(content)
	return glexport.File{Format: format, Name: "gl-export_" + strings.ReplaceAll(b.ID, ":", "_") + suffix, MediaType: mediaType + "; charset=utf-8",
		Content: content, SHA256: hex.EncodeToString(digest[:])}
}

func load(format string) (layout, error) {
	var y layout
	raw, err := layouts.ReadFile("layouts/" + format + ".json")
	if err == nil {
		err = json.Unmarshal(raw, &y)
	}
	return y, err
}

// csv writes one row for each voucher line in the layout of format.
func csv(b *glexport.Batch, format string) ([]byte, error) {
	y, err := load(format)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.WriteString("\ufeff")
	write := func(fields []string) {
		for i, f := range fields {
			if i > 0 {
				out.WriteByte(',')
			}
			out.WriteString(`"` + strings.ReplaceAll(f, `"`, `""`) + `"`)
		}
		out.WriteString("\r\n")
	}
	if len(y.Title) > 0 {
		write(y.Title)
	}
	fields := make([]string, len(y.Columns))
	if y.Header {
		for i, c := range y.Columns {
			fields[i] = c.Name
		}
		write(fields)
	}
	for i := range b.Vouchers {
		v := &b.Vouchers[i]
		for k := range v.Lines {
			for n, c := range y.Columns {
				if fields[n] = c.Constant; c.Value != "" {
					value, ok := cells[c.Value]
					if !ok {
						return nil, fmt.Errorf("stl: layout %s: column %s takes no value %q", format, c.Name, c.Value)
					}
					fields[n] = value(row{b, v, &v.Lines[k]})
				}
			}
			write(fields)
		}
	}
	return out.Bytes(), nil
}

// The standard JSON file. Amounts are decimal strings in units of their currency.
type (
	document struct {
		Format        string     `json:"format"`
		BatchID       string     `json:"batch_id"`
		TargetSystem  string     `json:"target_system"`
		Profile       revision   `json:"posting_profile"`
		VoucherWord   string     `json:"voucher_word"`
		BookCurrency  string     `json:"book_currency"`
		From          string     `json:"from"`
		Until         string     `json:"until"`
		TimeZone      string     `json:"time_zone"`
		ContentSHA256 string     `json:"content_sha256"`
		PreparedBy    string     `json:"prepared_by"`
		PreparedAt    string     `json:"prepared_at"`
		ReleasedBy    string     `json:"released_by"`
		ReleasedAt    string     `json:"released_at"`
		Rates         []rateLine `json:"rates"`
		Totals        []total    `json:"totals"`
		Vouchers      []voucher  `json:"vouchers"`
	}
	revision struct {
		ID       string `json:"id"`
		Revision int64  `json:"revision"`
		SHA256   string `json:"sha256"`
	}
	rateLine struct {
		Currency string   `json:"currency"`
		Rate     string   `json:"rate"`
		FXRate   revision `json:"fx_rate"`
	}
	total struct {
		Currency   string `json:"currency"`
		Debit      string `json:"debit"`
		Credit     string `json:"credit"`
		BookDebit  string `json:"book_debit"`
		BookCredit string `json:"book_credit"`
	}
	voucher struct {
		VoucherID      string `json:"voucher_id"`
		Seq            int    `json:"voucher_seq"`
		Date           string `json:"voucher_date"`
		BusinessDate   string `json:"business_date"`
		Source         string `json:"source"`
		SourceID       string `json:"source_id"`
		SourceSeq      int    `json:"source_seq,omitempty"`
		SourceNumber   string `json:"source_number,omitempty"`
		Event          string `json:"event"`
		Summary        string `json:"summary"`
		Reverses       string `json:"reverses,omitempty"`
		ReversesNumber string `json:"reverses_number,omitempty"`
		Lines          []line `json:"lines"`
	}
	line struct {
		Seq        int      `json:"line_seq"`
		Side       string   `json:"side"`
		Role       string   `json:"role"`
		Account    string   `json:"account"`
		Currency   string   `json:"currency"`
		Amount     string   `json:"amount"`
		BookAmount string   `json:"book_amount"`
		CustomerID string   `json:"customer_id,omitempty"`
		SupplierID string   `json:"supplier_id,omitempty"`
		OrderID    string   `json:"order_id,omitempty"`
		Missing    []string `json:"missing,omitempty"`
	}
)

func standard(b *glexport.Batch) ([]byte, error) {
	p := b.Profile
	d := document{Format: "idp-brant.gl_export.v1", BatchID: b.ID, TargetSystem: p.TargetSystem, Profile: revision{p.ID, p.Revision, p.Hash},
		VoucherWord: p.VoucherWord, BookCurrency: p.Book.Code(), From: kernel.FormatTimestamp(b.From), Until: kernel.FormatTimestamp(b.Until),
		TimeZone: p.Zone.String(), ContentSHA256: b.ContentHash, PreparedBy: b.Prepared.By.ID, PreparedAt: kernel.FormatTimestamp(b.Prepared.At),
		ReleasedBy: b.Released.By.ID, ReleasedAt: kernel.FormatTimestamp(b.Released.At), Rates: []rateLine{}, Vouchers: make([]voucher, len(b.Vouchers))}
	for _, r := range b.Rates {
		d.Rates = append(d.Rates, rateLine{r.Value.From().Code(), r.Value.Rate().String(), revision{r.ID, r.Revision, r.Hash}})
	}
	totals, err := glexport.Totals(b.Vouchers)
	if err != nil {
		return nil, err
	}
	for _, t := range totals {
		d.Totals = append(d.Totals, total{t.Debit.Currency().Code(), t.Debit.Amount(), t.Credit.Amount(), t.BookDebit.Amount(), t.BookCredit.Amount()})
	}
	for i := range b.Vouchers {
		v := &b.Vouchers[i]
		d.Vouchers[i] = voucher{v.ID, v.Seq, v.Date, v.BusinessDate, v.Key.Source, v.Key.ID, v.Key.Seq, v.Number, v.Key.Event, v.Summary, v.Reverses,
			reversedNumber(v), make([]line, len(v.Lines))}
		for k, l := range v.Lines {
			d.Vouchers[i].Lines[k] = line{l.Seq, l.Side, l.Role, l.Account, l.Amount.Currency().Code(), l.Amount.Amount(), l.Book.Amount(), l.Customer,
				l.Supplier, l.Order, l.Missing}
		}
	}
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	err = e.Encode(d)
	return out.Bytes(), err
}

package glfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/glexport"
	"go.idp.xyz/idp-brant/internal/kernel"
)

var (
	cny = kernel.MustCurrency("CNY", 2)
	usd = kernel.MustCurrency("USD", 2)
)

func money(t *testing.T, c kernel.Currency, minor int64) kernel.Money {
	t.Helper()
	m, err := kernel.NewMoney(c, minor)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func act(id string, at time.Time) fr.Act {
	return fr.Act{By: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id}, Epoch: 1, At: at}
}

// released is a batch of a sale in CNY, a receipt in USD, and the reverse of an application the ledger has as 记-0007.
// The voucher word begins as a formula does and holds a quotation mark.
func released(t *testing.T, target string) *glexport.Batch {
	t.Helper()
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 10, 31, 16, 0, 0, 0, time.UTC)
	fact := func(source, id, number string, event string, minutes int, p glexport.Posting) glexport.Fact {
		return glexport.Fact{Key: glexport.Key{Source: source, ID: id, Event: event}, At: from.Add(time.Duration(minutes) * time.Minute), Number: number,
			Posting: p}
	}
	application := glexport.Application{Target: glexport.RoleReceivable, FundParty: "customer.1", Customer: "customer.1", Order: "order.1",
		Taken: money(t, cny, 5000), Given: money(t, cny, 5000), SourceDocument: "RV-1", TargetDocument: "ARS-1"}
	profile := glexport.Profile{ID: "ledger.cn", Revision: 2, Hash: strings.Repeat("a", 64), TargetSystem: target, Book: cny, Zone: zone, VoucherWord: `=记"`}
	accounts := glexport.Accounts{Roles: map[string]glexport.Account{
		glexport.RoleReceivable:       {Code: "1122", Dimensions: []string{glexport.DimensionCustomer, glexport.DimensionOrder}},
		glexport.RoleRevenue:          {Code: "6001"},
		glexport.RoleOutputTax:        {Code: "2221.01"},
		glexport.RoleCustomerAdvances: {Code: "2203", Dimensions: []string{glexport.DimensionCustomer}},
	}, Banks: map[string]string{"bank.usd": "1002.02"}}
	value, err := kernel.ParseExchangeRate(usd, cny, "7.1234")
	if err != nil {
		t.Fatal(err)
	}
	rates := []glexport.Rate{{ID: "usd.cny", Revision: 3, Hash: strings.Repeat("b", 64), Value: value}}
	before, err := glexport.Build("gl.2026-10", profile, accounts, nil,
		[]glexport.Fact{fact(glexport.SourceApplication, "app.1", "", glexport.EventRecorded, -60, application)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	receipt := fact(glexport.SourceFund, "fund.1", "-RV-2", glexport.EventRecorded, 2,
		glexport.Movement{Kind: glexport.MoveReceipt, Party: "customer.1", BankAccount: "bank.usd", Amount: money(t, usd, 100)})
	receipt.BusinessDate = "2026-10-30"
	b, err := glexport.Prepare("gl:2026-11", profile, accounts, rates, from, from.AddDate(0, 1, 0), []glexport.Fact{
		fact(glexport.SourceStatement, "st.1", "ARS-1", glexport.EventRecorded, 1, glexport.Sale{Customer: "customer.1", Order: "",
			Net: money(t, cny, 10000), Tax: money(t, cny, 1300)}),
		receipt,
		fact(glexport.SourceApplication, "app.1", "", glexport.EventReversed, 3, application),
	}, map[glexport.Key]glexport.Voucher{before[0].Key: before[0]}, act("treasury.1", from.AddDate(0, 1, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Release(act("manager.1", from.AddDate(0, 1, 2))); err != nil {
		t.Fatal(err)
	}
	b.Vouchers[2].ReversesPosted = &glexport.Posted{Number: "记-0007", On: "2026-10-31"}
	return b
}

func rendered(t *testing.T, target string) map[string]glexport.File {
	t.Helper()
	files, err := Render(released(t, target))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]glexport.File{}
	for _, f := range files {
		digest := sha256.Sum256(f.Content)
		if out[f.Format] = f; f.SHA256 != hex.EncodeToString(digest[:]) {
			t.Errorf("%s: the hash is not of the content", f.Format)
		}
	}
	return out
}

// Every batch has the standard files, a batch for Kingdee or Yonyou the layout of that ledger besides; the same batch
// gives the same bytes.
func TestTheFilesOfABatch(t *testing.T) {
	for target, want := range map[string][]string{"standard": {"csv", "json"}, "kingdee": {"csv", "json", "kingdee"}, "yonyou": {"csv", "json", "yonyou"}} {
		first, second := rendered(t, target), rendered(t, target)
		if got := slices.Sorted(maps.Keys(first)); !slices.Equal(got, want) {
			t.Errorf("%s: files %v", target, got)
		}
		for format := range first {
			if string(first[format].Content) != string(second[format].Content) || first[format].Name != second[format].Name {
				t.Errorf("%s: %s is not the same twice", target, format)
			}
		}
	}
	if f := rendered(t, "yonyou")["yonyou"]; f.Name != "gl-export_gl_2026-11_yonyou.csv" || f.MediaType != "text/csv; charset=utf-8" {
		t.Errorf("%s of %s", f.Name, f.MediaType)
	}
	if f := rendered(t, "standard")["json"]; f.Name != "gl-export_gl_2026-11.json" || f.MediaType != "application/json; charset=utf-8" {
		t.Errorf("%s of %s", f.Name, f.MediaType)
	}
}

// The CSV files, byte for byte: a byte-order mark, every field quoted, CR LF; text that begins as a formula does is
// marked as text (the voucher word, the receipt's number), a negative amount is a number and stays one.
func TestCSVBytes(t *testing.T) {
	const word = `'=记""`
	for format, want := range map[string][]string{
		"csv": {
			`"batch_id","voucher_id","voucher_seq","voucher_date","business_date","voucher_word","source","source_id","source_seq","source_number","event","summary","reverses","reverses_number","line_seq","side","role","account","currency","amount","rate","book_currency","book_amount","customer_id","supplier_id","order_id","missing"`,
			`"gl:2026-11","gl:2026-11:0001","1","2026-11-01","2026-11-01","` + word + `","settlement_statement","st.1","0","ARS-1","recorded","确认应收 ARS-1","","","1","debit","receivable","1122","CNY","113.00","1","CNY","113.00","customer.1","","","order"`,
			`"gl:2026-11","gl:2026-11:0001","1","2026-11-01","2026-11-01","` + word + `","settlement_statement","st.1","0","ARS-1","recorded","确认应收 ARS-1","","","2","credit","revenue","6001","CNY","100.00","1","CNY","100.00","","","",""`,
			`"gl:2026-11","gl:2026-11:0001","1","2026-11-01","2026-11-01","` + word + `","settlement_statement","st.1","0","ARS-1","recorded","确认应收 ARS-1","","","3","credit","output_tax","2221.01","CNY","13.00","1","CNY","13.00","","","",""`,
			`"gl:2026-11","gl:2026-11:0002","2","2026-11-01","2026-10-30","` + word + `","fund_record","fund.1","0","'-RV-2","recorded","收款 -RV-2","","","1","debit","bank","1002.02","USD","1.00","7.1234","CNY","7.12","","","",""`,
			`"gl:2026-11","gl:2026-11:0002","2","2026-11-01","2026-10-30","` + word + `","fund_record","fund.1","0","'-RV-2","recorded","收款 -RV-2","","","2","credit","customer_advances","2203","USD","1.00","7.1234","CNY","7.12","customer.1","","",""`,
			`"gl:2026-11","gl:2026-11:0003","3","2026-11-01","2026-11-01","` + word + `","application","app.1","0","","reversed","红字冲销 收款 RV-1 核销应收 ARS-1","gl.2026-10:0001","记-0007","1","debit","customer_advances","2203","CNY","-50.00","1","CNY","-50.00","customer.1","","",""`,
			`"gl:2026-11","gl:2026-11:0003","3","2026-11-01","2026-11-01","` + word + `","application","app.1","0","","reversed","红字冲销 收款 RV-1 核销应收 ARS-1","gl.2026-10:0001","记-0007","2","credit","receivable","1122","CNY","-50.00","1","CNY","-50.00","customer.1","","order.1",""`,
		},
		"kingdee": {
			`"凭证日期","会计年度","会计期间","凭证字","凭证号","科目代码","科目名称","币别代码","币别名称","原币金额","借方","贷方","制单","审核","核准","出纳","经办","结算方式","结算号","凭证摘要","数量","数量单位","单价","参考信息","业务日期","往来业务编号","附件数","序号","系统模块","业务描述","汇率类型","汇率","分录序号","核算项目","过账","机制凭证","现金流量"`,
			`"2026-11-01","2026","11","` + word + `","1","1122","","CNY","","113.00","113.00","0","treasury.1","","","","","","","确认应收 ARS-1","0","","0","gl:2026-11:0001","2026-11-01","ARS-1","0","1","","","","1","1","客户---customer.1---","0","",""`,
			`"2026-11-01","2026","11","` + word + `","1","6001","","CNY","","100.00","0","100.00","treasury.1","","","","","","","确认应收 ARS-1","0","","0","gl:2026-11:0001","2026-11-01","ARS-1","0","1","","","","1","2","","0","",""`,
			`"2026-11-01","2026","11","` + word + `","1","2221.01","","CNY","","13.00","0","13.00","treasury.1","","","","","","","确认应收 ARS-1","0","","0","gl:2026-11:0001","2026-11-01","ARS-1","0","1","","","","1","3","","0","",""`,
			`"2026-11-01","2026","11","` + word + `","2","1002.02","","USD","","1.00","7.12","0","treasury.1","","","","","","","收款 -RV-2","0","","0","gl:2026-11:0002","2026-10-30","'-RV-2","0","2","","","","7.1234","1","","0","",""`,
			`"2026-11-01","2026","11","` + word + `","2","2203","","USD","","1.00","0","7.12","treasury.1","","","","","","","收款 -RV-2","0","","0","gl:2026-11:0002","2026-10-30","'-RV-2","0","2","","","","7.1234","2","客户---customer.1---","0","",""`,
			`"2026-11-01","2026","11","` + word + `","3","2203","","CNY","","-50.00","-50.00","0","treasury.1","","","","","","","红字冲销 收款 RV-1 核销应收 ARS-1","0","","0","gl:2026-11:0003","2026-11-01","","0","3","","","","1","1","客户---customer.1---","0","",""`,
			`"2026-11-01","2026","11","` + word + `","3","1122","","CNY","","-50.00","0","-50.00","treasury.1","","","","","","","红字冲销 收款 RV-1 核销应收 ARS-1","0","","0","gl:2026-11:0003","2026-11-01","","0","3","","","","1","2","客户---customer.1---;订单---order.1---","0","",""`,
		},
		"yonyou": {
			`"填制凭证","V800"`,
			`"2026-11-01","` + word + `","1","0","确认应收 ARS-1","1122","113.00","0","0","0","1","treasury.1","","","","","","customer.1","","","","gl:2026-11:0001"` + strings.Repeat(`,""`, 15),
			`"2026-11-01","` + word + `","1","0","确认应收 ARS-1","6001","0","100.00","0","0","1","treasury.1","","","","","","","","","","gl:2026-11:0001"` + strings.Repeat(`,""`, 15),
			`"2026-11-01","` + word + `","1","0","确认应收 ARS-1","2221.01","0","13.00","0","0","1","treasury.1","","","","","","","","","","gl:2026-11:0001"` + strings.Repeat(`,""`, 15),
			`"2026-11-01","` + word + `","2","0","收款 -RV-2","1002.02","7.12","0","0","1.00","7.1234","treasury.1","","","","","","","","","","gl:2026-11:0002"` + strings.Repeat(`,""`, 15),
			`"2026-11-01","` + word + `","2","0","收款 -RV-2","2203","0","7.12","0","1.00","7.1234","treasury.1","","","","","","customer.1","","","","gl:2026-11:0002"` + strings.Repeat(`,""`, 15),
			`"2026-11-01","` + word + `","3","0","红字冲销 收款 RV-1 核销应收 ARS-1","2203","-50.00","0","0","0","1","treasury.1","","","","","","customer.1","","","","gl:2026-11:0003"` + strings.Repeat(`,""`, 15),
			`"2026-11-01","` + word + `","3","0","红字冲销 收款 RV-1 核销应收 ARS-1","1122","0","-50.00","0","0","1","treasury.1","","","","","","customer.1","","","order.1","gl:2026-11:0003"` + strings.Repeat(`,""`, 15),
		},
	} {
		target := format
		if format == "csv" {
			target = "standard"
		}
		got := strings.Split(string(rendered(t, target)[format].Content), "\r\n")
		want = append(want, "")
		want[0] = "\ufeff" + want[0]
		if len(got) != len(want) {
			t.Fatalf("%s: %d rows, want %d", format, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s row %d\n got %s\nwant %s", format, i, got[i], want[i])
			}
		}
	}
}

// Text that a spreadsheet would run is marked as text; anything else is itself.
func TestTextCells(t *testing.T) {
	for in, want := range map[string]string{"=1+1": "'=1+1", "+86": "'+86", "-RV-2": "'-RV-2", "@cmd": "'@cmd", "\t=1": "'\t=1", "\r=1": "'\r=1",
		"": "", "记": "记", "1122": "1122", "a=b": "a=b"} {
		if got := text(in); got != want {
			t.Errorf("%q is written %q, want %q", in, got, want)
		}
	}
}

// Each layout says what it follows, its columns each take a value the package has, and those of a vendor say that no
// import was tried.
func TestLayouts(t *testing.T) {
	for _, format := range []string{glexport.FormatCSV, glexport.FormatKingdee, glexport.FormatYonyou} {
		y, err := load(format)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range y.Columns {
			if _, known := cells[c.Value]; c.Name == "" || (c.Value != "" && (!known || c.Constant != "")) {
				t.Errorf("%s: column %+v", format, c)
			}
		}
		if y.Follows == "" || (format != glexport.FormatCSV) != strings.Contains(y.Follows, "NOT VERIFIED") {
			t.Errorf("%s follows %q", format, y.Follows)
		}
	}
}

// The standard JSON states the batch, its rates and totals, and every voucher with amounts in units of their currency.
func TestStandardJSON(t *testing.T) {
	var d document
	b := released(t, "standard")
	if err := json.Unmarshal(rendered(t, "standard")["json"].Content, &d); err != nil {
		t.Fatal(err)
	}
	if d.Format != "idp-brant.gl_export.v1" || d.BatchID != b.ID || d.Profile != (revision{"ledger.cn", 2, strings.Repeat("a", 64)}) || d.VoucherWord != `=记"` ||
		d.From != "2026-10-31T16:00:00.000000Z" || d.TimeZone != "Asia/Shanghai" || d.ContentSHA256 != b.ContentHash || d.PreparedBy != "treasury.1" ||
		d.ReleasedBy != "manager.1" {
		t.Errorf("head %+v", d)
	}
	if want := []rateLine{{"USD", "7.1234", revision{"usd.cny", 3, strings.Repeat("b", 64)}}}; !slices.Equal(d.Rates, want) {
		t.Errorf("rates %+v", d.Rates)
	}
	if want := []total{{"CNY", "63.00", "63.00", "63.00", "63.00"}, {"USD", "1.00", "1.00", "7.12", "7.12"}}; !slices.Equal(d.Totals, want) {
		t.Errorf("totals %+v", d.Totals)
	}
	if v := d.Vouchers[2]; v.Reverses != "gl.2026-10:0001" || v.ReversesNumber != "记-0007" || v.Lines[1].Amount != "-50.00" || v.Lines[1].OrderID != "order.1" {
		t.Errorf("reverse voucher %+v", v)
	}
	if l := d.Vouchers[0].Lines[0]; !slices.Equal(l.Missing, []string{"order"}) || l.OrderID != "" {
		t.Errorf("line without its order %+v", l)
	}
}

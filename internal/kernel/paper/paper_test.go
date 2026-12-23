package paper

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func TestFigures(t *testing.T) {
	for in, want := range map[string]string{"0": "0", "999": "999", "1000": "1,000", "9780.00": "9,780.00", "1234567.8": "1,234,567.8",
		"-22820.00": "-22,820.00", "100": "100", "": "", "1e5": "1e5", "PCS": "PCS", "12.a": "12.a"} {
		if got := Group(in); got != want {
			t.Errorf("Group(%q) = %q, want %q", in, got, want)
		}
	}
	for _, x := range []struct {
		code   string
		digits int
		minor  int64
		want   string
	}{{"USD", 2, 978000, "USD 9,780.00"}, {"JPY", 0, 9780, "JPY 9,780"}, {"KWD", 3, 9780000, "KWD 9,780.000"}, {"USD", 2, 0, "USD 0.00"}} {
		m, err := kernel.NewMoney(kernel.MustCurrency(x.code, x.digits), x.minor)
		if err != nil {
			t.Fatal(err)
		}
		if got := Money(m); got != x.want {
			t.Errorf("Money = %q, want %q", got, x.want)
		}
	}
	for _, x := range []struct {
		price  string
		digits int
		want   string
	}{{"1.2", 2, "1.20"}, {"1.2345", 2, "1.2345"}, {"120", 0, "120"}, {"1.5", 0, "1.5"}, {"1200", 3, "1,200.000"}} {
		if got := Price(x.price, x.digits); got != x.want {
			t.Errorf("Price(%q, %d) = %q, want %q", x.price, x.digits, got, x.want)
		}
	}
	for in, want := range map[string]string{"0": "", "0.05": "5%", "0.125": "12.5%", "0.00015": "0.015%", "x": ""} {
		if got := Percent(in); got != want {
			t.Errorf("Percent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDays(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, x := range []struct{ at, zone, day, until string }{
		{"2027-01-31T16:00:00Z", "Asia/Shanghai", "2027-02-01", "2027-01-31 24:00 (Asia/Shanghai)"},
		{"2026-12-31T16:00:00.999999Z", "Asia/Shanghai", "2027-01-01", "2026-12-31 24:00 (Asia/Shanghai)"},
		{"2026-12-23T15:59:59Z", "Asia/Shanghai", "2026-12-23", "2026-12-23 23:59:59 (Asia/Shanghai)"},
		{"2026-12-23T09:30:00Z", "Europe/Berlin", "2026-12-23", "2026-12-23 10:30 (Europe/Berlin)"},
		{"2026-03-01T00:00:00Z", "UTC", "2026-03-01", "2026-02-28 24:00 (UTC)"},
	} {
		day, err := Day(at(x.at), x.zone)
		until, err2 := Until(at(x.at), x.zone)
		if err != nil || err2 != nil || day != x.day || until != x.until {
			t.Errorf("%s in %s: %q %q (%v, %v), want %q %q", x.at, x.zone, day, until, err, err2, x.day, x.until)
		}
	}
	for _, zone := range []string{"", "Local", "No/Where"} {
		if _, err := Day(at("2026-12-23T00:00:00Z"), zone); err == nil {
			t.Errorf("zone %q counts a day", zone)
		}
		if _, err := Until(at("2026-12-23T00:00:00Z"), zone); err == nil {
			t.Errorf("zone %q names an end", zone)
		}
	}
}

func TestStageWords(t *testing.T) {
	for _, x := range []struct {
		s      Stage
		en, zh string
	}{
		{Stage{Trigger: "order_confirmed"}, "on confirmation of the order", "订单确认时"},
		{Stage{Trigger: "order_confirmed", Days: 7, DayBasis: "working"}, "within 7 working days after confirmation of the order", "订单确认后 7 个工作日内"},
		{Stage{Trigger: "before_shipment"}, "before shipment", "出运前"},
		{Stage{Trigger: "before_shipment", Days: 1}, "1 calendar day before shipment", "出运前 1 个日历日"},
		{Stage{Trigger: "after_shipment"}, "on shipment", "出运时"},
		{Stage{Trigger: "after_shipment", Days: 60, DayBasis: "calendar"}, "within 60 calendar days after shipment", "出运后 60 个日历日内"},
		{Stage{Trigger: "after_shipment", Instrument: "letter_of_credit"}, "after shipment, by irrevocable letter of credit",
			"出运后，以不可撤销信用证支付"},
		{Stage{Trigger: "after_shipment", Instrument: "documents_against_payment"}, "after shipment, by documents against payment (D/P)",
			"出运后，付款交单（D/P）"},
		{Stage{Trigger: "after_shipment", Days: 90, Instrument: "documents_against_acceptance"},
			"within 90 calendar days after shipment, by documents against acceptance (D/A)", "出运后 90 个日历日内，承兑交单（D/A）"},
		{Stage{Trigger: "after_invoice"}, "on the date of the invoice", "开票当日"},
		{Stage{Trigger: "after_invoice", Days: 30}, "within 30 calendar days after the date of the invoice", "开票后 30 个日历日内"},
		{Stage{Trigger: "some_day", Days: 2, Instrument: "bank_draft"}, "some day, 2 calendar days, by bank draft", "some day，2 个日历日，bank draft"},
		{Stage{Trigger: "some_day"}, "some day", "some day"},
	} {
		if en, zh := x.s.When(En), x.s.When(ZhCN); en != x.en || zh != x.zh {
			t.Errorf("%+v: %q %q, want %q %q", x.s, en, zh, x.en, x.zh)
		}
	}
}

func TestWords(t *testing.T) {
	for _, x := range []struct{ got, want string }{
		{Terms("FOB", "Shanghai, China", "2020"), "FOB Shanghai, China (Incoterms 2020)"},
		{Terms("EXW", " ", "Incoterms 2020"), "EXW (Incoterms 2020)"},
		{Dated(En, "SC-1", "2026-12-20"), "SC-1 of 2026-12-20"}, {Dated(ZhCN, "SC-1", "2026-12-20"), "SC-1（2026-12-20）"}, {Dated(En, "SC-1", ""), "SC-1"},
		{Cell("Panel | 60 x 60\n4000K "), "Panel / 60 x 60 4000K"},
		{Country(En, "CN"), "China"}, {Country(ZhCN, "DE"), "德国"}, {Country(En, "US-NY"), "United States of America, NY"}, {Country(En, "TV"), "TV"},
	} {
		if x.got != x.want {
			t.Errorf("%q, want %q", x.got, x.want)
		}
	}
	for code := range countries {
		if !kernel.ValidCountryCode(code) {
			t.Errorf("%s is no ISO 3166-1 code", code)
		}
	}
}

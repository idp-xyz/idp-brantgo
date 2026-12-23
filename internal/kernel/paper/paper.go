// Package paper puts the figures, days and terms of a document into the form a customer reads: the
// documents TRD renders (quotation, sales contract, proforma invoice) and those FUL renders
// (commercial invoice, packing list) say one thing in one way, in en and, for FUL's, in zh-CN.
//
// Every function is pure and deterministic: no clock, no locale library, no map order. The words are the
// ones a renderer version prints, so a change here is a change of what new documents say; a document
// already sealed keeps its bytes.
package paper

import (
	"errors"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // a day is counted in a named zone wherever the program runs

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The languages the words exist in. Any other is printed in En.
const (
	En   = "en"
	ZhCN = "zh-CN"
)

// Group prints figure, a decimal number in plain digits, with a comma between thousands: "9780.00" is
// "9,780.00". Text that is no such number is returned as it is.
func Group(figure string) string {
	sign, rest := "", figure
	if strings.HasPrefix(rest, "-") {
		sign, rest = "-", rest[1:]
	}
	whole, fraction, dotted := strings.Cut(rest, ".")
	if whole == "" || strings.Trim(whole, "0123456789") != "" || strings.Trim(fraction, "0123456789") != "" {
		return figure
	}
	var b strings.Builder
	b.WriteString(sign)
	for i, d := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	if dotted {
		b.WriteString("." + fraction)
	}
	return b.String()
}

// Amount prints m in the currency's digits with thousands separators, without its code: "9,780.00",
// "9,780" JPY, "9,780.000" KWD.
func Amount(m kernel.Money) string { return Group(m.Amount()) }

// Money prints m with its currency's code before it: "USD 9,780.00".
func Money(m kernel.Money) string { return m.Currency().Code() + " " + Amount(m) }

// Price prints a unit price, an exact decimal, with at least the currency's minor digits ("1.2" is
// "1.20" USD and "1.2345" stays) and thousands separators.
func Price(price string, minorDigits int) string {
	_, fraction, dotted := strings.Cut(price, ".")
	if n := minorDigits - len(fraction); n > 0 {
		if !dotted {
			price += "."
		}
		price += strings.Repeat("0", n)
	}
	return Group(price)
}

// Percent prints a ratio as a percentage: "0.05" is "5%". It is "" for a ratio of zero and for text that
// is no ratio.
func Percent(ratio string) string {
	d, err := kernel.ParseDecimal(ratio, kernel.PriceFormat)
	if err != nil || d.IsZero() {
		return ""
	}
	s, _ := d.Mul(kernel.DecimalFromInt(100)).Exact()
	return s + "%"
}

// Day is the calendar day of instant at in the IANA time zone zone: "2026-12-23".
func Day(at time.Time, zone string) (string, error) {
	z, err := location(zone)
	if err != nil {
		return "", err
	}
	return at.In(z).Format(time.DateOnly), nil
}

// Until names the instant at, at which something ends, as a day and a time in zone: midnight is 24:00 of
// the day before, "2027-01-31 24:00 (Asia/Shanghai)". A fraction of a second is left out, so the instant
// named is never after at.
func Until(at time.Time, zone string) (string, error) {
	z, err := location(zone)
	if err != nil {
		return "", err
	}
	t := at.In(z).Truncate(time.Second)
	clock := "15:04"
	if t.Second() != 0 {
		clock = "15:04:05"
	}
	text := t.Format(time.DateOnly + " " + clock)
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
		text = time.Date(t.Year(), t.Month(), t.Day()-1, 12, 0, 0, 0, time.UTC).Format(time.DateOnly) + " 24:00"
	}
	return text + " (" + zone + ")", nil
}

func location(zone string) (*time.Location, error) {
	if zone == "" || zone == "Local" {
		return nil, errors.New("paper: a day is counted in a named time zone")
	}
	return time.LoadLocation(zone)
}

// Dated is a document's number and the day it is of: "SC-2026-0001 of 2026-12-20". Without a day it is
// the number.
func Dated(language, number, day string) string {
	switch {
	case day == "":
		return number
	case language == ZhCN:
		return number + "（" + day + "）"
	}
	return number + " of " + day
}

// Terms prints trade terms: "FOB Shanghai, China (Incoterms 2020)".
func Terms(incoterm, place, edition string) string {
	if place = strings.TrimSpace(place); place != "" {
		incoterm += " " + place
	}
	return incoterm + " (Incoterms " + strings.TrimSpace(strings.TrimPrefix(edition, "Incoterms")) + ")"
}

// Cell prints text as one cell of a row whose cells are separated by " | ": on one line and without the
// separator.
func Cell(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "|", "/")), " ")
}

// Stage says when a payment stage is due and what it is paid by (POL PaymentStage). DayBasis is calendar,
// working or "" (calendar). Instrument is "" for a bank transfer.
type Stage struct {
	Trigger    string
	Days       int
	DayBasis   string
	Instrument string
}

// When says when s is due: "on confirmation of the order", "within 60 calendar days after shipment", and,
// for a stage that is not paid by a transfer, by what: "…, by irrevocable letter of credit".
func (s Stage) When(language string) string {
	if language == ZhCN {
		return s.whenZh()
	}
	basis := "calendar"
	if s.DayBasis == "working" {
		basis = "working"
	}
	days := strconv.Itoa(s.Days) + " " + basis + " day"
	if s.Days != 1 {
		days += "s"
	}
	var text string
	switch s.Trigger {
	case "order_confirmed":
		text = "on confirmation of the order"
		if s.Days > 0 {
			text = "within " + days + " after confirmation of the order"
		}
	case "before_shipment":
		text = "before shipment"
		if s.Days > 0 {
			text = days + " before shipment"
		}
	case "after_shipment":
		switch {
		case s.Days > 0:
			text = "within " + days + " after shipment"
		case s.Instrument != "":
			text = "after shipment" // the documents are presented to the bank once the goods are shipped
		default:
			text = "on shipment"
		}
	case "after_invoice":
		text = "on the date of the invoice"
		if s.Days > 0 {
			text = "within " + days + " after the date of the invoice"
		}
	default:
		text = spaced(s.Trigger)
		if s.Days > 0 {
			text += ", " + days
		}
	}
	switch s.Instrument {
	case "":
	case "letter_of_credit":
		text += ", by irrevocable letter of credit"
	case "documents_against_payment":
		text += ", by documents against payment (D/P)"
	case "documents_against_acceptance":
		text += ", by documents against acceptance (D/A)"
	default:
		text += ", by " + spaced(s.Instrument)
	}
	return text
}

func (s Stage) whenZh() string {
	days := strconv.Itoa(s.Days) + " 个日历日"
	if s.DayBasis == "working" {
		days = strconv.Itoa(s.Days) + " 个工作日"
	}
	var text string
	switch s.Trigger {
	case "order_confirmed":
		text = "订单确认时"
		if s.Days > 0 {
			text = "订单确认后 " + days + "内"
		}
	case "before_shipment":
		text = "出运前"
		if s.Days > 0 {
			text = "出运前 " + days
		}
	case "after_shipment":
		switch {
		case s.Days > 0:
			text = "出运后 " + days + "内"
		case s.Instrument != "":
			text = "出运后"
		default:
			text = "出运时"
		}
	case "after_invoice":
		text = "开票当日"
		if s.Days > 0 {
			text = "开票后 " + days + "内"
		}
	default:
		text = spaced(s.Trigger)
		if s.Days > 0 {
			text += "，" + days
		}
	}
	switch s.Instrument {
	case "":
	case "letter_of_credit":
		text += "，以不可撤销信用证支付"
	case "documents_against_payment":
		text += "，付款交单（D/P）"
	case "documents_against_acceptance":
		text += "，承兑交单（D/A）"
	default:
		text += "，" + spaced(s.Instrument)
	}
	return text
}

func spaced(code string) string { return strings.ReplaceAll(code, "_", " ") }

// Country names an ISO 3166-1 country in language, "China" for CN, or one of its subdivisions, "United
// States of America, NY" for US-NY. A country that has no name here is printed by its code.
func Country(language, code string) string {
	country, part, divided := strings.Cut(code, "-")
	names, ok := countries[country]
	if !ok {
		return code
	}
	name := names[0]
	if language == ZhCN {
		name = names[1]
	}
	if divided {
		return name + ", " + part
	}
	return name
}

// countries are the English and Chinese short names of the countries the papers name in words.
var countries = map[string][2]string{
	"AE": {"United Arab Emirates", "阿拉伯联合酋长国"}, "AR": {"Argentina", "阿根廷"}, "AT": {"Austria", "奥地利"},
	"AU": {"Australia", "澳大利亚"}, "BD": {"Bangladesh", "孟加拉国"}, "BE": {"Belgium", "比利时"}, "BG": {"Bulgaria", "保加利亚"},
	"BR": {"Brazil", "巴西"}, "CA": {"Canada", "加拿大"}, "CH": {"Switzerland", "瑞士"}, "CL": {"Chile", "智利"},
	"CN": {"China", "中国"}, "CO": {"Colombia", "哥伦比亚"}, "CZ": {"Czechia", "捷克"}, "DE": {"Germany", "德国"},
	"DK": {"Denmark", "丹麦"}, "EE": {"Estonia", "爱沙尼亚"}, "EG": {"Egypt", "埃及"}, "ES": {"Spain", "西班牙"},
	"FI": {"Finland", "芬兰"}, "FR": {"France", "法国"}, "GB": {"United Kingdom", "英国"}, "GR": {"Greece", "希腊"},
	"HK": {"Hong Kong, China", "中国香港"}, "HR": {"Croatia", "克罗地亚"}, "HU": {"Hungary", "匈牙利"}, "ID": {"Indonesia", "印度尼西亚"},
	"IE": {"Ireland", "爱尔兰"}, "IL": {"Israel", "以色列"}, "IN": {"India", "印度"}, "IT": {"Italy", "意大利"},
	"JP": {"Japan", "日本"}, "KE": {"Kenya", "肯尼亚"}, "KH": {"Cambodia", "柬埔寨"}, "KR": {"Republic of Korea", "韩国"},
	"KW": {"Kuwait", "科威特"}, "KZ": {"Kazakhstan", "哈萨克斯坦"}, "LT": {"Lithuania", "立陶宛"}, "LU": {"Luxembourg", "卢森堡"},
	"LV": {"Latvia", "拉脱维亚"}, "MA": {"Morocco", "摩洛哥"}, "MO": {"Macao, China", "中国澳门"}, "MX": {"Mexico", "墨西哥"},
	"MY": {"Malaysia", "马来西亚"}, "NG": {"Nigeria", "尼日利亚"}, "NL": {"Netherlands", "荷兰"}, "NO": {"Norway", "挪威"},
	"NZ": {"New Zealand", "新西兰"}, "PE": {"Peru", "秘鲁"}, "PH": {"Philippines", "菲律宾"}, "PK": {"Pakistan", "巴基斯坦"},
	"PL": {"Poland", "波兰"}, "PT": {"Portugal", "葡萄牙"}, "QA": {"Qatar", "卡塔尔"}, "RO": {"Romania", "罗马尼亚"},
	"RS": {"Serbia", "塞尔维亚"}, "SA": {"Saudi Arabia", "沙特阿拉伯"}, "SE": {"Sweden", "瑞典"}, "SG": {"Singapore", "新加坡"},
	"SI": {"Slovenia", "斯洛文尼亚"}, "SK": {"Slovakia", "斯洛伐克"}, "TH": {"Thailand", "泰国"}, "TR": {"Türkiye", "土耳其"},
	"UA": {"Ukraine", "乌克兰"}, "US": {"United States of America", "美国"}, "UZ": {"Uzbekistan", "乌兹别克斯坦"},
	"VN": {"Viet Nam", "越南"}, "ZA": {"South Africa", "南非"},
}

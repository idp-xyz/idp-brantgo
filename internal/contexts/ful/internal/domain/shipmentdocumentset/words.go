package shipmentdocumentset

import (
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/kernel/paper"
)

// # shipment-text/0.3.0
//
// A commercial invoice and a packing list as the customer, their bank and their customs broker need them,
// and none of our IDs, revisions, hashes, codes and instants: the version's content keeps those. Both
// languages say the same (CN-AT17). A commercial invoice lists the sections of 0.2.0, a packing list those
// of 0.1.0; a section with nothing to say is left out. The goods, totals and payment terms are printed as
// TRD's order-text/0.3.0 prints them (package paper). The en layout:
//
//	seller      Seller: <legal name>
//	            <address>
//	            Registration: <registration no> | Country: China
//	buyer, consignee, notify (as 0.1.0)
//	identity    Number: <number>
//	            Version: <version>                                       (above 1)
//	            Date: <day of the preparation>
//	            Sales contract: <number>[ of <day>]                      (else, while the order has no number,
//	            Quotation: <number>)
//	            Buyer's order number: <number>                           (when the acceptance states one)
//	            Original order: <old number> of <contract date>          (an opening order)
//	shipment    Booking: <number> | Vessel: <vessel> | Voyage: <voyage> | ETD: <date>    (what is known of it)
//	            Port of loading: <UN/LOCODE> | Port of discharge: <UN/LOCODE>
//	lines       Goods (amounts in USD):                                                  (CI; package paper)
//	            No. | Item | Description | Quantity | Unit price[ | Discount] | Amount
//	            1 | <sku_id> | <name> | 10,000 PCS | 1.20[ | 5%] | 11,400.00
//	packages    Packages (weight and volume of each carton):                             (PL)
//	            Carton No. | Cartons | Contents of each carton | N.W. (kg) | G.W. (kg) | Volume (cbm)
//	            1-500 | 500 | <sku_id> <name>, 20 PCS[; ...] | 8.5 | 9.2 | 0.045
//	totals      Quantity: 10,000 PCS[; ...]                                              (CI)
//	            Net: USD 11,400.00
//	            Tax: USD 0.00
//	            Total: USD 11,400.00
//	            (PL) Cartons: 500
//	            Quantity: 10,000 PCS[; ...]
//	            N.W.: 4,250 kg | G.W.: 4,600 kg | Volume: 22.5 cbm
//	terms       Terms: FOB Shanghai, China (Incoterms 2020)                              (CI)
//	            Payment terms:
//	            30% on confirmation of the order
//	            70% within 60 calendar days after shipment
//	            (an opening order whose plan was stated stage by stage: 30% of the original order: settled)
//	bank        (as 0.2.0 without "Bank account record", and a stage by its share and words)
//	marks, clauses, notes (as 0.1.0)
//	signatures  Signature:
//	            Seller: <legal name>
//
// The day is counted in the time zone of the number sequence the version is numbered from (POL
// NumberSequence.TimeZone), as TRD counts the days of its documents; the content keeps both the instant and
// the day. The day of the sales contract is the one its paper prints.

type wordLabels struct {
	language                                     string
	contract, quotation, customerOrder, original string
	packages                                     string
	packageHead                                  []string
	contentComma                                 string
	paymentHead, ofOriginal, settled, signature  string
}

var wordLayouts = map[string]wordLabels{
	LanguageEn: {language: paper.En, contract: "Sales contract: ", quotation: "Quotation: ", customerOrder: "Buyer's order number: ",
		original: "Original order: ", packages: "Packages (weight and volume of each carton):",
		packageHead:  []string{"Carton No.", "Cartons", "Contents of each carton", "N.W. (kg)", "G.W. (kg)", "Volume (cbm)"},
		contentComma: ", ", paymentHead: "Payment terms:", ofOriginal: " of the original order", settled: ": settled", signature: "Signature:"},
	LanguageZhCN: {language: paper.ZhCN, contract: "销售合同：", quotation: "报价单：", customerOrder: "买方订单号：", original: "原订单：",
		packages:     "包装（每箱的重量和体积）：",
		packageHead:  []string{"箱号", "箱数", "每箱内容", "净重（千克）", "毛重（千克）", "体积（立方米）"},
		contentComma: "，", paymentHead: "付款条件：", ofOriginal: "（按原订单）", settled: "：已结清", signature: "签署："},
}

// InWords reports whether req's templates print the words a customer reads (shipment-text/0.3.0).
func InWords(req Request) bool {
	return len(req.Templates) > 0 && req.Templates[0].RendererVersion == RendererVersion030
}

// inTheWords prints section name of content c in shipment-text/0.3.0: w has its words, l the labels it shares
// with the older versions. No line: the section has nothing to say.
func inTheWords(w wordLabels, l labels, t Template, c *Content, name string) []string {
	switch name {
	case "seller":
		return []string{l.seller + c.Seller.Name, c.Seller.Address, l.registration + c.Seller.RegistrationNo + l.sep + l.country +
			paper.Country(w.language, c.Seller.Country)}
	case "identity":
		return w.identity(l, c)
	case "shipment":
		return shipmentWords(l, c)
	case "lines":
		lines := make([]paper.Line, len(c.Lines))
		for i, x := range c.Lines {
			lines[i] = paper.Line{ID: x.LineID, Code: x.SkuID, Name: x.Names[t.Language], Quantity: x.Quantity, Unit: x.UnitID, UnitPrice: x.UnitPrice,
				PriceBasis: x.PriceBasisQuantity, Discount: x.DiscountRatio, Sums: paper.Sums{Net: x.NetMinor, Tax: x.TaxMinor, Payable: x.PayableMinor}}
		}
		out, err := paper.Goods(w.language, currency(c), lines, nil)
		if err != nil {
			panic("shipmentdocumentset: amounts composed from minor units: " + err.Error())
		}
		return out
	case "packages":
		out := []string{w.packages, paper.Row(w.packageHead...)}
		for _, p := range c.Packages {
			contents := make([]string, len(p.Contents))
			for i, x := range p.Contents {
				contents[i] = x.SkuID + " " + lineName(c, x.LineID, t.Language) + w.contentComma + paper.Quantity(x.QuantityPerCarton, x.UnitID)
			}
			out = append(out, paper.Row(cartonRange(p), paper.Group(strconv.FormatInt(p.Cartons, 10)), strings.Join(contents, l.semicolon),
				paper.Group(p.NetWeightKg), paper.Group(p.GrossWeightKg), paper.Group(p.VolumeCbm)))
		}
		return out
	case "totals":
		return w.totals(l, c)
	case "terms":
		out := []string{l.terms + paper.Terms(c.Terms.Incoterm, c.Terms.PlaceName, c.Terms.Edition)}
		if len(c.Terms.Payments) > 0 {
			out = append(out, w.paymentHead)
		}
		for _, p := range c.Terms.Payments {
			out = append(out, w.stage(c, p))
		}
		return out
	case sectionBank:
		var here, elsewhere []string
		for _, p := range c.Terms.Payments {
			switch {
			case p.Settled:
			case p.Instrument == "":
				here = append(here, w.stage(c, p))
			default:
				elsewhere = append(elsewhere, w.stage(c, p))
			}
		}
		return bankLines(l, c.Bank, "", here, elsewhere)
	case "signatures":
		return []string{w.signature, l.sellerSign + c.Seller.Name}
	case "clauses":
		if len(t.Clauses) == 0 {
			return nil
		}
	case "notes":
		if strings.TrimSpace(t.FooterNote) == "" {
			return nil
		}
	}
	return strings.Split(section(l, t, c, name), "\n") // the parties, the marks, the clauses and the note are the same in every version
}

func (w wordLabels) identity(l labels, c *Content) []string {
	out := []string{l.number + c.Number}
	add := func(label, value string) {
		if value != "" {
			out = append(out, label+value)
		}
	}
	if c.Version > 1 {
		add(l.version, strconv.FormatInt(c.Version, 10))
	}
	add(l.date, c.Day)
	if r := c.References; r != nil {
		add(w.contract, paper.Dated(w.language, r.ContractNumber, r.ContractDate))
		if r.ContractNumber == "" {
			add(w.quotation, r.QuotationNumber)
		}
		add(w.customerOrder, r.CustomerOrderNumber)
		if r.OriginalNumber != "" {
			add(w.original, paper.Dated(w.language, r.OriginalNumber, r.OriginalDate))
		}
	}
	return out
}

// shipmentWords prints what is known of the booking and the ports.
func shipmentWords(l labels, c *Content) []string {
	var out []string
	add := func(pairs ...string) {
		var known []string
		for i := 0; i < len(pairs); i += 2 {
			if strings.TrimSpace(pairs[i+1]) != "" {
				known = append(known, pairs[i]+pairs[i+1])
			}
		}
		if len(known) > 0 {
			out = append(out, strings.Join(known, l.sep))
		}
	}
	if b := c.Booking; b != nil {
		add(l.booking, b.Number, l.vessel, b.Vessel, l.voyage, b.Voyage, l.etd, b.ETD)
	}
	add(l.loading, c.PortOfLoading, l.discharge, c.PortOfDischarge)
	return out
}

func (w wordLabels) totals(l labels, c *Content) []string {
	quantities := make([]string, len(c.Totals.Quantities))
	for i, x := range c.Totals.Quantities {
		quantities[i] = paper.Quantity(x.Quantity, x.UnitID)
	}
	quantity := l.quantity + strings.Join(quantities, l.semicolon)
	if c.DocumentKind == KindPackingList {
		return []string{l.cartons + paper.Group(strconv.FormatInt(c.Totals.Cartons, 10)), quantity, l.nwTotal + paper.Group(c.Totals.NetWeightKg) + " kg" + l.sep +
			l.gwTotal + paper.Group(c.Totals.GrossWeightKg) + " kg" + l.sep + l.vol + paper.Group(c.Totals.VolumeCbm) + l.cbm}
	}
	sums, err := paper.Totals(w.language, currency(c), paper.Sums{Net: c.Totals.NetMinor, Tax: c.Totals.TaxMinor, Payable: c.Totals.PayableMinor})
	if err != nil {
		panic("shipmentdocumentset: totals composed from minor units: " + err.Error())
	}
	return append([]string{quantity}, sums...)
}

// stage prints a payment stage by its share and when it is due: "70% within 60 calendar days after shipment".
func (w wordLabels) stage(c *Content, p StageContent) string {
	share := p.Percent + "%"
	if c.Terms.OriginalShares {
		share += w.ofOriginal
	}
	if p.Settled {
		return share + w.settled
	}
	return share + " " + paper.Stage{Trigger: p.Trigger, Days: p.Days, DayBasis: p.DayBasis, Instrument: p.Instrument}.When(w.language)
}

// currency is a commercial invoice's currency, which its composition checked.
func currency(c *Content) kernel.Currency {
	return kernel.MustCurrency(c.Currency.Code, c.Currency.MinorUnits)
}

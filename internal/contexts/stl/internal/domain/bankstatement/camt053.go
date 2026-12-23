package bankstatement

import (
	"bytes"
	"encoding/xml"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What this reader takes of camt.053.001, in every version: the party of a transaction stands directly under Dbtr or Cdtr
// up to version 7 and under Pty from version 8 on, an entry's status is a text up to version 6 and a code from then on.
type camtDocument struct {
	XMLName    xml.Name
	Statements []camtStatement `xml:"BkToCstmrStmt>Stmt"`
}

type camtStatement struct {
	ID               string        `xml:"Id"`
	ElectronicNumber string        `xml:"ElctrncSeqNb"`
	LegalNumber      string        `xml:"LglSeqNb"`
	Account          camtAccount   `xml:"Acct"`
	Balances         []camtBalance `xml:"Bal"`
	Entries          []camtEntry   `xml:"Ntry"`
}

type camtDate struct {
	Day     string `xml:"Dt"`
	Instant string `xml:"DtTm"`
}

type camtAccount struct {
	IBAN     string `xml:"Id>IBAN"`
	Other    string `xml:"Id>Othr>Id"`
	Currency string `xml:"Ccy"`
}

type camtAmount struct {
	Currency string `xml:"Ccy,attr"`
	Value    string `xml:",chardata"`
}

type camtBalance struct {
	Kind   string     `xml:"Tp>CdOrPrtry>Cd"`
	Amount camtAmount `xml:"Amt"`
	Mark   string     `xml:"CdtDbtInd"`
	Date   camtDate   `xml:"Dt"`
}

type camtEntry struct {
	Amount camtAmount `xml:"Amt"`
	Mark   string     `xml:"CdtDbtInd"`
	Status struct {
		Code string `xml:"Cd"`
		Text string `xml:",chardata"`
	} `xml:"Sts"`
	Booked       camtDate          `xml:"BookgDt"`
	Value        camtDate          `xml:"ValDt"`
	Reference    string            `xml:"AcctSvcrRef"`
	Transactions []camtTransaction `xml:"NtryDtls>TxDtls"`
	Text         string            `xml:"AddtlNtryInf"`
}

type camtTransaction struct {
	Reference       string      `xml:"Refs>AcctSvcrRef"`
	EndToEnd        string      `xml:"Refs>EndToEndId"`
	Debtor          camtParty   `xml:"RltdPties>Dbtr"`
	DebtorAccount   camtAccount `xml:"RltdPties>DbtrAcct"`
	Creditor        camtParty   `xml:"RltdPties>Cdtr"`
	CreditorAccount camtAccount `xml:"RltdPties>CdtrAcct"`
	Remittance      []string    `xml:"RmtInf>Ustrd"`
	Structured      []string    `xml:"RmtInf>Strd>CdtrRefInf>Ref"`
	Text            string      `xml:"AddtlTxInf"`
}

type camtParty struct {
	Name  string `xml:"Nm"`
	Party string `xml:"Pty>Nm"`
}

const camtNamespace = "urn:iso:std:iso:20022:tech:xsd:camt.053.001."

var (
	errDeclaration = errors.New("a document type declaration")
	camtDay        = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})(T.*|Z|[+-]\d{2}:\d{2})?$`)
	camtDecimal    = regexp.MustCompile(`^(\d{1,15})(?:\.(\d{1,8}))?$`)
	currencyCode   = regexp.MustCompile(`^[A-Z]{3}$`)
)

// plainXML passes on the tokens of a document without a document type declaration: such a declaration can define
// entities, and a bank statement has none.
type plainXML struct{ d *xml.Decoder }

func (p plainXML) Token() (xml.Token, error) {
	t, err := p.d.Token()
	if _, ok := t.(xml.Directive); ok {
		return nil, errDeclaration
	}
	return t, err
}

// ReadCamt053 reads the statements of a camt.053.001 document of any version: the opening booked balance (OPBD, or PRCD
// when the bank states the one before) and the closing booked balance (CLBD), and a line for each booked entry (Ntry,
// status BOOK); one that is pending or for information is none. An entry's CdtDbtInd says whether money came in, for a
// reversal too. The entry's account servicer reference is the bank's reference. The other party, its account and the end
// to end reference are those of the entry's one transaction: an entry for several states none. The number is the
// statement's sequence number, or its Id; its period is that of the two balances. No external entity and no document type
// declaration is read.
func ReadCamt053(content []byte) ([]Stated, error) {
	d := xml.NewDecoder(bytes.NewReader(content))
	d.Strict = true
	var doc camtDocument
	err := xml.NewTokenDecoder(plainXML{d}).Decode(&doc)
	switch {
	case errors.Is(err, errDeclaration):
		return nil, unreadable("The XML document has a document type declaration: a bank statement has none")
	case !utf8.Valid(content), err != nil && strings.Contains(err.Error(), "CharsetReader"):
		return nil, unreadable("The XML document is read as UTF-8, this one is in another encoding")
	case err != nil:
		return nil, unreadable("The file is no well-formed XML document")
	case doc.XMLName.Local != "Document" || !strings.HasPrefix(doc.XMLName.Space, camtNamespace):
		return nil, unreadable("The XML document is no bank statement of the format camt.053.001")
	case len(doc.Statements) == 0 || len(doc.Statements) > maxStatements:
		return nil, unreadable("The document holds " + strconv.Itoa(len(doc.Statements)) + " statements, it can hold 1 to " + strconv.Itoa(maxStatements))
	}
	out := make([]Stated, len(doc.Statements))
	for i := range doc.Statements {
		if out[i], err = doc.Statements[i].stated("Statement " + strconv.Itoa(i+1) + " of the file"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (c camtStatement) stated(which string) (Stated, error) {
	s := Stated{Number: first(c.ElectronicNumber, c.LegalNumber, c.ID), Account: first(c.Account.IBAN, c.Account.Other), Currency: first(c.Account.Currency)}
	refuse := func(reason string) (Stated, error) { return Stated{}, unreadable(which + " " + reason) }
	var opening, closing *camtBalance
	for i := range c.Balances {
		b := &c.Balances[i]
		switch strings.TrimSpace(b.Kind) {
		case "OPBD":
			opening = b
		case "PRCD":
			if opening == nil {
				opening = b
			}
		case "CLBD":
			closing = b
		}
	}
	switch {
	case s.Account == "":
		return refuse("states no account")
	case utf8.RuneCountInString(s.Number) > MaxNumber:
		return refuse("has a number of more than " + strconv.Itoa(MaxNumber) + " characters")
	case opening == nil || closing == nil:
		return refuse("states no opening (OPBD) or no closing balance (CLBD)")
	}
	if s.Currency == "" {
		s.Currency = strings.TrimSpace(opening.Amount.Currency)
	}
	for _, b := range []struct {
		at   *camtBalance
		to   **kernel.Decimal
		day  *time.Time
		name string
	}{{opening, &s.Opening, &s.From, "opening"}, {closing, &s.Closing, &s.Until, "closing"}} {
		d, direction, ok := b.at.Amount.read(b.at.Mark)
		at, dated := b.at.Date.day()
		if !ok || !dated {
			return refuse("states its " + b.name + " balance without an amount, a mark (CRDT or DBIT) or a day")
		}
		if strings.TrimSpace(b.at.Amount.Currency) != s.Currency {
			return refuse("states its " + b.name + " balance in another currency than its account's")
		}
		d = signed(direction, d)
		*b.to, *b.day = &d, at
	}
	for i := range c.Entries {
		e, booked, reason := c.Entries[i].entry(s.Currency)
		if reason != "" {
			return refuse("entry " + strconv.Itoa(i+1) + " " + reason)
		}
		if !booked {
			continue
		}
		if len(s.Entries) == MaxLines {
			return Stated{}, tooLong()
		}
		s.Entries = append(s.Entries, e)
	}
	return s, nil
}

// entry reads an entry, booked or not, and says what is wrong with it.
func (c camtEntry) entry(currency string) (e Entry, booked bool, reason string) {
	if first(c.Status.Code, c.Status.Text) != "BOOK" {
		return Entry{}, false, ""
	}
	d, direction, ok := c.Amount.read(c.Mark)
	switch {
	case !ok:
		return Entry{}, true, "states no amount or no mark (CRDT or DBIT)"
	case strings.TrimSpace(c.Amount.Currency) != currency:
		return Entry{}, true, "is in another currency than the statement"
	}
	e = Entry{Direction: direction, Amount: d, BankReference: line(c.Reference, MaxReference+1)}
	value, valued := c.Value.day()
	bookedOn, dated := c.Booked.day()
	switch {
	case !valued && !dated:
		return Entry{}, true, "states neither a booking date nor a value date"
	case !valued:
		value = bookedOn
	case !dated:
		bookedOn = value
	}
	e.Value, e.Booked = value, bookedOn
	parts := []string{c.Text}
	for _, t := range c.Transactions {
		if len(parts) > MaxText {
			break
		}
		parts = append(append(append(parts, t.Remittance...), t.Structured...), t.Text)
	}
	if len(c.Transactions) == 1 {
		t := c.Transactions[0]
		party, account := t.Debtor, t.DebtorAccount
		if direction == fr.Out {
			party, account = t.Creditor, t.CreditorAccount
		}
		e.CounterpartyName, e.CounterpartyAccount = first(party.Name, party.Party), first(account.IBAN, account.Other)
		if own := line(t.EndToEnd, MaxReference); own != "NOTPROVIDED" {
			e.OwnerReference = own
		}
		if e.BankReference == "" {
			e.BankReference = line(t.Reference, MaxReference+1)
		}
	}
	if utf8.RuneCountInString(e.BankReference) > MaxReference {
		return Entry{}, true, "has a reference of the bank of more than " + strconv.Itoa(MaxReference) + " characters"
	}
	var said []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			said = append(said, p)
		}
	}
	e.Text = strings.Join(said, "\n")
	return e, true, ""
}

// first is the first of s that says something, without the space around it.
func first(s ...string) string {
	for _, v := range s {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// day is the calendar day as the bank writes it: a time and its offset do not move it.
func (d camtDate) day() (time.Time, bool) {
	m := camtDay.FindStringSubmatch(first(d.Day, d.Instant))
	if m == nil {
		return time.Time{}, false
	}
	return day(m[1], m[2], m[3])
}

func (a camtAmount) read(mark string) (kernel.Decimal, string, bool) {
	m := camtDecimal.FindStringSubmatch(strings.TrimSpace(a.Value))
	direction, known := map[string]string{"CRDT": fr.In, "DBIT": fr.Out}[strings.TrimSpace(mark)]
	if m == nil || !known || !currencyCode.MatchString(strings.TrimSpace(a.Currency)) {
		return kernel.Decimal{}, "", false
	}
	d, ok := decimal(m[1], m[2])
	return d, direction, ok
}

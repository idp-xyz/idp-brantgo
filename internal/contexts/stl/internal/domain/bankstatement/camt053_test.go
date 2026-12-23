package bankstatement

import (
	"strings"
	"testing"

	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func camt(version, body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.` + version + `"><BkToCstmrStmt>` +
		`<GrpHdr><MsgId>M1</MsgId></GrpHdr>` + body + `</BkToCstmrStmt></Document>`
}

const (
	camtHead = `<Stmt><Id>S-2026-11</Id><ElctrncSeqNb>11</ElctrncSeqNb><Acct><Id><IBAN>DE00500105170000001234</IBAN></Id><Ccy>EUR</Ccy></Acct>` +
		`<Bal><Tp><CdOrPrtry><Cd>PRCD</Cd></CdOrPrtry></Tp><Amt Ccy="EUR">1.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><Dt><Dt>2026-10-31</Dt></Dt></Bal>` +
		`<Bal><Tp><CdOrPrtry><Cd>OPBD</Cd></CdOrPrtry></Tp><Amt Ccy="EUR">100.00</Amt><CdtDbtInd>DBIT</CdtDbtInd><Dt><Dt>2026-11-01</Dt></Dt></Bal>` +
		`<Bal><Tp><CdOrPrtry><Cd>CLBD</Cd></CdOrPrtry></Tp><Amt Ccy="EUR">849.50</Amt><CdtDbtInd>CRDT</CdtDbtInd><Dt><DtTm>2026-11-30T23:30:00+01:00</DtTm></Dt></Bal>`
	camtCredit = `<Ntry><Amt Ccy="EUR">1000.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts>BOOK</Sts><BookgDt><Dt>2026-11-03</Dt></BookgDt>` +
		`<ValDt><Dt>2026-11-04</Dt></ValDt><AcctSvcrRef>2026110300077</AcctSvcrRef><NtryDtls><TxDtls><Refs><EndToEndId>INV-2026-0017</EndToEndId></Refs>` +
		`<RltdPties><Dbtr><Nm>Northwind Trading GmbH</Nm></Dbtr><DbtrAcct><Id><IBAN>DE00700202700000009876</IBAN></Id></DbtrAcct>` +
		`<Cdtr><Nm>Synthetic Export Co.</Nm></Cdtr></RltdPties><RmtInf><Ustrd>Invoice 17</Ustrd><Ustrd>less nothing</Ustrd></RmtInf></TxDtls></NtryDtls>` +
		`<AddtlNtryInf>SEPA CREDIT</AddtlNtryInf></Ntry>`
	camtBatch = `<Ntry><Amt Ccy="EUR">50.50</Amt><CdtDbtInd>DBIT</CdtDbtInd><Sts><Cd>BOOK</Cd></Sts><BookgDt><DtTm>2026-11-05T09:00:00</DtTm></BookgDt>` +
		`<NtryDtls><TxDtls><Refs><EndToEndId>A</EndToEndId></Refs><RltdPties><Cdtr><Pty><Nm>One</Nm></Pty></Cdtr></RltdPties></TxDtls>` +
		`<TxDtls><Refs><EndToEndId>B</EndToEndId></Refs></TxDtls></NtryDtls></Ntry>`
	camtPending = `<Ntry><Amt Ccy="EUR">7.00</Amt><CdtDbtInd>CRDT</CdtDbtInd><Sts>PDNG</Sts></Ntry>`
)

func TestCamt053StatesWhatTheBankWrote(t *testing.T) {
	for _, version := range []string{"02", "08", "13"} {
		all, err := ReadCamt053([]byte("\ufeff" + camt(version, camtHead+camtCredit+camtPending+camtBatch+`</Stmt>`)))
		if err != nil || len(all) != 1 {
			t.Fatalf("version %s: %v %v", version, all, refusal(err))
		}
		s := all[0]
		if s.Number != "11" || s.Account != "DE00500105170000001234" || s.Currency != "EUR" || !s.From.Equal(on("2026-11-01")) ||
			!s.Until.Equal(on("2026-11-30")) || s.Opening.String() != "-100" || s.Closing.String() != "849.5" || len(s.Entries) != 2 {
			t.Fatalf("%+v", s)
		}
		for i, want := range []Entry{
			{Booked: on("2026-11-03"), Value: on("2026-11-04"), Direction: fr.In, Amount: kernel.MustDecimal("1000"), BankReference: "2026110300077",
				OwnerReference: "INV-2026-0017", CounterpartyName: "Northwind Trading GmbH", CounterpartyAccount: "DE00700202700000009876",
				Text: "SEPA CREDIT\nInvoice 17\nless nothing"},
			{Booked: on("2026-11-05"), Value: on("2026-11-05"), Direction: fr.Out, Amount: kernel.MustDecimal("50.5")},
		} {
			got := s.Entries[i]
			if !got.Amount.Equal(want.Amount) {
				t.Errorf("entry %d: amount %s", i+1, got.Amount)
			}
			if got.Amount = want.Amount; got != want {
				t.Errorf("entry %d:\n %+v, want\n %+v", i+1, got, want)
			}
		}
	}
}

func TestCamt053RefusesWhatIsNoStatement(t *testing.T) {
	good := camt("02", camtHead+camtCredit+`</Stmt>`)
	for name, c := range map[string]struct{ file, want string }{
		"a document type declaration": {strings.Replace(good, "<Document", `<!DOCTYPE Document [<!ENTITY x SYSTEM "file:///etc/passwd">]><Document`, 1),
			"The XML document has a document type declaration: a bank statement has none"},
		"an entity of its own": {strings.Replace(good, "Invoice 17", "&x;", 1), "The file is no well-formed XML document"},
		"cut off":              {good[:len(good)-40], "The file is no well-formed XML document"},
		"another encoding":     {strings.Replace(good, "UTF-8", "GB18030", 1), "The XML document is read as UTF-8, this one is in another encoding"},
		"a notification":       {strings.Replace(good, "camt.053", "camt.054", 1), "The XML document is no bank statement of the format camt.053.001"},
		"no statement":         {camt("02", ""), "The document holds 0 statements, it can hold 1 to 200"},
		"no closing balance":   {strings.Replace(good, "CLBD", "CLAV", 1), "Statement 1 of the file states no opening (OPBD) or no closing balance (CLBD)"},
		"no account":           {strings.Replace(good, "IBAN>", "BBAN>", 2), "Statement 1 of the file states no account"},
		"a balance undated": {strings.Replace(good, "2026-11-30T23:30:00+01:00", "30.11.2026", 1),
			"Statement 1 of the file states its closing balance without an amount, a mark (CRDT or DBIT) or a day"},
		"another currency": {strings.Replace(good, `Ccy="EUR">1000.00`, `Ccy="USD">1000.00`, 1), "Statement 1 of the file entry 1 is in another currency than the statement"},
		"a grouped amount": {strings.Replace(good, "1000.00", "1,000.00", 1), "Statement 1 of the file entry 1 states no amount or no mark (CRDT or DBIT)"},
		"an undated entry": {strings.NewReplacer("<BookgDt><Dt>2026-11-03</Dt></BookgDt>", "", "<ValDt><Dt>2026-11-04</Dt></ValDt>", "").Replace(good),
			"Statement 1 of the file entry 1 states neither a booking date nor a value date"},
	} {
		if _, err := ReadCamt053([]byte(c.file)); refusal(err) != "BANK_STATEMENT_UNREADABLE /args/file_id "+c.want {
			t.Errorf("%s: %s", name, refusal(err))
		}
	}
}

func FuzzReadCamt053(f *testing.F) {
	f.Add([]byte(camt("02", camtHead+camtCredit+camtBatch+`</Stmt>`)))
	f.Add([]byte(camt("08", camtHead+camtPending+`</Stmt>`)))
	f.Fuzz(func(t *testing.T, content []byte) {
		all, err := ReadCamt053(content)
		checkRead(t, all, err)
	})
}

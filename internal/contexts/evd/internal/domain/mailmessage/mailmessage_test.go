package mailmessage

import (
	"slices"
	"strings"
	"testing"
)

func TestFirstFiling(t *testing.T) {
	order, quote := Object{Type: "order", ID: "order.1", Number: "SO-1"}, Object{Type: "quote", ID: "quote.1", Revision: 2, Number: "QT-1"}
	ana := Contact{CustomerID: "cust.1", ContactID: "ana"}
	for name, c := range map[string]struct {
		arrival Arrival
		want    Filing
		object  *Object
	}{
		"nobody we know":       {Arrival{InSubject: []Object{order}}, Filing{Status: Unfiled}, nil},
		"contacts of two":      {Arrival{Senders: []Contact{ana, {"cust.2", "bo"}}}, Filing{Status: Unfiled}, nil},
		"one contact":          {Arrival{Senders: []Contact{ana}}, Filing{Status: Filed, Basis: BasisSender, CustomerID: "cust.1", ContactID: "ana"}, nil},
		"two contacts of one":  {Arrival{Senders: []Contact{ana, {"cust.1", "bo"}}}, Filing{Status: Filed, Basis: BasisSender, CustomerID: "cust.1"}, nil},
		"a number in the text": {Arrival{Senders: []Contact{ana}, InBody: []Object{order}}, Filing{Status: Filed, Basis: BasisSender, CustomerID: "cust.1", ContactID: "ana"}, &order},
		"the subject before the body": {Arrival{Senders: []Contact{ana}, InSubject: []Object{quote}, InBody: []Object{order}},
			Filing{Status: Filed, Basis: BasisSender, CustomerID: "cust.1", ContactID: "ana"}, &quote},
		"two numbers of one order": {Arrival{Senders: []Contact{ana}, InSubject: []Object{order, {Type: "order", ID: "order.1", Number: "PI-7"}}},
			Filing{Status: Filed, Basis: BasisSender, CustomerID: "cust.1", ContactID: "ana"}, &order},
		"two documents in the subject": {Arrival{Senders: []Contact{ana}, InSubject: []Object{order, quote}, InBody: []Object{order}},
			Filing{Status: Filed, Basis: BasisSender, CustomerID: "cust.1", ContactID: "ana"}, nil},
		"an answer to our mail": {Arrival{Senders: []Contact{ana}, Answers: &quote, InSubject: []Object{order}},
			Filing{Status: Filed, Basis: BasisSender, CustomerID: "cust.1", ContactID: "ana"}, &quote},
		"a stranger's answer to our mail": {Arrival{Answers: &quote}, Filing{Status: Unfiled}, nil},
		"a report about our mail":         {Arrival{Answers: &quote, Report: true}, Filing{Status: Filed, Basis: BasisReport}, &quote},
		"a report about nothing of ours":  {Arrival{Report: true}, Filing{Status: Unfiled}, nil},
	} {
		got := First(c.arrival)
		if (got.Object == nil) != (c.object == nil) || got.Object != nil && *got.Object != *c.object {
			t.Errorf("%s: object %+v, want %+v", name, got.Object, c.object)
		}
		if got.Object = nil; got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestNumbers(t *testing.T) {
	text := "Re: your QT-2026-00012, 订单SO-2026-7的装箱单; see (pi-3)- and QT-2026-00012. Thanks, ANA --- 10% " + strings.Repeat("9", 65)
	if got := Numbers(text, 10); !slices.Equal(got, []string{"QT-2026-00012", "SO-2026-7", "PI-3", "10"}) {
		t.Errorf("numbers %q", got)
	}
	if got := Numbers(text, 2); len(got) != 2 {
		t.Errorf("limited numbers %q", got)
	}
}

func TestAsFile(t *testing.T) {
	const xlsx = typeXLSX
	long := strings.Repeat("长", 254)
	for name, c := range map[string]struct {
		a          Attachment
		file, kind string
		reason     string
	}{
		"a PDF":                    {Attachment{Name: "Spec.PDF", DeclaredType: "application/octet-stream", Type: typePDF, Content: []byte("%PDF-")}, "Spec.PDF", typePDF, ""},
		"a PDF named otherwise":    {Attachment{Name: "spec.doc", DeclaredType: "application/msword", Type: typePDF, Content: []byte("%PDF-")}, "spec.doc.pdf", typePDF, ""},
		"without a name":           {Attachment{Type: xlsx, Content: []byte("PK")}, "attachment-3.xlsx", xlsx, ""},
		"a name at the limit":      {Attachment{Name: long, Type: xlsx, Content: []byte("PK")}, strings.Repeat("长", 250) + ".xlsx", xlsx, ""},
		"a text file":              {Attachment{Name: "list.txt", DeclaredType: "application/octet-stream", Type: typeText, Content: []byte("a")}, "list.txt", typeText, ""},
		"text declared as text":    {Attachment{Name: "list", DeclaredType: typeText, Type: typeText, Content: []byte("a")}, "list.txt", typeText, ""},
		"text of another kind":     {Attachment{Name: "a.html", DeclaredType: "text/html", Type: typeText, Content: []byte("<p>")}, "", "", ReasonType},
		"a text file in GBK":       {Attachment{Name: "a.txt", DeclaredType: typeText, Type: typeText, Content: []byte("\xc4\xe3")}, "", "", ReasonCharset},
		"a picture":                {Attachment{Name: "logo.png", DeclaredType: "image/png", Type: "image/png", Content: []byte("\x89PNG")}, "", "", ReasonType},
		"an encrypted file":        {Attachment{Name: "a.xlsx", DeclaredType: xlsx, Type: "application/x-ole-storage", Encrypted: true, Content: []byte("x")}, "", "", ReasonEncrypted},
		"an empty file":            {Attachment{Name: "a.pdf", DeclaredType: typePDF, Type: typeText}, "", "", ReasonEmpty},
		"a file beyond the limit":  {Attachment{Name: "a.pdf", DeclaredType: typePDF, Type: typePDF, Content: make([]byte, 11)}, "", "", ReasonSize},
		"a type of any length":     {Attachment{Name: "x", DeclaredType: strings.Repeat("d", 255), Type: strings.Repeat("t", 255), Content: []byte("x")}, "", "", ReasonType},
		"a type beyond the limits": {Attachment{Name: "a.zip", DeclaredType: "application/zip", Type: "application/zip", Content: make([]byte, 11)}, "", "", ReasonType},
	} {
		file, kind, refused := c.a.AsFile(3, 10)
		if file != c.file || kind != c.kind || (refused == nil) != (c.reason == "") || refused != nil && (refused.Reason != c.reason || refused.Detail == "" || len([]rune(refused.Detail)) > 500) {
			t.Errorf("%s: %q %q %+v", name, file, kind, refused)
		}
	}
}

package seal

import (
	"strings"
	"testing"
	"time"
)

type act struct {
	Text   string `json:"text"`
	Amount string `json:"amount"`
}

func TestAMessageIsReadBackExactlyAsItWasSealed(t *testing.T) {
	at := time.Date(2026, 12, 22, 9, 30, 0, 123456789, time.FixedZone("CST", 8*3600))
	in := Message{ID: "msg.1", Tenant: "t", From: "company.B", To: "company.A", Sequence: 7, Kind: "x", ObjectID: "o.1", By: Actor{Kind: "human", ID: "u"}, At: at}
	m, content, sha, err := New(in, act{Text: `<香港 & "co">`, Amount: "10.5"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sha) != 64 || strings.Contains(content, `\u003c`) || !strings.Contains(content, `"sealed_at":"2026-12-22T01:30:00.123456Z"`) {
		t.Fatalf("content %s, hash %s", content, sha)
	}
	got, err := Open(content)
	if err != nil {
		t.Fatal(err)
	}
	body, err := Body[act](got)
	if err != nil || body.Text != `<香港 & "co">` || body.Amount != "10.5" {
		t.Fatalf("body %+v, %v", body, err)
	}
	if s := got.Stamp(); s.Company != "company.B" || s.By.String() != "human:u" || !s.At.Equal(m.At) || got.Sequence != 7 {
		t.Fatalf("message %+v, stamp %+v", got, s)
	}
	// The same act sealed again has the same content.
	if _, again, hash, _ := New(in, act{Text: `<香港 & "co">`, Amount: "10.5"}); again != content || hash != sha {
		t.Fatal("the same act has two contents")
	}
}

func TestAnotherFormIsNotRead(t *testing.T) {
	_, content, _, err := New(Message{ID: "m", Tenant: "t", From: "a", To: "b", Sequence: 1, Kind: "x", ObjectID: "o", At: time.Unix(1, 0)}, act{Text: "a"})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]string{
		"empty":           "",
		"white space":     content + " ",
		"unknown member":  strings.Replace(content, `"message_id"`, `"other":1,"message_id"`, 1),
		"other contract":  strings.Replace(content, "0.1.0", "0.2.0", 1),
		"other order":     strings.Replace(content, `"message_id":"m","tenant_id":"t"`, `"tenant_id":"t","message_id":"m"`, 1),
		"two values":      content + content,
		"not a timestamp": strings.Replace(content, "1970", "x970", 1),
	} {
		if _, err := Open(c); err == nil {
			t.Errorf("%s: read", name)
		}
	}
	m, _ := Open(content)
	if _, err := Body[struct {
		Other string `json:"other"`
	}](m); err == nil {
		t.Error("an act was read as another")
	}
}

package outgoingmail

import (
	"errors"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func TestSteps(t *testing.T) {
	states := []string{Prepared, Released, Sending, Sent, Refused, NotSent, Unknown, Cancelled}
	for name, c := range map[string]struct {
		step func(string) error
		from string // the first letters of the states it starts from, in the order of states
	}{
		"release":   {Release, "p...rn.."},
		"cancel":    {Cancel, "pr..rn.."},
		"reconcile": {Reconcile, "......u."},
	} {
		for i, s := range states {
			err := c.step(s)
			if (err == nil) != (c.from[i] != '.') {
				t.Errorf("%s from %s: %v", name, s, err)
			}
			var no NotAllowed
			if err != nil && (!errors.As(err, &no) || no.Reason == "" || no.ResultUnknown != (s == Unknown)) {
				t.Errorf("%s from %s: %#v", name, s, err)
			}
		}
	}
	for _, s := range states {
		for _, outcome := range []string{Sent, Refused, NotSent, Unknown} {
			if want := s == Sending || s == Unknown && outcome != Unknown; Settles(s, outcome) != want {
				t.Errorf("%s settles %s: want %v", outcome, s, want)
			}
		}
	}
}

func TestContentHash(t *testing.T) {
	c := func() Content {
		return Content{AccountRef: "sales", From: "sales@brant.example", To: []string{"ana@example.com"}, Cc: []string{}, Subject: "s", Body: "b",
			Object: Object{Type: "quote", ID: "quote.1", Revision: 1}, Attachments: []Attachment{{FileID: "file.1", SHA256: "aa"}}}
	}
	want := c().Hash()
	if len(want) != 64 || c().Hash() != want {
		t.Fatalf("hash %q", want)
	}
	if x := c(); true {
		if x.Cc = nil; x.Hash() != want {
			t.Error("no cc and an empty cc are two contents")
		}
	}
	for name, change := range map[string]func(*Content){
		"account":    func(x *Content) { x.AccountRef = "other" },
		"from":       func(x *Content) { x.From = "x@brant.example" },
		"to":         func(x *Content) { x.To = append(x.To, "bo@example.com") },
		"to and cc":  func(x *Content) { x.To, x.Cc = x.Cc, x.To },
		"subject":    func(x *Content) { x.Subject, x.Body = "sb", "" },
		"body":       func(x *Content) { x.Body = "b " },
		"object":     func(x *Content) { x.Object.Revision = 2 },
		"attachment": func(x *Content) { x.Attachments[0].SHA256 = "ab" },
	} {
		if x := c(); true {
			if change(&x); x.Hash() == want {
				t.Errorf("another %s has the same hash", name)
			}
		}
	}
}

func TestHeaderID(t *testing.T) {
	id := HeaderID("t", "c", "mail.1", "sales@brant.example")
	if len(id) != len("brant-")+40+len("@brant.example") || !kernel.ValidMailAddress(id) {
		t.Errorf("Message-ID %q", id)
	}
	if id == HeaderID("t", "c", "mail.2", "sales@brant.example") || id == HeaderID("t", "c2", "mail.1", "sales@brant.example") || HeaderID("tc", "", "m", "a@b.c") == HeaderID("t", "c", "m", "a@b.c") {
		t.Error("two mails have one Message-ID")
	}
}

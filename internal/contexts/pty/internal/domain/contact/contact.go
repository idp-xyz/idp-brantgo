// Package contact is the Contact aggregate: a person at a customer party. A contact is confirmed
// only while its party is a confirmed customer the confirming human sees; a confirmed contact is
// revised back into a draft, never edited (PTY-INV-001), and its confirmed revisions are kept.
package contact

import (
	"go.idp.xyz/idp-brant/internal/contexts/pty/internal/domain/lifecycle"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Contact is the aggregate root.
type Contact struct {
	lifecycle.Record
	Name    string
	PartyID string
	Emails  []string
}

// ReplaceDraft replaces the whole draft; empty fields are unknown.
func (c *Contact) ReplaceDraft(name, partyID string, emails []string) {
	c.Name, c.PartyID, c.Emails = name, partyID, emails
	c.Move(lifecycle.Draft)
}

// ReadyToConfirm reports the first part a confirmation still lacks.
func (c *Contact) ReadyToConfirm() error {
	switch {
	case c.Name == "":
		return kernel.Reject(kernel.CodeDraftNotReady, "/args/name", "")
	case c.PartyID == "":
		return kernel.Reject(kernel.CodeDraftNotReady, "/args/party_id", "")
	}
	return nil
}

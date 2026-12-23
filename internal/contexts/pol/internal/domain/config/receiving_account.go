package config

import (
	"strconv"
	"strings"
	"unicode"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The receiving accounts of a document template (order-text and shipment-text from 0.2.0): the
// company's accounts its section bank prints, one per currency. They are judged when the template is
// saved and published (checkReceiving), and the one in a document's currency again when the document
// is prepared (Receiving), because an account is named by ID and has revisions of its own.

// ReceivingAccounts returns the IDs of the bank accounts a document template prints; nil for another
// kind and for a template that prints none.
func (c Content) ReceivingAccounts() []string {
	switch {
	case c.Kind == KindOrderDocumentTemplate && c.OrderDocumentTemplate != nil:
		return c.OrderDocumentTemplate.BankAccounts
	case c.Kind == KindShipmentDocumentTemplate && c.ShipmentDocumentTemplate != nil:
		return c.ShipmentDocumentTemplate.BankAccounts
	}
	return nil
}

func receivingPath(i int) string { return "/args/data/bank_accounts/" + strconv.Itoa(i) }

// payable refuses, at path, an account a document cannot ask a customer to pay to: one of a party, one
// that receives nothing, and one that lacks what a payment from abroad needs — the holder's name as the
// bank writes it and the BIC — which nothing here guesses.
func (b *BankAccount) payable(id, path string) error {
	reason := ""
	switch {
	case b.OwnerKind != OwnerCompany:
		reason = "Bank account " + id + " is not the company's: a document asks for payment to an account of the company"
	case b.Purpose == AccountPayment:
		reason = "Bank account " + id + " is for payments only: a document asks for payment to an account for receipts"
	case b.HolderName == "" || b.BIC == "":
		reason = "Bank account " + id + " states no holder name or no BIC, which a payer abroad needs: publish a revision of the account that states both"
	case strings.ContainsFunc(b.BankName, unicode.IsControl):
		reason = "Bank account " + id + " has a bank name of several lines: publish a revision of the account with a name of one line"
	default:
		return nil
	}
	return kernel.Reject(kernel.CodeReferenceInvalid, path, reason)
}

// checkReceiving judges the accounts ids of a document template on facts f, each of which is in force:
// a customer can pay to every one, and no two are in one currency, of which a document would have to
// choose.
func checkReceiving(ids []string, f Facts) error {
	in := map[string]string{}
	for i, id := range ids {
		b := f.Configs[Target{Kind: KindBankAccount, ID: id}].Rev.Content.BankAccount
		if err := b.payable(id, receivingPath(i)); err != nil {
			return err
		}
		if other, taken := in[b.Currency]; taken {
			return kernel.Reject(kernel.CodeReferenceInvalid, receivingPath(i),
				"Bank accounts "+other+" and "+id+" are both in "+b.Currency+": a template names one per currency")
		}
		in[b.Currency] = id
	}
	return nil
}

// Receiving returns the index in ids of the template's account in currency, given the state facts[i] of
// each at the instant a document is prepared (Rev nil: not configured). It is refused at path when none
// in force is in the currency, naming the others, when two are, and when a customer cannot pay to it.
func Receiving(ids []string, facts []Fact, currency, path string) (int, error) {
	found := -1
	var others []string
	for i, id := range ids {
		switch f := facts[i]; {
		case f.Rev == nil || f.Refused != nil:
			others = append(others, id+" is not in force")
		case f.Rev.Content.BankAccount.Currency != currency:
			others = append(others, id+" is in "+f.Rev.Content.BankAccount.Currency)
		case found >= 0:
			return 0, kernel.Reject(kernel.CodeReferenceInvalid, path, "Bank accounts "+ids[found]+" and "+id+" of the template are both in "+currency+
				": publish a template revision that names one per currency")
		default:
			found = i
		}
	}
	if found < 0 {
		return 0, kernel.Reject(kernel.CodeReferenceInvalid, path, "The template names no bank account in force in "+currency+
			"; name one in a template revision, or publish the account: "+strings.Join(others, ", "))
	}
	return found, facts[found].Rev.Content.BankAccount.payable(ids[found], path)
}

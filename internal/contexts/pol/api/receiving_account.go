package api

import "time"

// ReceivingAccount v1 (Context Map R15 POL->TRD and R49 POL->FUL) answers where a document asks
// a customer to pay: the bank account, in the document's currency, among those the document's template
// names (OrderDocumentTemplate.BankAccounts, ShipmentDocumentTemplate.BankAccounts), as it is in force at
// the instant the document is prepared.
//
// The answer states the account number whole, whoever prepares the document and whether or not they hold
// pol.read_sensitive: the document is for the customer, who needs it, and whoever reads the document reads
// the account on it. It is why the question names a template and never an account: the number of an account
// leaves POL this way only when a published revision of a template says that documents print it, and two
// people stand behind both publications (POL-INV-001). No HTTP route and no tool of an AI agent answers it.
//
// The account is refused as Receiving of the domain says it (REFERENCE_INVALID at /template, with what a
// person does about it): the template names none in force in the currency, or two; the account is not the
// company's, not for receipts, or states no holder name or no BIC. Ask before opening your own transaction,
// and hold the account inside it with ConfigGuard v1 at ContentHash.

// ReceivingAccountQuery asks for the account of template revision Template in Currency at At.
type ReceivingAccountQuery struct {
	Template ConfigRef // an order_document_template or a shipment_document_template
	Currency string    // the currency's code
	At       time.Time
}

// Validate checks the form of the query.
func (q ReceivingAccountQuery) Validate() error {
	if err := q.Template.Validate("/template"); err != nil {
		return err
	}
	switch {
	case q.Template.Kind != KindOrderDocumentTemplate && q.Template.Kind != KindShipmentDocumentTemplate:
		return schema("/template/kind")
	case !currencyCode(q.Currency):
		return schema("/currency")
	case q.At.IsZero():
		return schema("/at")
	}
	return nil
}

// ReceivingAccount is the bank account revision a document prints, with its content hash: the
// beneficiary, the bank, the whole account number and the intermediary bank, "" when there is none.
type ReceivingAccount struct {
	Ref                  ConfigRef
	ContentHash          string
	HolderName           string
	BankName             string
	BankAddress          string // "": not stated
	BIC                  string
	AccountNumber        string
	Currency             string
	IntermediaryBankName string
	IntermediaryBIC      string
}

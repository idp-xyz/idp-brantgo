package shipmentdocumentset

import (
	"slices"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Where a commercial invoice from shipment-text/0.2.0 on asks to be paid: the company's bank account in the
// order's currency, of those its templates name, as POL says it is in force when the version is prepared
// (ReceivingAccount v1, Context Map R49). The version's content keeps it (Content.Bank), so a later
// revision of the account changes no version; a draft whose account moved is not issued (the issue
// guards it like the templates).

const sectionBank = "bank"

// Bank is the account a template prints in the order's currency, with its revision's content hash.
type Bank struct {
	Ref                  Ref
	Hash                 string
	HolderName           string
	BankName             string
	BankAddress          string
	BIC                  string
	AccountNumber        string
	Currency             string
	IntermediaryBankName string
	IntermediaryBIC      string
}

// BankContent is the bank account a version asks to be paid to: the POL bank_account revision and what
// it states.
type BankContent struct {
	BankAccountID        string `json:"bank_account_id"`
	BankAccountRevision  int64  `json:"bank_account_revision"`
	ContentHash          string `json:"content_hash"`
	HolderName           string `json:"holder_name"`
	BankName             string `json:"bank_name"`
	BankAddress          string `json:"bank_address,omitempty"`
	BIC                  string `json:"bic"`
	AccountNumber        string `json:"account_number"`
	Currency             string `json:"currency"`
	IntermediaryBankName string `json:"intermediary_bank_name,omitempty"`
	IntermediaryBIC      string `json:"intermediary_bic,omitempty"`
}

// PrintsAccount reports whether the version req asks for prints a receiving account, for which the
// command asks POL: its templates say where to pay (a commercial invoice's from shipment-text/0.2.0) and not
// every payment stage of the order is paid through the banks, by a letter of credit or a collection. One of
// 0.3.0 asks nothing for a settled stage.
func PrintsAccount(req Request, o *OrderFacts) bool {
	if o == nil || len(req.Templates) == 0 || req.Kind != KindCommercialInvoice || req.Templates[0].RendererVersion == RendererVersion {
		return false
	}
	return len(o.Stages) == 0 || slices.ContainsFunc(o.Stages, func(s Stage) bool { return s.Instrument == "" && (!s.Settled || !InWords(req)) })
}

// PayTo returns the account the version prints, nil when it prints none (PrintsAccount). It refuses
// the version without an account for every template (REFERENCE_INVALID): the account is in the order's
// currency, and the languages of one invoice ask to be paid to one account.
func PayTo(req Request, up Upstream) (*BankContent, error) {
	if !PrintsAccount(req, up.Order) {
		return nil, nil
	}
	if len(up.Banks) != len(req.Templates) {
		return nil, Reject(kernel.CodeReferenceInvalid, "/args/templates", "The company's receiving account in the order's currency is needed")
	}
	b := up.Banks[0]
	for i, x := range up.Banks {
		at := "/args/templates/" + strconv.Itoa(i)
		if x.Ref != b.Ref {
			return nil, Reject(kernel.CodeReferenceInvalid, at, "The templates of the invoice's languages name two bank accounts in "+x.Currency+": "+
				b.Ref.ID+" and "+x.Ref.ID)
		}
		if up.Currency == nil || x.Currency != up.Currency.Code {
			return nil, Reject(kernel.CodeReferenceInvalid, at, "The company's receiving account in the order's currency is needed")
		}
	}
	return &BankContent{BankAccountID: b.Ref.ID, BankAccountRevision: b.Ref.Revision, ContentHash: b.Hash, HolderName: b.HolderName,
		BankName: b.BankName, BankAddress: b.BankAddress, BIC: b.BIC, AccountNumber: b.AccountNumber, Currency: b.Currency,
		IntermediaryBankName: b.IntermediaryBankName, IntermediaryBIC: b.IntermediaryBIC}, nil
}

// bankSection prints the section bank of shipment-text/0.2.0 (render.go).
func bankSection(l labels, c *Content) string {
	var here, elsewhere []string
	for _, p := range c.Terms.Payments {
		if p.Instrument == "" {
			here = append(here, p.StageID+l.open+p.Percent+"%"+l.closing)
		} else {
			elsewhere = append(elsewhere, p.StageID+l.open+p.Percent+"%"+l.comma+strings.ReplaceAll(translate(l.instruments, p.Instrument), "_", " ")+l.closing)
		}
	}
	record := ""
	if b := c.Bank; b != nil {
		record = l.bankRecord + b.BankAccountID + " r" + strconv.FormatInt(b.BankAccountRevision, 10)
	}
	return strings.Join(bankLines(l, c.Bank, record, here, elsewhere), "\n")
}

// bankLines prints account b, the line that names our record of it when there is one, and the stages that are
// paid to it (here) and through the banks (elsewhere); without an account, that none is asked for.
func bankLines(l labels, b *BankContent, record string, here, elsewhere []string) []string {
	if b == nil {
		out := []string{l.noTransfer}
		if len(elsewhere) > 0 {
			out = append(out, l.throughBanks+strings.Join(elsewhere, l.semicolon))
		}
		return out
	}
	out := []string{l.bankHead, l.holder + b.HolderName, l.bank + b.BankName}
	if b.BankAddress != "" {
		out = append(out, l.bankAddress+b.BankAddress)
	}
	out = append(out, l.bic+b.BIC, l.account+b.AccountNumber, l.currency+b.Currency)
	if b.IntermediaryBankName != "" {
		out = append(out, l.intermediary+b.IntermediaryBankName+l.sep+l.bic+b.IntermediaryBIC)
	}
	if record != "" {
		out = append(out, record)
	}
	if len(elsewhere) > 0 {
		out = append(out, l.paidHere+strings.Join(here, l.semicolon), l.notPaidHere+strings.Join(elsewhere, l.semicolon))
	}
	return out
}

package orderdoc

import (
	"slices"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/document"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/orderrev"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// BankAccount is a POL bank_account revision as a document prints it: the company's account in the
// order's currency the customer pays to. BankAddress and the intermediary bank are "" when the
// account states none.
type BankAccount struct {
	Ref                  quote.Ref
	HolderName           string
	BankName             string
	BankAddress          string
	BIC                  string
	AccountNumber        string
	Currency             string
	IntermediaryBankName string
	IntermediaryBIC      string
}

// remitted reports whether the customer pays stage p by a bank transfer: it states no instrument.
func remitted(p quote.Payment) bool { return p.Instrument == "" }

// PrintsAccount reports whether the document of revision r with template t prints a receiving
// account, for which the command asks POL: the template says where to pay (from order-text/0.2.0) and not
// every payment stage is paid through the banks. order-text/0.3.0 asks nothing for a settled stage.
func PrintsAccount(r *orderrev.Revision, t Template) bool {
	p := r.Amounts.Payments
	return saysWhereToPay(t.RendererVersion) && (len(p) == 0 || slices.ContainsFunc(p, func(p quote.Payment) bool {
		return remitted(p) && (t.RendererVersion == RendererVersion020 || !settled(r, p))
	}))
}

// statedPlan reports whether r's payment plan is what is still open of each stage of an original order: the
// shares are then the original order's.
func statedPlan(r *orderrev.Revision) bool {
	return r.Opening != nil && r.Opening.PaymentPlan == orderrev.PlanStated
}

// settled reports whether nothing is open of stage p of an original order.
func settled(r *orderrev.Revision, p quote.Payment) bool {
	return statedPlan(r) && strings.Trim(p.AmountMinor, "0") == ""
}

// bankLines is the section bank of revision r (doc.go, order-text/0.2.0 and 0.3.0).
func bankLines(r *orderrev.Revision, t Template, b *BankAccount) ([]string, error) {
	inWords := t.RendererVersion == RendererVersion030
	var here, elsewhere []string
	for _, p := range r.Amounts.Payments {
		if inWords {
			switch stage := p.Percent + "% " + document.StageWords(p); {
			case settled(r, p):
			case remitted(p):
				here = append(here, stage)
			default:
				elsewhere = append(elsewhere, stage)
			}
			continue
		}
		if remitted(p) {
			here = append(here, p.StageID+" ("+p.Percent+"%)")
		} else {
			elsewhere = append(elsewhere, p.StageID+" ("+p.Percent+"%, "+strings.ReplaceAll(p.Instrument, "_", " ")+")")
		}
	}
	if !PrintsAccount(r, t) {
		out := []string{"Bank details: this document asks for no bank transfer."}
		if len(elsewhere) > 0 {
			out = append(out, "Paid through the banks: "+strings.Join(elsewhere, "; "))
		}
		return out, nil
	}
	if b == nil || b.Currency != r.Currency.ID || blank(b.HolderName) || blank(b.BankName) || blank(b.BIC) || blank(b.AccountNumber) {
		return nil, fail(kernel.CodeReferenceInvalid, "/facts/bank", "The company's receiving account in the order's currency is needed")
	}
	out := []string{"Bank details for payment by bank transfer:", "Beneficiary: " + b.HolderName, "Bank: " + b.BankName}
	if b.BankAddress != "" {
		out = append(out, "Bank address: "+b.BankAddress)
	}
	out = append(out, "SWIFT/BIC: "+b.BIC, "Account number: "+b.AccountNumber, "Currency: "+b.Currency)
	if b.IntermediaryBankName != "" {
		out = append(out, "Intermediary bank: "+b.IntermediaryBankName+" | SWIFT/BIC: "+b.IntermediaryBIC)
	}
	if !inWords { // in 0.3.0 the document's record says which revision of the account it printed
		out = append(out, "Bank account record: "+b.Ref.ID+" r"+strconv.FormatInt(b.Ref.Revision, 10))
	}
	if len(elsewhere) > 0 {
		out = append(out, "Paid to this account: "+strings.Join(here, "; "), "Not paid to this account: "+strings.Join(elsewhere, "; "))
	}
	return out, nil
}

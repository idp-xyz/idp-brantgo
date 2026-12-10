package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The formal numbers of STL's documents (S7-12 batch 4; numbering design 3.7, 3.8, 5.5). Seven document
// types are numbered by five commands, each in its preparation, before STL's transaction:
//
//	settlement.confirm          sales_statement (客户对账单) or purchase_statement (供应商对账单): the kind of
//	                            the statement the confirmation forms decides which
//	fund.record                 fund_receipt (收款单) or fund_payment (付款单): the direction of the money the
//	                            record states decides which (a returned remittance's comes from its source)
//	credit.confirm              credit_note (贷项通知), when the decision confirms it
//	charge.confirm              charge (费用单)
//	payable_adjustment.confirm  payable_adjustment (应付调整), when the decision confirms it
//
// The preparation judges the command on STL's own rows as read, without a lock, with the function its
// transaction judges with — reading other contexts only through their api reads, running no guard of
// another context (design 3.8) — and asks POL for a number only when the command would write the document
// or move it to its numbered state. POL issues it by document type, from the company's one rule in force
// for the type and from nothing else (owner decision 2026-12-02: no fallback), as the acting human, under
// a key derived from the command's, for the document's own ID as business reference: a command that does
// not commit and is sent again gets the same number. A judgement that refuses takes no number and does not
// refuse there: the transaction judges again on what it locks and refuses as it always did. A transaction
// that would succeed without a prepared number — a command that committed meanwhile made it pass — writes
// nothing, and the command is prepared again (runNumbered).
//
// Rows written otherwise take no number of these types: an opening statement and an opening prepayment's
// fund record (opening_balance.record: opening balances are not documents). settlement.reverse and
// fund.reverse write no new statement or fund record; the reversed one keeps its number (a reversal voucher,
// 冲销凭证, is S7-08's).

// Numbers is POL's NumberIssue v1 (Context Map R33): number.issue, which POL runs as the actor in its own
// transaction before STL's (polapi.Commands satisfies it).
type Numbers interface {
	IssueNumber(ctx context.Context, cmd polapi.IssueNumber) (polapi.NumberReceipt, error)
}

// numberKey is the idempotency key of POL's number.issue for STL command name sent with key: the same
// command sent again replays POL's action, and another command for the same document gets the number its
// business reference has.
func numberKey(name, key string) string {
	sum := sha256.Sum256([]byte(name + "\n" + key))
	return "stl." + hex.EncodeToString(sum[:])[:56]
}

// issueNumber has POL issue the number of document type docType for business reference ref (the
// document's ID) as the actor of command, sent with idempotency key key; POL's refusals are answered at
// path, the command's member that names the document (polapi.AtDocument).
func (s Service) issueNumber(ctx context.Context, command, key, docType, ref, path string) (string, error) {
	r, err := s.Upstream.Numbers.IssueNumber(ctx, polapi.IssueNumber{IdempotencyKey: numberKey(command, key), DocumentType: docType,
		BusinessRef: ref})
	if err != nil {
		return "", polapi.AtDocument(err, path)
	}
	return r.ObjectID, nil
}

// passed is what a preparation does with its judgement of a command on the state as read: a refusal is
// not answered there — the transaction judges again on what it locks, and refuses as it always did — so it
// passes as nil; an error that is not a refusal is returned.
func passed(err error) error {
	if _, refused := kernel.AsRejection(err); refused {
		return nil
	}
	return err
}

// errNumberNotPrepared is how a transaction says that it would write a numbered document its preparation
// took no number for, because the state as read was one the command would be refused on and a command that
// committed meanwhile changed that. It never leaves runNumbered: the command is prepared again on what was
// committed.
var errNumberNotPrepared = errors.New("stl: the command writes a document its preparation took no number for")

// runNumbered runs a command whose preparation takes a number with run, a new handler each time: prepared
// again when its transaction would write the document without a prepared number (errNumberNotPrepared).
// What made the command pass has committed by then — the transaction read after it under its locks — so the
// next preparation reads it. A third finding is not expected; it is answered as the conflict a caller
// retries on, at path, and audited.
func (s Service) runNumbered(ctx context.Context, name, objectID, path string, run func() (api.Receipt, error)) (api.Receipt, error) {
	for attempt := 1; ; attempt++ {
		res, err := run()
		if !errors.Is(err, errNumberNotPrepared) {
			return res, err
		}
		if attempt < maxPreparations {
			continue
		}
		err = kernel.Reject(kernel.CodeVersionConflict, path, "")
		if auditErr := s.Ledger.AuditRejected(ctx, name, objectID, kernel.CodeVersionConflict); auditErr != nil {
			err = errors.Join(err, auditErr)
		}
		return api.Receipt{}, err
	}
}

// maxPreparations bounds how often runNumbered prepares a command.
const maxPreparations = 3

// documentNumberForm is the form of a document number POL issues.
var documentNumberForm = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// checkPrepared is what a transaction does with the number its preparation took for the document it
// writes. No number: errNumberNotPrepared, and the command is prepared again (runNumbered). A number taken
// for a document of another kind than the one written (a statement's kind, a fund record's direction) is an
// invariant broken, answered as an internal error that names it, not prepared again: the kind follows from
// the command and from rows that never change — a statement's kind is the command's, a fund record's
// direction follows from its kind and its source's kind — so the preparation and the transaction cannot
// differ on it, and a second preparation could not recover (POL answers the derived key's request for the
// other type IDEMPOTENCY_PAYLOAD_CONFLICT). A number POL issued in another form is an invariant broken too.
// Commands that number one type pass "" for both kinds.
func checkPrepared(number, takenFor, writing string) error {
	switch {
	case number == "":
		return errNumberNotPrepared
	case !documentNumberForm.MatchString(number):
		return fmt.Errorf("stl: invariant broken: POL issued %q, which is not a document number", number)
	case takenFor != writing:
		return fmt.Errorf("stl: invariant broken: the preparation took a number for a %s document, the transaction writes a %s one "+
			"(a document's kind follows from the command and from rows that never change)", takenFor, writing)
	}
	return nil
}

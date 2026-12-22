package glexport

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// States of a batch (SM-STL-GL-EXPORT).
const (
	StatusPrepared  = "prepared"
	StatusReleased  = "released"
	StatusPosted    = "posted"
	StatusDiscarded = "discarded"
)

// MaxVouchers bounds a batch: a longer period is prepared in parts.
const MaxVouchers = 2000

// Codes the posting rules give besides the kernel's and the fund record's, with their categories (error catalog).
const (
	CodeAccountUnmapped = "GL_ACCOUNT_UNMAPPED" // the posting profile names no account for what a fact posts to
	CodePeriodEmpty     = "GL_PERIOD_EMPTY"     // no fact of the period waits for export
)

// Codes maps each code to its category.
var Codes = map[string]kernel.Category{CodeAccountUnmapped: kernel.CategoryInvalid, CodePeriodEmpty: kernel.CategoryConflict}

// Batch is the root of STL-AGG-GLExportBatch: the vouchers of every fact STL recorded in [From, Until) that no standing
// batch held when it was prepared. Its vouchers never change; a discarded batch gives their facts back.
type Batch struct {
	ID          string
	Status      string
	Version     int64
	Profile     Profile
	From, Until time.Time
	Rates       []Rate
	Vouchers    []Voucher
	ContentHash string
	Prepared    fundrecord.Act
	Discarded   *fundrecord.Act
	Released    *fundrecord.Act
	Posted      *fundrecord.Act // the act that recorded the last number
}

// Posted is the ledger's own voucher of an instruction, as the accountant reports it: its number and its date.
type Posted struct {
	Number string
	On     string
	By     fundrecord.Act
}

// Reject returns a rejection with one of Codes at path.
func Reject(code, path, reason string) *kernel.Rejection {
	return kernel.RejectAs(code, Codes[code], path, reason)
}

func state(path, reason string) error { return kernel.Reject(kernel.CodeInvalidState, path, reason) }

// Prepare builds the batch of facts, which Sort put in order.
func Prepare(id string, p Profile, a Accounts, rates []Rate, from, until time.Time, facts []Fact, exported map[Key]Voucher, by fundrecord.Act) (*Batch, error) {
	if len(facts) == 0 {
		return nil, Reject(CodePeriodEmpty, "/args/from", "Nothing STL recorded in this period waits for export")
	}
	if len(facts) > MaxVouchers {
		return nil, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/until", "The period holds more than "+strconv.Itoa(MaxVouchers)+
			" vouchers; prepare it in shorter periods")
	}
	b := &Batch{ID: id, Status: StatusPrepared, Version: 1, Profile: p, From: from, Until: until, Rates: rates, Prepared: by}
	var err error
	if b.Vouchers, err = Build(id, p, a, rates, facts, exported); err != nil {
		return nil, err
	}
	b.ContentHash, err = ContentHash(b.Vouchers)
	return b, err
}

// Discard gives the facts of a batch nobody released back to the next one.
func (b *Batch) Discard(by fundrecord.Act) error {
	if b.Status != StatusPrepared {
		return state("/args/batch_id", "The batch is "+b.Status+": only a prepared batch is discarded")
	}
	b.Status, b.Version, b.Discarded = StatusDiscarded, b.Version+1, &by
	return nil
}

// Release makes the batch final: someone other than its preparer checked it, and its files may be imported. Its vouchers
// are still those it was prepared with.
func (b *Batch) Release(by fundrecord.Act) error {
	if b.Status != StatusPrepared {
		return state("/args/batch_id", "The batch is "+b.Status+": only a prepared batch is released")
	}
	if by.By.ID == b.Prepared.By.ID {
		return fundrecord.Reject(fundrecord.CodeIndependentReviewRequired, "/args/batch_id", "The preparer of the batch does not release it")
	}
	if hash, err := ContentHash(b.Vouchers); err != nil || hash != b.ContentHash {
		return errors.Join(fmt.Errorf("stl: the vouchers of batch %s are not those it was prepared with", b.ID), err)
	}
	b.Status, b.Version, b.Released = StatusReleased, b.Version+1, &by
	return nil
}

// Numbered is what record_posted reports of one voucher.
type Numbered struct {
	VoucherID string
	Number    string
	On        string // calendar date
}

// RecordPosted records the ledger's numbers of vouchers and returns the vouchers that had none: a number reported again
// is no change, another number is refused. The batch is posted once every voucher has its number.
func (b *Batch) RecordPosted(in []Numbered, by fundrecord.Act) ([]Voucher, error) {
	if b.Status != StatusReleased && b.Status != StatusPosted {
		return nil, state("/args/batch_id", "The batch is "+b.Status+": the ledger's numbers are those of a released batch")
	}
	at := make(map[string]int, len(b.Vouchers))
	for i := range b.Vouchers {
		at[b.Vouchers[i].ID] = i
	}
	var numbered []Voucher
	for i, n := range in {
		path := "/args/vouchers/" + strconv.Itoa(i)
		k, ok := at[n.VoucherID]
		if !ok {
			return nil, kernel.Reject(kernel.CodeReferenceInvalid, path+"/voucher_id", "The batch has no voucher "+n.VoucherID)
		}
		v := &b.Vouchers[k]
		if v.Posted == nil {
			if n.On > by.At.In(b.Profile.Zone).Format(dateLayout) {
				return nil, kernel.Reject(kernel.CodeInvalidKnownValue, path+"/posted_on", "The ledger's voucher is not dated in the future")
			}
			v.Posted = &Posted{Number: n.Number, On: n.On, By: by}
			numbered = append(numbered, *v)
		} else if v.Posted.Number != n.Number || v.Posted.On != n.On {
			return nil, state(path+"/external_number", "Voucher "+v.ID+" is "+v.Posted.Number+" of "+v.Posted.On+
				" in the ledger already; a recorded number never changes")
		}
	}
	if len(numbered) == 0 {
		return nil, nil
	}
	if b.Version++; b.PostedCount() == len(b.Vouchers) {
		b.Status, b.Posted = StatusPosted, &by
	}
	return numbered, nil
}

// PostedCount is how many vouchers have their number in the ledger.
func (b *Batch) PostedCount() int {
	n := 0
	for i := range b.Vouchers {
		if b.Vouchers[i].Posted != nil {
			n++
		}
	}
	return n
}

// Formats of a batch's files.
const (
	FormatJSON    = "json"
	FormatCSV     = "csv"
	FormatKingdee = "kingdee"
	FormatYonyou  = "yonyou"
)

// File is a file of a released batch.
type File struct {
	Format    string
	Name      string
	MediaType string
	Content   []byte
	SHA256    string
}

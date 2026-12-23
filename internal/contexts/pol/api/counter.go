package api

import (
	"context"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// What the operator's tool asks of POL after a restore that lost the last minutes (brant-admin counter;
// ops/runbook-recovery.md): the numbers issued in them are on documents outside, and the restored counter
// would issue them again to other documents. The tool runs as a system actor and no route leads here: the
// command below no person and no AI actor can hold.
const (
	CommandAdvanceCounter = "number_counter.advance"
	StatusAdvanced        = "advanced"

	// CounterActorID is the ID of the tool's system actor.
	CounterActorID = "pol.counter"
)

// CounterPermissions are what that actor needs: the command, and POL's read for what it answers.
var CounterPermissions = []string{CommandAdvanceCounter, "pol.read"}

// AdvanceCounter moves the counter that number.issue counts DocumentType on now, that of the type's
// numbering rule in force and the period it is in, on to the value To. The values passed over are never
// issued: the next number is of a value above To. A counter never goes back, so To is above its last value,
// and at most what the rule holds (INVALID_KNOWN_VALUE at /args/to). Without one rule in force the refusal is
// that of number.issue. The counter of a period that is over is not moved: nothing is issued on it any more.
// The audit trail keeps the actor and the Reason; the receipt's ObjectID is <document type>:<period> and its
// RowVersion the counter's value.
type AdvanceCounter struct {
	IdempotencyKey string
	DocumentType   string
	To             int64
	Reason         string
}

// Validate checks the closed contract.
func (c AdvanceCounter) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !DocumentTypeKnown(c.DocumentType):
		return schema("/args/document_type")
	case c.To < 1:
		return schema("/args/to")
	}
	return reason(c.Reason)
}

// CounterAdvance is what an AdvanceCounter does, computed by the functions of the command and of
// number.issue: the counter of DocumentType and Period goes from the value From to To, FirstPassedOver and
// LastPassedOver are the numbers of the first and the last value nothing will be issued for, and Next is the
// number issued next, or NextRefusal why there is none.
type CounterAdvance struct {
	DocumentType    string
	Period          string
	From, To        int64
	FirstPassedOver string
	LastPassedOver  string
	Next            *NextNumber
	NextRefusal     *Refusal
}

// Counters is POL's entry point for the operator's tool. CheckCounterAdvance answers what AdvanceCounter
// would, a refusal included, and changes nothing.
type Counters interface {
	AdvanceCounter(ctx context.Context, cmd AdvanceCounter) (Receipt, error)
	CheckCounterAdvance(ctx context.Context, cmd AdvanceCounter) (CounterAdvance, error)
}

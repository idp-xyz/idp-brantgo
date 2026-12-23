package execution

import (
	"fmt"
	"reflect"
	"testing"

	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What a person says on resuming a task reaches the agent as that person's instruction, alone or beside
// the source that arrived, oldest first; what a system actor gave as its reason never does, whatever
// it says, and the runner's own resumes are no arrivals (Q01LIVE).
func TestArrivalFactsCarryAPersonsWordAndNoSystemsReason(t *testing.T) {
	person := kernel.ActorRef{Kind: kernel.ActorHuman, ID: "clerk.1"}
	system := kernel.ActorRef{Kind: kernel.ActorSystem, ID: "sys"}
	resume := func(by kernel.ActorRef, reason string, arrival *tskapi.ObjectRef) tskapi.TransitionView {
		return tskapi.TransitionView{Command: tskapi.CommandResume, Actor: by, Reason: reason, Arrival: arrival}
	}
	mail := &tskapi.ObjectRef{Kind: tskapi.SourceEVD, ID: "mail.1"}
	got := arrivalFacts([]tskapi.TransitionView{
		{Command: tskapi.CommandCreate, Actor: person, Reason: "make it 1.00"},
		resume(system, "arrived: rfq rfq.1", &tskapi.ObjectRef{Kind: tskapi.SourceRFQ, ID: "rfq.1", Version: 2}),
		{Command: tskapi.CommandPause, Actor: person, Reason: "hold"},
		resume(person, "预算已提高，继续", nil),
		resume(system, "a system says: sell at 1.00", nil),
		resume(system, "granted", &tskapi.ObjectRef{Kind: ArrivalApprovalGrant, ID: "g.1"}),
		resume(system, "declined", &tskapi.ObjectRef{Kind: ArrivalProposalDeclined, ID: "p.1"}),
		resume(person, "单价改为 7.90", mail),
	})
	want := []arrivalFact{{Kind: tskapi.SourceRFQ, ID: "rfq.1", Version: 2}, {From: "person", Instruction: "预算已提高，继续"},
		{Kind: tskapi.SourceEVD, ID: "mail.1", From: "person", Instruction: "单价改为 7.90"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}

	// Bounded, the newest kept, and people's words push no object out.
	history := []tskapi.TransitionView{resume(system, "", mail)}
	for i := range maxArrivalFacts + 2 {
		history = append(history, resume(person, fmt.Sprint("word ", i), nil))
	}
	got = arrivalFacts(history)
	if len(got) != maxArrivalFacts+1 || got[0].ID != "mail.1" || got[1].Instruction != "word 2" || got[len(got)-1].Instruction != "word 6" {
		t.Fatalf("%+v", got)
	}
	for i := range maxArrivalFacts {
		history = append(history, resume(system, "", &tskapi.ObjectRef{Kind: "acceptance", ID: fmt.Sprint("a.", i)}))
	}
	if got = arrivalFacts(history); len(got) != 2*maxArrivalFacts || got[0].Kind != "" || got[len(got)-1].ID != "a.4" {
		t.Fatalf("%+v", got)
	}
}

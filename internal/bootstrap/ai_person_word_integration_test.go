//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai/adapters/model"
	"go.idp.xyz/idp-brant/internal/ai/capability"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// repricer is an agent that changes a price as step 4 of the Q01 prompt says, from what it is given
// and nothing else: the facts, then the answers of its own calls. Its first draft names legal terms
// that are not in force.
type repricer struct {
	facts, refused string
}

func (m *repricer) Complete(_ context.Context, req model.Request) (model.Response, error) {
	var answers []map[string]any
	for _, x := range req.Messages[2:] {
		if x.Role == model.RoleTool {
			var a map[string]any
			if err := json.Unmarshal([]byte(x.Content), &a); err != nil {
				return model.Response{}, err
			}
			answers = append(answers, a)
			if a["ok"] == false {
				m.refused = x.Content
			}
		}
	}
	reply := model.Message{Role: model.RoleAssistant, Content: "The draft waits for a person."}
	finish := "stop"
	ask := func(name string, args map[string]any) {
		reply, finish = model.Message{Role: model.RoleAssistant, ToolCalls: []model.ToolCall{tc(fmt.Sprint("m", len(answers)), name, args)}}, "tool_calls"
	}
	const quote = "quote.word"
	switch len(answers) {
	case 0:
		m.facts = req.Messages[1].Content
		ask(capability.ReadQuote, map[string]any{"QuoteID": quote})
	case 1:
		read := answers[0]["result"].(map[string]any)["result"].(map[string]any)
		ask(trdapi.CommandRevise, map[string]any{"QuoteID": quote, "ExpectedVersion": read["root_version"], "BaseRevision": read["draft_revision"]})
	case 2, 3:
		data := answers[0]["result"].(map[string]any)["result"].(map[string]any)["draft"].(map[string]any)
		for _, l := range data["Lines"].([]any) {
			l.(map[string]any)["UnitPrice"] = "8.88"
		}
		if len(answers) == 2 {
			data["LegalTermsRef"] = map[string]any{"Kind": "legal_terms", "ID": "legal.nobody-published", "Revision": 1}
		}
		ask(trdapi.CommandSaveDraft, map[string]any{"QuoteID": quote, "ExpectedVersion": answers[1]["row_version"], "Data": data})
	}
	return model.Response{Model: "scripted-q01-v1", Message: reply, FinishReason: finish}, nil
}

// A person who works on the task answers the waiting agent in their own name (Q01LIVE): the words
// reach the agent's next turn as that person's instruction beside what arrived, the agent revises the
// approved quote and saves the draft quote.get showed it with only the price changed, and a draft
// that names a configuration not in force is refused before TRD sees it, with what to read.
func TestAPersonsWordChangesAnApprovedQuote(t *testing.T) {
	w := newAgentWorld(t, true)
	w.activated("quote.word")
	before := w.getQuote("quote.word").Revisions[0].Data
	w.source(w.clerk, "mail.word", "合成客户邮件：请将单价改为 8.88 USD。")
	m := &repricer{}
	r := w.runner(m)
	rc := w.aiTask("task.word", tskapi.GoalOrderActive, tskapi.Target{QuoteID: "quote.word", CustomerID: "customer.1"}, nil, bundleRef(r),
		trdapi.CommandRevise, trdapi.CommandSaveDraft, capability.ReadQuote)
	wait, err := w.c.TSK.WaitTask(w.sys, tskapi.WaitTask{IdempotencyKey: w.key(), TaskID: "task.word", ExpectedVersion: rc.RowVersion,
		Wait: tskapi.WaitInput, Reason: "等待客户回复", ResponsibleID: "clerk.ai", Items: []string{"客户对报价的回复"}})
	w.must(err)
	_, err = w.c.TSK.ResumeTask(w.clerk, tskapi.ResumeTask{IdempotencyKey: w.key(), TaskID: "task.word", ExpectedVersion: wait.RowVersion,
		Reason: "单价改为 8.88 USD，其余不变", Arrival: &tskapi.ObjectRef{Kind: tskapi.SourceEVD, ID: "mail.word"}})
	w.must(err)
	res := w.turnOn(r, "task.word")
	if !strings.Contains(m.facts, `"arrivals":[{"kind":"evd_source","id":"mail.word","from":"person","instruction":"单价改为 8.88 USD，其余不变"}]`) {
		t.Fatalf("the facts after the person's word: %s", m.facts)
	}
	if fmt.Sprint(res.Refusals) != "[quote.save_draft "+kernel.CodeReferenceInvalid+"]" || len(res.Receipts) != 2 ||
		!strings.Contains(m.refused, `"/args/data/legal_terms_ref"`) || !strings.Contains(m.refused, "config.lookup") {
		t.Fatalf("the turn %+v, refused: %s", res, m.refused)
	}
	// What the agent said when it ended its turn stands in the task's history, for the person it waits for.
	view, err := w.c.TSK.GetTask(w.clerk, "task.word")
	w.must(err)
	i := slices.IndexFunc(view.History, func(h tskapi.TransitionView) bool { return h.Command == tskapi.CommandVerify })
	if i < 0 || view.History[i].Reason != "The draft waits for a person." || view.Lifecycle != tskapi.StateWaitingInput {
		t.Fatalf("the task after the agent's turn: %+v", view)
	}
	q := w.getQuote("quote.word")
	if len(q.Revisions) != 2 || q.WorkingRevision != 2 {
		t.Fatalf("the quote %+v", q)
	}
	want, got := before, q.Revisions[1].Data
	want.Lines = slices.Clone(want.Lines)
	for i := range want.Lines {
		if want.Lines[i].UnitPrice == "8.88" {
			t.Fatal("the fixture's price is the new one")
		}
		want.Lines[i].UnitPrice = "8.88"
	}
	a, _ := json.Marshal(want)
	b, _ := json.Marshal(got)
	if string(a) != string(b) {
		t.Fatalf("more than the price changed:\n%s\n%s", a, b)
	}
}

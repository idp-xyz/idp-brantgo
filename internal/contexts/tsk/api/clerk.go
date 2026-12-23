package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// ClerkQuery asks for a page of the tasks that wait for the system and for nobody else: every manual
// task in created, scoping, running, verifying or stopping, and every AI task in verifying or stopping
// that nothing changed since AgentIdleSince (until then it is its agent runner's). They come in the
// order of their task IDs. After is the last ID of the previous page, empty for the first. Limit is 0
// (kernel.DefaultListPage) to kernel.MaxListPage.
type ClerkQuery struct {
	AgentIdleSince time.Time
	After          string
	Limit          int
}

// Validate checks the closed contract.
func (q ClerkQuery) Validate() error {
	switch {
	case q.After != "" && !kernel.ValidIdentifier(q.After):
		return schema("/after")
	case q.Limit < 0 || q.Limit > kernel.MaxListPage:
		return schema("/limit")
	}
	return nil
}

// ClerkTask is a task as the task clerk sees it.
type ClerkTask struct {
	TaskID      string
	GoalCode    string
	GoalVersion int64
	Lifecycle   string
	ControlMode string
	TaskVersion int64
	Target      Target
}

// ClerkQueries is what the task clerk (brant-worker -tasks) reads of TSK.
type ClerkQueries interface {
	// TasksForClerk returns a page of a ClerkQuery's tasks the caller sees. It needs tsk.read. It is
	// not audited: the clerk asks every few seconds, and each command it sends on a task is.
	TasksForClerk(ctx context.Context, q ClerkQuery) ([]ClerkTask, error)
}

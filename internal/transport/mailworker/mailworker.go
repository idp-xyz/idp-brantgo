// Package mailworker moves mail between a company's mail server and EVD (WBS S7-07; brant-worker
// -mail): it reads one mailbox over IMAP and has EVD archive what is new, and it sends over SMTP what
// people released. EVD decides everything about a message; this package only carries it.
//
// Several workers may serve one account. A message is archived in one transaction, and the next fetch
// begins after the last one archived, so a worker that stops between the two loses nothing. A sending
// is recorded before anything leaves and handed to one worker only; its result is recorded after. A
// worker that stops in between leaves a mail whose result nobody knows: it is found by its age and
// settled unknown, never sent again. A mail of unknown result is looked for in the server's mailbox
// of sent mail when that is configured; what is found there is evidence for the person who reconciles
// the mail (mail.reconcile), not a result.
//
// Log records name messages, mails and operations by their IDs, never an address, a subject or a text.
package mailworker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/foundation/mail"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Actor is the system actor the worker acts as. brant-admin mail grants it exactly
// evdapi.MailWorkerPermissions.
const Actor = "system:mail.worker"

const (
	fetchBatch  = 50               // messages of one IMAP session
	sendPoll    = 5 * time.Second  // wait between looks for released mail
	lookUpEvery = 10 * time.Minute // wait between looks for the copies of mails of unknown result
	settleRetry = 5 * time.Second  // wait before a result that could not be recorded is recorded again
)

// Worker serves one mail account of one company.
type Worker struct {
	Mail       evdapi.MailWorker
	Scope      kernel.Scope
	AccountRef string // the label the company knows the account by
	Address    string // the account's address, which its mail is sent from
	// Reader reads Mailbox, from the messages of the day Since on; nil: the worker receives nothing.
	Reader  *mail.Reader
	Mailbox string
	Since   time.Time
	// SentMailbox is the mailbox where the server keeps copies of sent mail; empty: no copy is looked for.
	SentMailbox string
	// Sender sends the released mail; nil: the worker sends nothing.
	Sender *mail.Sender
	Logger *slog.Logger

	lookUpAt time.Time // when copies are looked for next; only Send uses it
}

// Run opens the account and serves it until ctx ends: it looks for new messages every poll. A sending
// under way when ctx ends is finished and recorded first.
func (w *Worker) Run(ctx context.Context, poll time.Duration) error {
	if err := w.Open(ctx); err != nil {
		return err
	}
	var loops sync.WaitGroup
	if w.Reader != nil {
		loops.Go(func() { w.every(ctx, poll, "receiving mail failed", w.Receive) })
	}
	if w.Sender != nil {
		loops.Go(func() { w.every(ctx, sendPoll, "sending mail failed", w.Send) })
	}
	loops.Wait()
	return ctx.Err()
}

func (w *Worker) every(ctx context.Context, wait time.Duration, failure string, pass func(context.Context) error) {
	for ctx.Err() == nil {
		if err := pass(ctx); err != nil && ctx.Err() == nil {
			w.Logger.Error(failure, "account", w.AccountRef, "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func (w *Worker) act(ctx context.Context) (context.Context, error) {
	return identity.WithPrincipal(ctx, identity.Principal{Actor: kernel.ActorRef{Kind: kernel.ActorSystem, ID: Actor}, Scope: w.Scope})
}

// Open tells EVD which account the worker serves and what for: from then on the company's mail
// channel is configured.
func (w *Worker) Open(ctx context.Context) error {
	ctx, err := w.act(ctx)
	if err != nil {
		return err
	}
	_, err = w.Mail.OpenMailAccount(ctx, evdapi.OpenMailAccount{AccountRef: w.AccountRef, Address: w.Address, Receives: w.Reader != nil, Sends: w.Sender != nil})
	return err
}

// Receive has EVD archive every new message of the mailbox, in the order of their UIDs. It ends at
// the first one that cannot be archived: the next pass begins with it.
func (w *Worker) Receive(ctx context.Context) error {
	ctx, err := w.act(ctx)
	if err != nil {
		return err
	}
	q := mail.Query{Mailbox: w.Mailbox, Since: w.Since, Limit: fetchBatch, MaxBytes: evdapi.MaxStoredMailBytes, After: func(uidValidity uint32) (uint32, error) {
		return w.Mail.MailPosition(ctx, w.AccountRef, w.Mailbox, uidValidity)
	}}
	for n := fetchBatch; n == fetchBatch; {
		n = 0
		err = w.Reader.Fetch(ctx, q, func(f mail.Fetched) error {
			n++
			m := evdapi.ReceivedMail{AccountRef: w.AccountRef, Mailbox: w.Mailbox, UIDValidity: f.UIDValidity, UID: f.UID, ReceivedAt: f.ReceivedAt, Size: f.Size,
				Raw: f.Raw, HeaderOnly: f.HeaderOnly}
			if y := m.ReceivedAt.Year(); y < 1970 || y > 9998 {
				m.ReceivedAt = time.Now() // the server states no time
			}
			r, err := w.Mail.ReceiveMail(ctx, m)
			if err == nil && !r.Replayed {
				w.Logger.Info("mail archived", "account", w.AccountRef, "uid", f.UID, "message_id", r.ObjectID, "status", r.Status)
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Send sends every released mail, one after the other. Before, it settles what a worker that stopped
// left; after, it looks for the copies of mails of unknown result when that is due.
func (w *Worker) Send(ctx context.Context) error {
	ctx, err := w.act(ctx)
	if err != nil {
		return err
	}
	stale, err := w.Mail.SettleStaleSendings(ctx, w.AccountRef)
	if err != nil {
		return err
	}
	if stale > 0 {
		w.Logger.Warn("mails left by a worker that stopped while sending are of unknown result", "account", w.AccountRef, "mails", stale)
	}
	unknown := stale > 0
	for ctx.Err() == nil {
		m, err := w.Mail.BeginSending(ctx, w.AccountRef)
		if err != nil {
			return err
		}
		if m == nil {
			break
		}
		outcome, err := w.send(ctx, *m)
		if err != nil {
			return err
		}
		unknown = unknown || outcome == evdapi.MailUnknown
	}
	if w.Reader == nil || w.SentMailbox == "" || ctx.Err() != nil || (!unknown && time.Now().Before(w.lookUpAt)) {
		return ctx.Err()
	}
	w.lookUpAt = time.Now().Add(lookUpEvery)
	return w.lookUp(ctx)
}

var outcomes = map[mail.Outcome]string{mail.Accepted: evdapi.MailSent, mail.Refused: evdapi.MailRefused, mail.NotSent: evdapi.MailNotSent, mail.Unknown: evdapi.MailUnknown}

// send sends m once and records what became of it, also when the worker is asked to stop meanwhile. A
// result that cannot be recorded is tried again until it is, or the worker stops: the mail is then
// found by its age.
func (w *Worker) send(stop context.Context, m evdapi.MailToSend) (string, error) {
	ctx := context.WithoutCancel(stop)
	sending, cancel := context.WithDeadline(ctx, m.Deadline)
	defer cancel()
	s := w.Sender.Send(sending, m.From, m.Recipients, m.Raw)
	result := evdapi.SendingResult{MailID: m.MailID, OperationID: m.OperationID, Outcome: outcomes[s.Outcome], Stage: s.Stage, ReplyCode: s.Code, StatusCode: s.Status,
		Detail: s.Text, Recipient: s.Recipient}
	log := w.Logger.With("account", w.AccountRef, "mail_id", m.MailID, "operation_id", m.OperationID, "outcome", result.Outcome, "stage", s.Stage)
	for {
		r, err := w.Mail.SettleSending(ctx, result)
		if err == nil {
			if r.Status != result.Outcome {
				log.Warn("the mail was settled before its result came", "status", r.Status)
			} else {
				log.Info("mail sending settled")
			}
			return result.Outcome, nil
		}
		if _, refused := kernel.AsRejection(err); refused {
			return result.Outcome, errors.Join(errors.New("mail "+m.MailID+": the result "+result.Outcome+" is not recorded"), err)
		}
		log.Error("the result of a sending could not be recorded yet", "error", err)
		select {
		case <-stop.Done():
			return result.Outcome, err
		case <-time.After(settleRetry):
		}
	}
}

// lookUp looks for the copies of mails of unknown result in the mailbox of sent mail.
func (w *Worker) lookUp(ctx context.Context) error {
	open, err := w.Mail.UnknownMails(ctx, w.AccountRef)
	if err != nil {
		return err
	}
	for _, m := range open {
		found, err := w.Reader.Find(ctx, w.SentMailbox, m.HeaderID)
		if err != nil {
			return err
		}
		if found == nil {
			continue
		}
		if _, err = w.Mail.RecordMailCopy(ctx, evdapi.FoundMailCopy{MailID: m.MailID, OperationID: m.OperationID, Mailbox: w.SentMailbox, UID: found.UID}); err != nil {
			return err
		}
		w.Logger.Info("a copy of a mail of unknown result lies in the mailbox of sent mail", "account", w.AccountRef, "mail_id", m.MailID, "operation_id", m.OperationID)
	}
	return nil
}

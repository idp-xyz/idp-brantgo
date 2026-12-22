package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/mail"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/transport/mailworker"
)

// mailUpstream is what EVD's mail asks of PTY, POL, TRD and FUL (Context Map R94, R95, R65, R96). EVD
// is composed before them, so it asks for this when a command or a query needs it (D-2).
func (c *Contexts) mailUpstream() evd.MailUpstream {
	return evd.MailUpstream{Customers: c.PTY, Numbers: c.POL, Trade: c.TRD, Shipments: c.FUL}
}

// The environment variables of a mail account's user names and passwords, and the only place they
// come from: no flag, no file and no table holds them.
const (
	envIMAPUsername = "IDP_BRANT_MAIL_IMAP_USERNAME"
	envIMAPPassword = "IDP_BRANT_MAIL_IMAP_PASSWORD"
	envSMTPUsername = "IDP_BRANT_MAIL_SMTP_USERNAME"
	envSMTPPassword = "IDP_BRANT_MAIL_SMTP_PASSWORD"
)

// MailConfig is the account of brant-worker -mail: one mailbox of one company.
type MailConfig struct {
	Scope      string // tenant/company
	AccountRef string // the label the company knows the account by
	Address    string // the address its mail is sent from
	// IMAP is the server to read from, imaps://host[:993] or imap://host[:143]; empty: nothing is
	// received. The messages the server received from the day Since (YYYY-MM-DD) on are archived.
	IMAP    string
	Mailbox string
	Since   string
	// SentMailbox is where the server keeps copies of sent mail; empty: no copy is looked for.
	SentMailbox string
	// SMTP is the server to send through, smtps://host[:465] or smtp://host[:587]; empty: nothing is sent.
	SMTP   string
	Logger *slog.Logger
}

// MailWorker assembles the mail worker of cfg over c. getenv reads the environment (os.Getenv).
func (c *Contexts) MailWorker(cfg MailConfig, getenv func(string) string) (*mailworker.Worker, error) {
	scopes, err := ParseScopes(cfg.Scope)
	switch {
	case err != nil:
		return nil, err
	case len(scopes) != 1:
		return nil, errors.New("the mail worker serves one tenant/company")
	case !kernel.ValidIdentifier(cfg.AccountRef):
		return nil, errors.New("the mail account needs a label of letters, digits, '.', '_', ':' and '-'")
	case !kernel.ValidMailAddress(cfg.Address):
		return nil, errors.New("the mail account needs its mail address")
	case cfg.IMAP == "" && cfg.SMTP == "":
		return nil, errors.New("the mail worker needs a server to read from (IMAP), one to send through (SMTP), or both")
	case cfg.IMAP == "" && cfg.SentMailbox != "":
		return nil, errors.New("the mailbox of sent mail is read over IMAP: name the IMAP server too")
	}
	w := &mailworker.Worker{Mail: c.EVD, Scope: scopes[0], AccountRef: cfg.AccountRef, Address: cfg.Address, Mailbox: cfg.Mailbox, SentMailbox: cfg.SentMailbox, Logger: cfg.Logger}
	if cfg.IMAP != "" {
		r := &mail.Reader{}
		if r.Endpoint, err = mail.ParseIMAP(cfg.IMAP); err != nil {
			return nil, err
		}
		if r.Credentials, err = mail.NewCredentials(getenv(envIMAPUsername), getenv(envIMAPPassword)); err != nil {
			return nil, fmt.Errorf("%s and %s: %w", envIMAPUsername, envIMAPPassword, err)
		}
		if cfg.Mailbox == "" {
			return nil, errors.New("the mail worker needs the mailbox to read")
		}
		if w.Since, err = time.Parse(time.DateOnly, cfg.Since); err != nil {
			return nil, errors.New("the mail worker needs the first day (YYYY-MM-DD) whose messages it archives")
		}
		w.Reader = r
	}
	if cfg.SMTP != "" {
		s := &mail.Sender{Timeout: evdapi.SendingTimeout}
		if s.Endpoint, err = mail.ParseSMTP(cfg.SMTP); err != nil {
			return nil, err
		}
		if s.Credentials, err = mail.NewCredentials(getenv(envSMTPUsername), getenv(envSMTPPassword)); err != nil {
			return nil, fmt.Errorf("%s and %s: %w", envSMTPUsername, envSMTPPassword, err)
		}
		w.Sender = s
	}
	return w, nil
}

// ProvisionMailWorker gives the mail worker's system actor exactly evdapi.MailWorkerPermissions with
// data scope company (brant-admin mail). Messages nobody has filed yet belong to it: with team they
// belong to that team, whose members then see them; without one only actors with data scope company
// do. It returns the company's authority epoch after the change.
func (p *Platform) ProvisionMailWorker(ctx context.Context, tenant, company, team string) (int64, error) {
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return 0, err
	}
	actor, err := kernel.NewActorRef(kernel.ActorSystem, mailworker.Actor)
	if err != nil {
		return 0, err
	}
	return p.inAuthority(ctx, scope, func(ctx context.Context, exec bentopg.Executor, g authorization.Grants, now time.Time) (int64, error) {
		if err := g.Provision(ctx, exec, scope); err != nil {
			return 0, err
		}
		if _, err := g.Put(ctx, exec, scope, actor, evdapi.MailWorkerPermissions, now); err != nil {
			return 0, err
		}
		return g.SetDataScope(ctx, exec, scope, actor.ID, authorization.DataScopeCompany, team, now)
	})
}

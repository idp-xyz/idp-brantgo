// brant-admin is the operator's out-of-band tool for a tenant and company: it provisions the
// authority row and sets one actor's permissions and data scope (Python Core.provision). It is not
// a user command and never runs behind the HTTP API; the identity provider and an administration
// process own access in production.
//
//	brant-admin grant -tenant t -company c -actor alice -kind human -permissions rfq.save_draft,inq.read -data-scope company
//	brant-admin role -tenant t -company c -role trade.clerk -name 外贸业务员 -templates sales_clerk,merchandiser
//	brant-admin assign -tenant t -company c -actor alice -kind human -name 爱丽丝 -roles trade.clerk -data-scope team -team east
//	brant-admin revoke -tenant t -company c -actor alice
//	brant-admin name -tenant t -company c -actor alice -name 爱丽丝
//	brant-admin inbox -tenant t -company c
//	brant-admin agent -tenant t -company c
//	brant-admin channel -tenant t -company c
//	brant-admin mail -tenant t -company c -team sales
//	brant-admin counter -tenant t -company c -type invoice -to 45 -reason "restore of 2026-12-22, INV-2026-00045 is with a customer" [-apply]
//	brant-admin tasks -tenant t -company c
//	brant-admin tenant close -tenant t -operator zhang.san -reason 合同到期
//	brant-admin tenant reopen -tenant t -operator zhang.san -reason 续约
//	brant-admin tenant status -tenant t
//	brant-admin tenant export -tenant t [-company c] -out DIR
//	brant-admin tenant verify-export DIR [-compare -operator zhang.san]
//	brant-admin tenant erase -tenant t -manifest-sha256 HASH -operator zhang.san [-confirm t]
//
// Roles and their templates are BC-D02: templates come from the master archive; a forbidden
// combination (separation of duties) is refused. An actor's permissions are derived from its roles
// when assign runs and stored in its grant; a command is authorized against the stored list. So
// after a release that changes what a template holds, run assign again for every actor that holds
// the template, with the roles it already has, and role again for every tenant role that merges it
// (role re-derives all holders of that role). Until then the actor keeps what it was given.
//
// revoke closes one actor's account in one company: every request is refused from then on, also with a
// token the identity provider gave before and that has minutes to live. It is the first step when a
// person leaves or loses a computer (ops/runbook-identity-provider.md); assign or grant opens the
// account again. Somebody who works in several companies is revoked in each.
//
// -name is what colleagues call the person. Records name an actor by its ID, the code the identity provider
// gives and nobody changes; pages show the name beside it. Without -name, grant and assign leave the name as
// it is. name changes it alone, also of a closed account, which assign would open again; an empty name takes
// it away. The name is a person's data: this tool does not print it, and it stands in no event and no log.
//
// inbox provisions the event consumers of every context (brant-worker -dispatch): each consumer's
// system actor system:inbox.<consumer> gets exactly the permissions its subscriptions declare,
// with data scope company. Run it for every company the consumers serve, and again after a release
// that adds a consumer or changes its permissions. One consumer can also be set by hand with
// grant -kind system -actor inbox.<consumer>.
//
// agent provisions the AI agent runner's system actor system:ai.runner (brant-worker -agent) with
// exactly the permissions it moves tasks with (task.scope, task.pause, task.wait, task.resume,
// task.verify, goal.verify, task.bind_object, task.finish_stop and what they read and do at TRD), data
// scope company. The AI agents themselves get the role template ai_q01_agent with assign -kind ai.
//
// channel provisions the system actor system:ico.channel (brant-worker -dispatch), which carries what two
// companies of one group say to each other, with exactly the permissions it receives messages and
// settles its own with, data scope company. Each of the two companies runs it for itself: without it
// a company takes and gives no message, whatever its counterpart registered.
//
// mail provisions the mail worker's system actor system:mail.worker (brant-worker -mail) with exactly
// the permissions it archives and sends with, data scope company. Received messages nobody has filed
// yet belong to it: with -team the members of that team see and file them, without it only actors
// with data scope company do.
//
// counter moves the counter of a document type on, after a restore that lost the last minutes
// (ops/runbook-recovery.md): the documents numbered in them are outside, and the restored counter would
// give their numbers to other documents. It prints which numbers would never be issued and which comes
// next, and changes nothing without -apply. A counter never goes back, so a value too high stays: read
// what it prints first. The counter is that of the type's numbering rule in force and the period it is
// in now; the reason, with the name of who decided, stays in POL's audit trail under system:pol.counter,
// the actor the tool provisions for itself.
//
// tasks provisions the task clerk's system actor system:tsk.clerk (brant-worker -tasks), which starts,
// verifies and stops the tasks people work on, with exactly the permissions it does that with, data scope
// company.
//
// tenant takes a whole tenant out, all its companies (internal/foundation/tenantexit; the order in which people use it,
// with who asks and who approves, is ops/runbook-tenant-exit.md). It connects with IDP_BRANT_MIGRATOR_DSN as the owner of
// the schemas and refuses any other role. What it says while it works goes to the standard error, the tenant's record as
// JSON to the standard output.
//
//	close          every token of the tenant is refused at once; closed when its events are published (-wait). Erasure from
//	               -days (30 or more) later on
//	reopen         gives back what close ended, until the erasure begins
//	export         every row and file of the tenant into a new directory, readable without Brant
//	verify-export  checks an export by itself; with -compare also against the database, which records it for the erasure
//	erase          says what it would erase; with -confirm it erases, if the tenant is closed and the export that the hash
//	               names was compared. Before the waiting time is over it asks for -early-reason. A broken run is
//	               repeated with the same command. -record FILE in place of the hash repeats a finished erasure after a
//	               backup has brought the tenant back
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/bootstrap/version"
)

func main() {
	if version.Asked(os.Stdout, "brant-admin", os.Args[1:]) {
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "brant-admin:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && (args[0] == "role" || args[0] == "assign") {
		return roles(args)
	}
	if len(args) > 0 && (args[0] == "revoke" || args[0] == "name") {
		return account(args)
	}
	if len(args) > 0 && args[0] == "inbox" {
		return inbox(args)
	}
	if len(args) > 0 && args[0] == "agent" {
		return worker(args, (*bootstrap.Platform).ProvisionAgentRunnerFor)
	}
	if len(args) > 0 && args[0] == "channel" {
		return worker(args, (*bootstrap.Platform).ProvisionChannelFor)
	}
	if len(args) > 0 && args[0] == "tasks" {
		return worker(args, (*bootstrap.Platform).ProvisionTaskClerkFor)
	}
	if len(args) > 0 && args[0] == "mail" {
		return mail(args)
	}
	if len(args) > 0 && args[0] == "counter" {
		return counter(args)
	}
	if len(args) > 0 && args[0] == "tenant" {
		return tenant(args[1:])
	}
	if len(args) == 0 || args[0] != "grant" {
		return errors.New("usage: brant-admin grant|role|assign|revoke|name|inbox|agent|channel|mail|tasks|counter -tenant ... -company ..., " +
			"or brant-admin tenant ... (see the package comment)")
	}
	fs := flag.NewFlagSet("grant", flag.ContinueOnError)
	tenant := fs.String("tenant", "", "tenant ID")
	company := fs.String("company", "", "company ID")
	actor := fs.String("actor", "", "actor ID, the token's actor claim")
	kind := fs.String("kind", "", "actor kind: human, ai or system")
	permissions := fs.String("permissions", "", "comma-separated permissions; the actor gets exactly these")
	dataScope := fs.String("data-scope", "", "own, team or company; empty keeps the current one (own for a new actor)")
	team := fs.String("team", "", "team ID, required for -data-scope team")
	name := fs.String("name", "", "what colleagues call the actor; empty leaves the name as it is")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	if dsn == "" {
		return errors.New("IDP_BRANT_POSTGRES_DSN is required")
	}
	var perms []string
	for _, p := range strings.Split(*permissions, ",") {
		if p = strings.TrimSpace(p); p != "" {
			perms = append(perms, p)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn})
	if err != nil {
		return err
	}
	defer platform.Close()
	epoch, err := platform.ProvisionActor(ctx, *tenant, *company, *actor, *kind, perms, *dataScope, *team)
	if err == nil && *name != "" {
		err = platform.NameFor(ctx, *tenant, *company, *actor, *name)
	}
	if err != nil {
		return err
	}
	fmt.Printf("GRANTED %s/%s %s:%s %d permissions, authority epoch %d\n", *tenant, *company, *kind, *actor, len(perms), epoch)
	return nil
}

// roles runs `role` (define a tenant role from templates) and `assign` (give an actor roles).
func roles(args []string) error {
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	tenant := fs.String("tenant", "", "tenant ID")
	company := fs.String("company", "", "company ID")
	role := fs.String("role", "", "role: tenant role code to define")
	name := fs.String("name", "", "role: display name; assign: what colleagues call the actor, empty leaves it as it is")
	templates := fs.String("templates", "", "role: comma-separated role templates to merge")
	actor := fs.String("actor", "", "assign: actor ID")
	kind := fs.String("kind", "", "assign: actor kind human, ai or system")
	assigned := fs.String("roles", "", "assign: comma-separated roles (templates or tenant roles); the actor gets exactly these")
	dataScope := fs.String("data-scope", "", "assign: own, team or company")
	team := fs.String("team", "", "assign: team ID for -data-scope team")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	if dsn == "" {
		return errors.New("IDP_BRANT_POSTGRES_DSN is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn})
	if err != nil {
		return err
	}
	defer platform.Close()
	var epoch int64
	if args[0] == "role" {
		epoch, err = platform.DefineRoleFor(ctx, *tenant, *company, *role, *name, split(*templates))
	} else {
		epoch, err = platform.AssignRolesFor(ctx, *tenant, *company, *actor, *kind, split(*assigned), *dataScope, *team)
		if err == nil && *name != "" {
			err = platform.NameFor(ctx, *tenant, *company, *actor, *name)
		}
	}
	if err != nil {
		return err
	}
	fmt.Printf("DONE %s %s/%s, authority epoch %d\n", args[0], *tenant, *company, epoch)
	return nil
}

// account runs `revoke` (close an actor's account in a company) and `name` (what colleagues call the actor).
func account(args []string) error {
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	tenant := fs.String("tenant", "", "tenant ID")
	company := fs.String("company", "", "company ID")
	actor := fs.String("actor", "", "actor ID, the token's actor claim")
	var name *string
	if args[0] == "name" {
		name = fs.String("name", "", "what colleagues call the actor; empty takes the name away")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	if dsn == "" {
		return errors.New("IDP_BRANT_POSTGRES_DSN is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn})
	if err != nil {
		return err
	}
	defer platform.Close()
	if name != nil {
		if err = platform.NameFor(ctx, *tenant, *company, *actor, *name); err == nil {
			fmt.Printf("DONE name %s/%s %s\n", *tenant, *company, *actor)
		}
		return err
	}
	epoch, err := platform.RevokeFor(ctx, *tenant, *company, *actor)
	if err != nil {
		return err
	}
	fmt.Printf("REVOKED %s/%s %s, authority epoch %d\n", *tenant, *company, *actor, epoch)
	return nil
}

// inbox grants the system actor of every event consumer what its subscriptions declare.
func inbox(args []string) error {
	fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
	tenant := fs.String("tenant", "", "tenant ID")
	company := fs.String("company", "", "company ID")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	if dsn == "" {
		return errors.New("IDP_BRANT_POSTGRES_DSN is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn})
	if err != nil {
		return err
	}
	defer platform.Close()
	grants, epoch, err := platform.ProvisionInboxFor(ctx, *tenant, *company)
	if err != nil {
		return err
	}
	for _, g := range grants {
		fmt.Printf("GRANTED %s/%s %s %d permissions %s\n", *tenant, *company, g.Actor, len(g.Permissions), strings.Join(g.Permissions, ","))
	}
	fmt.Printf("DONE inbox %s/%s, %d consumers, authority epoch %d\n", *tenant, *company, len(grants), epoch)
	return nil
}

// worker runs `agent`, `channel` and `tasks`: provision grants the worker's system actor what it works with in one
// company.
func worker(args []string, provision func(p *bootstrap.Platform, ctx context.Context, tenant, company string) (int64, error)) error {
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	tenant := fs.String("tenant", "", "tenant ID")
	company := fs.String("company", "", "company ID")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	if dsn == "" {
		return errors.New("IDP_BRANT_POSTGRES_DSN is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn})
	if err != nil {
		return err
	}
	defer platform.Close()
	epoch, err := provision(platform, ctx, *tenant, *company)
	if err != nil {
		return err
	}
	fmt.Printf("DONE %s %s/%s, authority epoch %d\n", args[0], *tenant, *company, epoch)
	return nil
}

// mail grants the mail worker's system actor what it archives and sends mail with.
func mail(args []string) error {
	fs := flag.NewFlagSet("mail", flag.ContinueOnError)
	tenant := fs.String("tenant", "", "tenant ID")
	company := fs.String("company", "", "company ID")
	team := fs.String("team", "", "team that sees and files the messages nobody has filed yet")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	if dsn == "" {
		return errors.New("IDP_BRANT_POSTGRES_DSN is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn})
	if err != nil {
		return err
	}
	defer platform.Close()
	epoch, err := platform.ProvisionMailWorker(ctx, *tenant, *company, *team)
	if err != nil {
		return err
	}
	fmt.Printf("DONE mail %s/%s, authority epoch %d\n", *tenant, *company, epoch)
	return nil
}

// counter shows what moving a document type's counter on does and, with -apply, does it.
func counter(args []string) error {
	fs := flag.NewFlagSet("counter", flag.ContinueOnError)
	tenant := fs.String("tenant", "", "tenant ID")
	company := fs.String("company", "", "company ID")
	documentType := fs.String("type", "", "document type, such as invoice")
	to := fs.Int64("to", 0, "value the counter moves on to; the next number issued is of a value above it")
	reason := fs.String("reason", "", "why, and who decided it; kept in the audit trail")
	apply := fs.Bool("apply", false, "move the counter; without it nothing is changed")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	dsn := os.Getenv("IDP_BRANT_POSTGRES_DSN")
	if dsn == "" {
		return errors.New("IDP_BRANT_POSTGRES_DSN is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	platform, err := bootstrap.Open(ctx, bootstrap.Config{PostgresDSN: dsn})
	if err != nil {
		return err
	}
	defer platform.Close()
	a, err := platform.AdvanceCounter(ctx, *tenant, *company, *documentType, *to, *reason, *apply)
	if err != nil {
		return err
	}
	next := "none"
	if a.Next != nil {
		next = a.Next.Number
	} else if a.NextRefusal != nil {
		next = "none: " + a.NextRefusal.Code
	}
	fmt.Printf("COUNTER %s/%s %s, period %q: %d -> %d; never issued: %s to %s; next number: %s\n",
		*tenant, *company, a.DocumentType, a.Period, a.From, a.To, a.FirstPassedOver, a.LastPassedOver, next)
	if !*apply {
		fmt.Println("DRY-RUN: the counter is unchanged; run again with -apply to move it. It never goes back")
		return nil
	}
	fmt.Printf("DONE counter %s/%s %s\n", *tenant, *company, a.DocumentType)
	return nil
}

func split(list string) []string {
	var out []string
	for _, s := range strings.Split(list, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
)

const tenantUsage = "usage: brant-admin tenant close|reopen|status|export|verify-export|erase ... (see the package comment and ops/runbook-tenant-exit.md)"

// tenant runs the exit of a tenant: `tenant close`, `reopen`, `status`, `export`, `verify-export` and `erase`. All but
// verify-export without -compare connect as the owner role of the schemas, IDP_BRANT_MIGRATOR_DSN.
func tenant(args []string) error {
	if len(args) == 0 {
		return errors.New(tenantUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fs := flag.NewFlagSet("tenant "+args[0], flag.ContinueOnError)
	id := fs.String("tenant", "", "tenant ID")
	operator := fs.String("operator", "", "who runs the command, for the record: an identifier like zhang.san")
	switch args[0] {
	case "close":
		reason := fs.String("reason", "", "why the tenant is closed, for the record")
		days := fs.Int("days", bootstrap.MinTenantWaitingDays, "days from the closing to the erasure")
		wait := fs.Duration("wait", 10*time.Minute, "how long to wait until the tenant's events are published")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		return withExit(ctx, func(x *bootstrap.TenantExit) error {
			rec, err := x.Close(ctx, bootstrap.TenantCloseRequest{Tenant: *id, Operator: *operator, Reason: *reason, WaitingDays: *days, Wait: *wait})
			return show(rec, err)
		})
	case "reopen":
		reason := fs.String("reason", "", "why the tenant is reopened, for the record")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		return withExit(ctx, func(x *bootstrap.TenantExit) error { return show(x.Reopen(ctx, *id, *operator, *reason)) })
	case "status":
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		return withExit(ctx, func(x *bootstrap.TenantExit) error {
			rec, err := x.Status(ctx, *id)
			if err == nil && rec == nil {
				return fmt.Errorf("%s was never closed", *id)
			}
			return show(rec, err)
		})
	case "export":
		company := fs.String("company", "", "export this company only; such an export allows no erasure")
		out := fs.String("out", "", "the directory of the export: a new or an empty one")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		return withExit(ctx, func(x *bootstrap.TenantExit) error {
			m, sum, err := x.Export(ctx, bootstrap.TenantExportRequest{Tenant: *id, Company: *company, Dir: *out})
			if err != nil {
				return err
			}
			fmt.Printf("EXPORTED %s to %s: %s\nmanifest.json sha256 %s\n", *id, *out, contents(m), sum)
			return nil
		})
	case "verify-export":
		compare := fs.Bool("compare", false, "compare the export with the database as well, and record it when the tenant is closed")
		dir := ""
		// DIR may stand before the flags or after them.
		rest := args[1:]
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			dir, rest = rest[0], rest[1:]
		}
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if dir == "" && fs.NArg() == 1 {
			dir = fs.Arg(0)
		} else if dir == "" || fs.NArg() > 0 {
			return errors.New("usage: brant-admin tenant verify-export DIR [-compare -operator WHO]")
		}
		if !*compare {
			m, sum, err := bootstrap.VerifyTenantExport(dir)
			if err != nil {
				return err
			}
			fmt.Printf("VERIFIED %s: %s of %s are complete and unchanged\nmanifest.json sha256 %s\n", dir, contents(m), m.Tenant, sum)
			return nil
		}
		return withExit(ctx, func(x *bootstrap.TenantExit) error {
			m, sum, recorded, err := x.Compare(ctx, dir, *operator)
			if err != nil {
				return err
			}
			fmt.Printf("COMPARED %s: %s of %s are what the database holds\nmanifest.json sha256 %s\n", dir, contents(m), m.Tenant, sum)
			if recorded {
				fmt.Println("RECORDED: the erasure can name this export")
			} else {
				fmt.Println("NOT RECORDED: only an export of a whole, closed tenant allows its erasure")
			}
			return nil
		})
	case "erase":
		sum := fs.String("manifest-sha256", "", "SHA-256 of manifest.json of the export that was compared with the database")
		early := fs.String("early-reason", "", "why the erasure does not wait until the end of the waiting time, for the record")
		record := fs.String("record", "", "repeat, after a restore, the erasure this file records (the output of erase or status)")
		confirm := fs.String("confirm", "", "the tenant ID once more; without it nothing is erased")
		if err := parse(fs, args[1:]); err != nil {
			return err
		}
		r := bootstrap.TenantEraseRequest{Tenant: *id, Operator: *operator, ManifestSHA256: *sum, EarlyReason: *early, Confirm: *confirm}
		if *record != "" {
			raw, err := os.ReadFile(*record)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &r.Repeat); err != nil {
				return fmt.Errorf("%s: %w", *record, err)
			}
		}
		return withExit(ctx, func(x *bootstrap.TenantExit) error { return show(x.Erase(ctx, r)) })
	}
	return errors.New(tenantUsage)
}

// parse refuses what flag would leave unread: after a stray word every flag behind it is ignored.
func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%s: %q is not a flag, nothing was done", fs.Name(), fs.Arg(0))
	}
	return nil
}

func withExit(ctx context.Context, work func(x *bootstrap.TenantExit) error) error {
	dsn := os.Getenv("IDP_BRANT_MIGRATOR_DSN")
	if dsn == "" {
		return errors.New("IDP_BRANT_MIGRATOR_DSN is required: the exit of a tenant is the owner role's work")
	}
	x, err := bootstrap.OpenTenantExit(ctx, dsn, func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) })
	if err != nil {
		return err
	}
	defer x.Disconnect(context.WithoutCancel(ctx))
	return work(x)
}

// show prints the record of an exit as JSON, alone on the standard output: the file that repeats an erasure.
func show(rec *bootstrap.TenantExitRecord, err error) error {
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rec)
}

func contents(m *bootstrap.TenantManifest) string {
	var rows int64
	for _, t := range m.Tables {
		rows += t.Rows
	}
	return fmt.Sprintf("%d rows in %d tables and %d documents", rows, len(m.Tables), m.Documents.Count)
}

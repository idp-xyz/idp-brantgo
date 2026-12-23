// Command oidc-drill rehearses sign-in with a real identity product (WBS S8-03, first part; make oidc-drill). Like
// tests/load it is a black box and imports no internal package: it starts Keycloak from
// deploy/keycloak/brant-realm.json and the built brant-api before a migrated database, signs people in on Keycloak's
// own login page with authorization code and PKCE, and shows case by case what Brant accepts, what it refuses, and how
// long a change at the provider or at brant-admin takes to arrive (cases.go). It writes report.json and summary.md.
//
// It is a rehearsal with Keycloak on one machine, not a proof about a customer's own provider.
//
// The run takes about 16 minutes: a withdrawn key, an outage and a disabled person are waited for with the times of a
// real deployment. -quick leaves those cases out and reports them NOT EXECUTED.
//
// It needs Docker and the Keycloak image on the machine (it never pulls one) and never runs under CI=true: there, and
// without the image, the run is NOT EXECUTED (exit 3), never a pass. Exit 1 is a failed case.
//
//	go run ./tests/oidc-drill -bin bin -dsn "$IDP_BRANT_POSTGRES_DSN" -out bin/oidc-drill/run1
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	exitFailed      = 1
	exitUsage       = 2
	exitNotExecuted = 3
)

type config struct {
	bin, dsn, image, realm, script, out, container string
	port                                           int
	quick                                          bool
}

func main() {
	cfg, err := parseFlags(os.Args[1:])
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "oidc-drill:", err)
		}
		os.Exit(exitUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, cfg))
}

func parseFlags(args []string) (config, error) {
	var c config
	fs := flag.NewFlagSet("oidc-drill", flag.ContinueOnError)
	fs.StringVar(&c.bin, "bin", "bin", "directory of the built brant-api and brant-admin")
	fs.StringVar(&c.dsn, "dsn", os.Getenv("IDP_BRANT_POSTGRES_DSN"), "PostgreSQL DSN of the application role; the drill adds a tenant of its own")
	fs.StringVar(&c.image, "image", "quay.io/keycloak/keycloak:26.8.2", "Keycloak image, already on the machine")
	fs.StringVar(&c.realm, "realm", "deploy/keycloak/brant-realm.json", "realm file to import")
	fs.StringVar(&c.script, "add-company", "deploy/keycloak/add-company.sh", "script that adds a company to the realm")
	fs.StringVar(&c.out, "out", "bin/oidc-drill/"+time.Now().UTC().Format("20060102T150405Z"), "directory of the report and the logs")
	fs.StringVar(&c.container, "container", "brant-oidc-drill-"+strconv.Itoa(os.Getpid()), "name of the Keycloak container, removed at the end")
	fs.IntVar(&c.port, "keycloak-port", 0, "loopback port Keycloak is published on; 0 takes a free one")
	fs.BoolVar(&c.quick, "quick", false, "leave out the cases that wait for minutes")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	var err error
	if c.out, err = filepath.Abs(c.out); err != nil { // Docker mounts absolute paths only
		return c, err
	}
	if fs.NArg() > 0 || c.dsn == "" {
		return c, errors.New("-dsn or IDP_BRANT_POSTGRES_DSN is required, and no other arguments")
	}
	return c, nil
}

// run is the whole drill; it returns the exit status.
func run(ctx context.Context, cfg config) int {
	rep := newReport(map[string]string{"image": cfg.image, "os": runtime.GOOS + "/" + runtime.GOARCH, "commit": commit(ctx)})
	if err := os.MkdirAll(cfg.out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "oidc-drill:", err)
		return exitFailed
	}
	if os.Getenv("CI") == "true" {
		return notRun(cfg, rep, "it needs a running Keycloak and never runs under CI=true")
	}
	if err := imageThere(ctx, cfg.image); err != nil {
		return notRun(cfg, rep, "there is no Keycloak to run: "+err.Error())
	}
	d := &drill{cfg: cfg, rep: rep, seen: &secrets{}, tenant: "drill." + strconv.FormatInt(time.Now().Unix(), 36)}
	err := d.run(ctx)
	if err != nil {
		rep.add(caseResult{ID: "Z", Case: "The drill itself", Expected: "runs to its end", Outcome: failed, Observed: err.Error()})
	}
	rep.finish()
	if err = rep.write(cfg.out); err != nil {
		fmt.Fprintln(os.Stderr, "oidc-drill:", err)
		return exitFailed
	}
	// The report is searched like the logs, after it is written: its own text could have carried a token.
	if found, err := d.seen.find(rep.files(cfg.out)); err != nil || len(found) > 0 {
		fmt.Fprintln(os.Stderr, "oidc-drill: secrets in the report:", strings.Join(found, ", "), err)
		for _, f := range rep.files(cfg.out) {
			_ = os.Remove(f)
		}
		return exitFailed
	}
	fmt.Println(rep.markdown())
	switch rep.Outcome {
	case passed:
		return 0
	case notExecuted:
		return exitNotExecuted
	}
	return exitFailed
}

// notRun reports a run that did not happen.
func notRun(cfg config, rep *report, reason string) int {
	rep.Reason = "NOT EXECUTED: " + reason + "."
	rep.finish()
	fmt.Fprintln(os.Stderr, "oidc-drill:", rep.Reason)
	if err := rep.write(cfg.out); err != nil {
		fmt.Fprintln(os.Stderr, "oidc-drill:", err)
	}
	return exitNotExecuted
}

// commit is the commit the drill was built from, with a mark when the tree held changes.
func commit(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "git", "describe", "--always", "--dirty", "--abbrev=12", "--exclude", "*").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

// drill is one run: Keycloak, Brant and what the cases found.
type drill struct {
	cfg    config
	rep    *report
	seen   *secrets
	tenant string
	k      *keycloak
	b      *brant
}

// webURL is where the workbench would be served. Nobody listens there: the drill reads the code out of the redirect.
const webURL = "http://127.0.0.1:9"

func (d *drill) run(ctx context.Context) (err error) {
	started := time.Now()
	d.k, err = startKeycloak(ctx, d.cfg, d.seen, webURL)
	if d.k != nil {
		log := filepath.Join(d.cfg.out, "keycloak.log")
		defer func() {
			err = errors.Join(err, d.k.remove(log))
			d.nothingSecret(log)
		}()
	}
	if err != nil {
		return err
	}
	d.rep.Environment["keycloak start"] = seconds(time.Since(started)) + " until the realm was served"
	if d.rep.Environment["keycloak"], err = d.k.version(ctx); err != nil {
		return fmt.Errorf("keycloak's version: %w", err)
	}
	d.b = &brant{bin: d.cfg.bin, dsn: d.cfg.dsn, issuer: d.k.issuer(realmName), out: d.cfg.out, hc: &http.Client{Timeout: 40 * time.Second}}
	defer d.b.stop()
	if err = d.b.start(ctx); err != nil {
		return err
	}
	return d.cases(ctx)
}

// nothingSecret is the last case: after everything ended, every log is searched for everything the drill saw.
func (d *drill) nothingSecret(keycloakLog string) {
	d.try("F1", "No token, code, password or name of a person stands in a log", "nothing found in the logs of brant-api, brant-admin and Keycloak", func() (string, string, error) {
		files := []string{keycloakLog}
		if d.b != nil {
			files = append(files, d.b.log, d.b.adminLog())
		}
		found, err := d.seen.find(files)
		if err != nil {
			return "", "", err
		}
		if len(found) > 0 {
			return "", "", errors.New("found: " + strings.Join(found, ", "))
		}
		return fmt.Sprintf("%d secrets looked for in %d logs, none found; the report is searched too before it stays", d.seen.count(), len(files)), "", nil
	})
}

func seconds(d time.Duration) string {
	if d < time.Second {
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + " s"
}

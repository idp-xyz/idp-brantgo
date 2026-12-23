//go:build integration

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

// TestTheOperatorsWayThroughAnExit runs the commands of ops/runbook-tenant-exit.md as they are typed.
func TestTheOperatorsWayThroughAnExit(t *testing.T) {
	pgtest.AppDSN(t)
	tenant, dir := pgtest.UniqueID(t, "tenant."), filepath.Join(t.TempDir(), "export")
	admin := func(line string) (said string, err error) {
		t.Helper()
		out, err := os.Create(filepath.Join(t.TempDir(), "out"))
		if err != nil {
			t.Fatal(err)
		}
		stdout := os.Stdout
		os.Stdout = out
		err = run(strings.Fields(strings.ReplaceAll(line, "TENANT", tenant)))
		os.Stdout = stdout
		if raw, e := os.ReadFile(out.Name()); e == nil {
			said = string(raw)
		}
		_ = out.Close()
		return said, err
	}
	must := func(line string) string {
		t.Helper()
		said, err := admin(line)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		return said
	}
	refused := func(line, want string) {
		t.Helper()
		if said, err := admin(line); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %s %v, want %q", line, said, err, want)
		}
	}
	state := func(said string) string {
		t.Helper()
		var rec bootstrap.TenantExitRecord
		if err := json.Unmarshal([]byte(said), &rec); err != nil {
			t.Fatalf("%v in %s", err, said)
		}
		return rec.State
	}
	refused("tenant close -tenant TENANT -operator zhang.san -reason end", "this database has no tenant "+tenant)
	must("grant -tenant TENANT -company company.A -actor alice -kind human -permissions evd.read -data-scope company")
	must("inbox -tenant TENANT -company company.B")
	refused("tenant status -tenant TENANT", "was never closed")
	refused("tenant close -tenant TENANT -reason end", "-operator must name")
	refused("tenant close -tenant TENANT -operator zhang.san", "-reason must say")
	refused("tenant close -tenant TENANT -operator zhang.san -reason end -days 3", "at least 30 days")
	if got := state(must("tenant close -tenant TENANT -operator zhang.san -reason end")); got != "closed" {
		t.Fatalf("closed is %s", got)
	}
	refused("grant -tenant TENANT -company company.A -actor alice -kind human -permissions evd.read", "is leaving")
	said := must("tenant export -tenant TENANT -out " + dir)
	sum := regexp.MustCompile(`sha256 ([0-9a-f]{64})`).FindStringSubmatch(said)
	if sum == nil || !strings.Contains(said, "in ") {
		t.Fatalf("export said %s", said)
	}
	refused("tenant export -tenant TENANT -out "+dir, "is not empty")
	if said = must("tenant verify-export " + dir); !strings.Contains(said, sum[1]) {
		t.Fatalf("verify-export said %s", said)
	}
	if said = must("tenant verify-export " + dir + " -compare -operator li.si"); !strings.Contains(said, "RECORDED: the erasure can name this export") {
		t.Fatalf("verify-export -compare said %s", said)
	}
	erase := "tenant erase -tenant TENANT -operator wang.wu -manifest-sha256 " + sum[1]
	refused(erase+" -confirm TENANT", "an earlier erasure needs -early-reason")
	if got := state(must(erase + " -early-reason test")); got != "closed" {
		t.Fatalf("without -confirm the tenant is %s", got)
	}
	said = must(erase + " -early-reason test -confirm TENANT")
	if got := state(said); got != "erased" || said != must("tenant status -tenant TENANT") {
		t.Fatalf("erased is %s", said)
	}
	record := filepath.Join(t.TempDir(), "record.json")
	if err := os.WriteFile(record, []byte(said), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("tenant erase -tenant TENANT -operator wang.wu -confirm TENANT -record "+record, "this database holds nothing of "+tenant)
}

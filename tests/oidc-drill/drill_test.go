package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Under CI=true nothing is started: the run is NOT EXECUTED, says so in its report and is no pass.
func TestNeverRunsInCI(t *testing.T) {
	t.Setenv("CI", "true")
	out := t.TempDir()
	cfg, err := parseFlags([]string{"-dsn", "postgres://nobody@127.0.0.1:1/none", "-out", out})
	if err != nil {
		t.Fatal(err)
	}
	if got := run(t.Context(), cfg); got != exitNotExecuted {
		t.Errorf("exit %d", got)
	}
	raw, err := os.ReadFile(filepath.Join(out, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r report
	if err = json.Unmarshal(raw, &r); err != nil || r.Outcome != notExecuted || !strings.HasPrefix(r.Reason, "NOT EXECUTED: ") || len(r.Cases) != 0 {
		t.Errorf("report %s: %v", raw, err)
	}
	if md, err := os.ReadFile(filepath.Join(out, "summary.md")); err != nil || !strings.Contains(string(md), "not the customer's identity provider") {
		t.Errorf("summary %s: %v", md, err)
	}
}

func TestOutcomeOfTheRun(t *testing.T) {
	for want, outcomes := range map[string][]string{
		passed:      {passed, passed},
		failed:      {passed, notExecuted, failed, notExecuted},
		notExecuted: {passed, notExecuted, passed},
	} {
		r := newReport(map[string]string{})
		for _, o := range outcomes {
			r.add(caseResult{ID: "A1", Outcome: o, Observed: "a | b\nc"})
		}
		if r.finish(); r.Outcome != want {
			t.Errorf("%v gives %s, want %s", outcomes, r.Outcome, want)
		}
		if !strings.Contains(r.markdown(), `a \| b c`) {
			t.Error("a cell breaks the table")
		}
	}
	r := newReport(nil)
	if r.finish(); r.Outcome != notExecuted {
		t.Errorf("a run without cases is %s", r.Outcome)
	}
}

// A log that shows a part of a token shows the token.
func TestSecretsAreFoundInParts(t *testing.T) {
	log := filepath.Join(t.TempDir(), "api.log")
	if err := os.WriteFile(log, []byte("reason=expired claims=eyJzdWIiOiIxIn0\nsecond line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &secrets{}
	s.token("access token", "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl")
	s.add("password", "")
	if found, err := s.find([]string{log}); err != nil || !slices.Equal(found, []string{"access token (claims) in api.log"}) {
		t.Errorf("found %q, %v", found, err)
	}
	if s.count() != 3 {
		t.Errorf("%d secrets kept: an empty one stands in every log", s.count())
	}
	if _, err := s.find([]string{log + ".missing"}); err == nil {
		t.Error("a log that cannot be read is searched without an error")
	}
}

func TestLoginForm(t *testing.T) {
	const page = `<html><head><title>登录到 IDP Brant</title></head><body>
		<form id="other" action="/no"></form>
		<form id="kc-form-login" action="http://127.0.0.1:1/realms/brant/login-actions/authenticate?session_code=a&amp;tab_id=b" method="post"></form></body></html>`
	if got, err := loginForm(page); err != nil || got != "http://127.0.0.1:1/realms/brant/login-actions/authenticate?session_code=a&tab_id=b" {
		t.Errorf("action %q, %v", got, err)
	}
	const refusal = `<html><head><title>登录到 IDP Brant</title></head><body><h1 id="kc-page-title"> 很抱歉... </h1></body></html>`
	if _, err := loginForm(refusal); err == nil || !strings.HasSuffix(err.Error(), "登录到 IDP Brant / 很抱歉...") {
		t.Errorf("a page without the form: %v", err)
	}
}

func TestAlteredTokenDiffersInOnePart(t *testing.T) {
	const token = "aaaaaaaa.bbbbbbbb.cccccccc"
	got := strings.Split(altered(token, 2), ".")
	if len(got) != 3 || got[0] != "aaaaaaaa" || got[1] != "bbbbbbbb" || got[2] == "cccccccc" || len(got[2]) != 8 {
		t.Errorf("altered to %q", got)
	}
}

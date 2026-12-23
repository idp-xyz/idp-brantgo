package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// sources joins the files the patterns name, from the root of the repository.
func sources(t *testing.T, patterns ...string) string {
	t.Helper()
	var b strings.Builder
	for _, p := range patterns {
		names, err := filepath.Glob(filepath.Join("..", "..", p))
		if err != nil || len(names) == 0 {
			t.Fatalf("%s: %d files, %v", p, len(names), err)
		}
		for _, name := range names {
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(raw)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// found returns what the first group of pattern matched in text, once each, sorted.
func found(pattern, text string) []string {
	set := map[string]bool{}
	for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
		set[m[1]] = true
	}
	return slices.Sorted(maps.Keys(set))
}

// The deployment names flags, settings and metrics that the processes and scripts define: a name that is
// changed at one place only would stop an installation or silence an alert.
func TestTheDeploymentFitsTheProcesses(t *testing.T) {
	compose := sources(t, "deploy/compose/compose.yaml")

	commands := regexp.MustCompile(`(?s)command:(?:\s+>?-)?\s*\[?(brant-[a-z]+)(.*?)\n(?:    [a-z]|\n)`).FindAllStringSubmatch(compose, -1)
	if len(commands) != 6 {
		t.Fatalf("%d commands of Brant's processes, want migrate, api, relay, mail, agent and tasks", len(commands))
	}
	announced := []string{"tasks", "task-scope"} // of the optional profile tasks, which site.env.example says needs a later release
	for _, c := range commands {
		flags := found(`[\s,]-([a-z][a-z-]*[a-z])\b`, c[2])
		defined := found(`"([a-z][a-z-]*[a-z])"`, sources(t, "cmd/"+c[1]+"/*.go"))
		if len(flags) == 0 {
			t.Errorf("%s: no flag found", c[1])
		}
		for _, f := range flags {
			if !slices.Contains(defined, f) && !slices.Contains(announced, f) {
				t.Errorf("%s has no flag -%s", c[1], f)
			}
		}
	}

	used := found(`\$\{((?:BRANT|COMPOSE)_[A-Z0-9_]+)`, compose)
	explained := found(`(?m)^([A-Z][A-Z0-9_]*)=`, sources(t, "deploy/compose/site.env.example"))
	given := []string{"BRANT_SITE", "BRANT_VERSION"} // by site.sh and the package's VERSION
	for _, name := range used {
		if !slices.Contains(explained, name) && !slices.Contains(given, name) {
			t.Errorf("site.env.example does not explain %s", name)
		}
	}
	for _, name := range explained {
		if !slices.Contains(used, name) && name != "COMPOSE_PROFILES" { // Compose reads that one itself
			t.Errorf("nothing reads %s of site.env.example", name)
		}
	}

	exposed := found(`\b(brant_[a-z0-9_]+)\b`, sources(t, "internal/foundation/messaging/metrics.go", "internal/transport/httpapi/metrics.go",
		"internal/bootstrap/metrics.go", "deploy/backup/agent.sh"))
	for _, name := range found(`\b(brant_[a-z0-9_]+?)(?:_bucket|_count|_sum)?\b`, sources(t, "deploy/monitoring/rules/*.yml")) {
		if !slices.Contains(exposed, name) {
			t.Errorf("the rules use %s, which nothing exposes", name)
		}
	}
}

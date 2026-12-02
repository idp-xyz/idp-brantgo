package application

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
)

// The history of a configuration is its audit trail with the revision each command touched, which
// the trail does not name and the order of the commands gives: a save starts the next revision
// unless a draft is waiting; a publication makes the draft the active revision; a retirement ends
// the active one; a discard ends the draft. When that order does not arrive at the configuration's
// revisions as they are, no entry names a revision.
func TestHistoryNamesTheRevisionEachCommandTouched(t *testing.T) {
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	trail := func(commands ...string) []postgres.HistoryRow {
		var rows []postgres.HistoryRow
		for i, c := range commands {
			actor := "editor"
			if c != api.CommandSaveDraft {
				actor = "reviewer"
			}
			rows = append(rows, postgres.HistoryRow{Command: c, ActorKind: "human", ActorID: actor, Reason: "", At: at.Add(time.Duration(i) * time.Minute), Epoch: 5})
		}
		return rows
	}
	rev := func(n int64) *config.Revision {
		if n == 0 {
			return nil
		}
		return &config.Revision{Number: n}
	}
	const save, publish, retire, discard = api.CommandSaveDraft, api.CommandPublish, api.CommandRetire, api.CommandDiscardDraft
	for name, c := range map[string]struct {
		commands              []string
		last, working, active int64
		want                  string
	}{
		"a draft saved three times":             {[]string{save, save, save}, 1, 1, 0, "1 1 1"},
		"published":                             {[]string{save, publish}, 1, 0, 1, "1 1"},
		"a second revision supersedes":          {[]string{save, publish, save, save, publish}, 2, 0, 2, "1 1 2 2 2"},
		"retired":                               {[]string{save, publish, save, publish, retire}, 2, 0, 0, "1 1 2 2 2"},
		"a draft discarded beside an active":    {[]string{save, publish, save, discard}, 2, 0, 1, "1 1 2 2"},
		"discarded, drafted again, published":   {[]string{save, discard, save, publish, retire, save}, 3, 3, 0, "1 1 2 2 2 3"},
		"a draft beside the active one":         {[]string{save, publish, save}, 2, 2, 1, "1 1 2"},
		"rows the commands did not write":       {[]string{save, publish}, 3, 0, 3, "0 0"},
		"a trail that misses the first command": {[]string{publish, retire}, 1, 0, 0, "0 0"},
		"no trail":                              {nil, 1, 0, 1, ""},
	} {
		root := &config.Root{LastRevision: c.last, Working: rev(c.working), Active: rev(c.active)}
		var got []string
		events := history(trail(c.commands...), root)
		for i, e := range events {
			got = append(got, fmt.Sprint(e.Revision))
			if e.Command != c.commands[i] || e.Actor.Kind != "human" || e.AuthorityEpoch != 5 || !e.At.Equal(at.Add(time.Duration(i)*time.Minute)) {
				t.Errorf("%s: entry %d is %+v", name, i, e)
			}
		}
		if want := c.want; len(events) != len(c.commands) || !slices.Equal(got, fieldsOf(want)) {
			t.Errorf("%s: revisions %v, want %s", name, got, want)
		}
	}
}

func fieldsOf(s string) []string {
	var out []string
	for _, f := range []byte(s) {
		if f != ' ' {
			out = append(out, string(f))
		}
	}
	return out
}

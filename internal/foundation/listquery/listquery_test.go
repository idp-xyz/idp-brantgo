package listquery

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func TestWhereCarriesOnlyWhatApplies(t *testing.T) {
	var w Where
	w.Scope("p", kernel.Scope{Tenant: "t", Company: "c"})
	w.Sees(Sight{DataScope: "company", ActorID: "u"}, "p.owner", "p.team")
	w.After(Sight{}, "p.at", "p.id")
	if got := w.SQL(); got != "p.tenant_id = $1 AND p.company_id = $2" || len(w.Args) != 2 {
		t.Fatalf("%s %v", got, w.Args)
	}
}

func TestSeesFollowsTheDataScope(t *testing.T) {
	for _, c := range []struct {
		sight Sight
		want  string
		args  int
	}{
		{Sight{DataScope: "own", ActorID: "u", Team: "east"}, "o = $1", 1},
		{Sight{DataScope: "team", ActorID: "u", Team: "east"}, "(o = $1 OR t = $2)", 2},
		// A team scope without a team sees its own rows only.
		{Sight{DataScope: "team", ActorID: "u"}, "o = $1", 1},
		// An unknown scope is the narrowest.
		{Sight{DataScope: "", ActorID: "u"}, "o = $1", 1},
	} {
		var w Where
		w.Sees(c.sight, "o", "t")
		if w.SQL() != c.want || len(w.Args) != c.args {
			t.Errorf("%+v: %s %v", c.sight, w.SQL(), w.Args)
		}
	}
}

func TestAfterAndContains(t *testing.T) {
	var w Where
	at := time.Unix(10, 0)
	w.After(Sight{After: &kernel.ListCursor{At: at, ID: "x"}}, "at", "id")
	w.Contains(`50%_off\`, "name", "id")
	if got := w.SQL(); got != `(at, id) < ($1::timestamptz, $2) AND (name ILIKE $3 ESCAPE '\' OR id ILIKE $3 ESCAPE '\')` {
		t.Fatal(got)
	}
	if w.Args[2] != `%50\%\_off\\%` {
		t.Fatalf("pattern %q", w.Args[2])
	}
}

func TestSeesClauseIsWhatSeesAdds(t *testing.T) {
	var w Where
	w.Add("x = " + w.Arg(1))
	if c := w.SeesClause(Sight{DataScope: "company", ActorID: "u"}, "c.o", "c.t"); c != "" || len(w.Args) != 1 {
		t.Fatalf("company scope: %q %v", c, w.Args)
	}
	if c := w.SeesClause(Sight{DataScope: "team", ActorID: "u", Team: "east"}, "c.o", "c.t"); c != "(c.o = $2 OR c.t = $3)" || w.SQL() != "x = $1" {
		t.Fatalf("team scope: %q, where %q", c, w.SQL())
	}
	if c := w.SeesClause(Sight{DataScope: "own", ActorID: "u"}, "c.o", "c.t"); c != "c.o = $4" || len(w.Args) != 4 {
		t.Fatalf("own scope: %q %v", c, w.Args)
	}
}

func TestFiltersThatAreNotSetAreNotInTheStatement(t *testing.T) {
	var w Where
	w.Is("status", "")
	w.During("at", "", "")
	w.Contains("", "id")
	if w.SQL() != "" || len(w.Args) != 0 {
		t.Fatalf("%s %v", w.SQL(), w.Args)
	}
	w.Is("status", "open")
	w.During("at", "2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z")
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if got := w.SQL(); got != "status = $1 AND at >= $2 AND at < $3" || len(w.Args) != 3 || w.Args[0] != "open" || w.Args[1] != from || w.Args[2] != from.AddDate(0, 0, 1) {
		t.Fatalf("%s %v", got, w.Args)
	}
	w = Where{}
	if w.During("at", "2026-12-02T00:00:00Z", "2026-12-01T00:00:00Z"); w.SQL() != "false" {
		t.Fatalf("a period that ends before it begins: %s", w.SQL())
	}
}

package version

import (
	"runtime"
	"strings"
	"testing"
)

// -version alone is answered, in both spellings; any other command line is the process's own.
func TestAskedAnswersVersionAlone(t *testing.T) {
	for _, args := range [][]string{{"-version"}, {"--version"}} {
		var out strings.Builder
		if !Asked(&out, "brant-api", args) {
			t.Fatalf("%v is not answered", args)
		}
		lines := strings.Split(out.String(), "\n")
		if lines[0] != "brant-api devel" || !strings.HasPrefix(lines[1], "commit ") || lines[2] != runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH {
			t.Fatalf("%q", out.String())
		}
	}
	for _, args := range [][]string{nil, {"-listen", "x"}, {"-version", "-listen"}, {"version"}} {
		var out strings.Builder
		if Asked(&out, "brant-api", args) || out.Len() != 0 {
			t.Fatalf("%v answered %q", args, out.String())
		}
	}
}

// What the release tool sets is stated as it is.
func TestReadStatesTheRelease(t *testing.T) {
	defer func(r, c, at string) { release, commit, commitTime = r, c, at }(release, commit, commitTime)
	release, commit, commitTime = "1.2.3", "0123456789abcdef0123456789abcdef01234567", "2026-12-22T19:00:00Z"
	if b := Read(); b != (Build{Release: "1.2.3", Commit: commit, CommitTime: commitTime, Go: runtime.Version()}) {
		t.Fatalf("%+v", b)
	}
}

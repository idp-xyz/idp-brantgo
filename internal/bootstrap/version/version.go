// Package version says which build of Brant a process is: what -version prints and what the metric
// brant_build_info states. It is apart from package bootstrap because brant-migrate composes no context
// and does not link them for a version.
package version

import (
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
)

// The release tool (tools/release) sets these with -ldflags -X. A binary built any other way is a
// "devel" one, of the commit the Go command recorded, if it recorded one.
var (
	release    = "devel"
	commit     string
	commitTime string
)

// Build is what is known of the running binary.
type Build struct {
	Release    string // the version of the release package, or "devel"
	Commit     string // the commit it was built from; "unknown" outside a repository
	CommitTime string // that commit's time, RFC 3339; empty when the commit is unknown
	Go         string // the Go version it was built with
}

// Read returns the running binary's build.
func Read() Build {
	b := Build{Release: release, Commit: commit, CommitTime: commitTime, Go: runtime.Version()}
	if b.Commit != "" {
		return b
	}
	b.Commit = "unknown"
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return b
	}
	modified := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			b.Commit = s.Value
		case "vcs.time":
			b.CommitTime = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if modified {
		b.Commit += " with uncommitted changes"
	}
	return b
}

// Asked prints the build of the process name on w and reports true when args, the process's arguments,
// are -version. Every Brant process calls it first.
func Asked(w io.Writer, name string, args []string) bool {
	if len(args) != 1 || (args[0] != "-version" && args[0] != "--version") {
		return false
	}
	b := Read()
	_, _ = fmt.Fprintf(w, "%s %s\ncommit %s %s\n%s %s/%s\n", name, b.Release, b.Commit, b.CommitTime, b.Go, runtime.GOOS, runtime.GOARCH)
	return true
}

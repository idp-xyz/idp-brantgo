package main

import (
	"strings"
	"testing"
)

// Every line here is a mistake in the arguments. None of them reaches a database: without IDP_BRANT_MIGRATOR_DSN a line
// that got that far would say so.
func TestTenantRefusesWhatItWouldNotRead(t *testing.T) {
	t.Setenv("IDP_BRANT_MIGRATOR_DSN", "")
	for _, c := range []struct{ line, want string }{
		{"", "usage: brant-admin tenant"},
		{"delete -tenant t", "usage: brant-admin tenant"},
		{"erase t -confirm t", `"t" is not a flag, nothing was done`},
		{"erase -tenant t -manifest-sha256 abc now -confirm t", `"now" is not a flag, nothing was done`},
		{"erase -tenant t -force", "flag provided but not defined: -force"},
		{"erase -tenant t -record /does/not/exist -confirm t", "no such file"},
		{"close -tenant t -days soon", "invalid value"},
		{"export -tenant t DIR", `"DIR" is not a flag, nothing was done`},
		{"verify-export", "usage: brant-admin tenant verify-export DIR"},
		{"verify-export DIR OTHER", "usage: brant-admin tenant verify-export DIR"},
		{"verify-export DIR -compare OTHER", "usage: brant-admin tenant verify-export DIR"},
		{"verify-export /does/not/exist", "no such file"},
		{"verify-export -compare /does/not/exist", "IDP_BRANT_MIGRATOR_DSN is required"},
		{"erase -tenant t -confirm t", "IDP_BRANT_MIGRATOR_DSN is required"},
	} {
		if err := run(append([]string{"tenant"}, strings.Fields(c.line)...)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("tenant %s: %v, want %q", c.line, err, c.want)
		}
	}
}

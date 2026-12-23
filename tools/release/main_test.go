package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

// The archive depends on the files alone: their names in order, two modes, one time and no user.
func TestEqualFilesAreEqualBytes(t *testing.T) {
	at := time.Date(2026, 12, 22, 22, 45, 25, 0, time.UTC)
	packed := func(names ...string) []byte {
		files := map[string]file{}
		for _, name := range names {
			files[name] = file{data: []byte("of " + name), executable: strings.HasPrefix(name, "bin/")}
		}
		var b bytes.Buffer
		if err := pack(&b, "brant", files, at); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	one := packed("ops/a.md", "bin/x", "VERSION")
	if !bytes.Equal(one, packed("VERSION", "bin/x", "ops/a.md")) {
		t.Fatal("the same files gave other bytes")
	}
	zipped, err := gzip.NewReader(bytes.NewReader(one))
	if err != nil || !zipped.ModTime.IsZero() || zipped.Name != "" {
		t.Fatalf("gzip header %+v, %v", zipped, err)
	}
	var got []string
	for r := tar.NewReader(zipped); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !h.ModTime.Equal(at) || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Fatalf("%+v", h)
		}
		got = append(got, h.Name+" "+h.FileInfo().Mode().String())
	}
	if want := []string{"brant/VERSION -rw-r--r--", "brant/bin/x -rwxr-xr-x", "brant/ops/a.md -rw-r--r--"}; !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
}

func TestDifferencesNamesEveryFileThatIsNotTheSame(t *testing.T) {
	a := map[string]file{"same": {data: []byte("1")}, "bytes": {data: []byte("1")}, "mode": {data: []byte("1")}, "only-a": {}}
	b := map[string]file{"same": {data: []byte("1")}, "bytes": {data: []byte("2")}, "mode": {data: []byte("1"), executable: true}, "only-b": {}}
	if got := differences(a, b); !slices.Equal(got, []string{"bytes", "mode", "only-a", "only-b"}) {
		t.Fatal(got)
	}
	if got := differences(a, a); len(got) != 0 {
		t.Fatal(got)
	}
}

// The browser hashes the text between the tags exactly as it is; scripts with a source need no hash. The
// expected value is the one of the Content Security Policy specification's example (section 8.3).
func TestInlineScriptsAreHashedAsTheBrowserDoes(t *testing.T) {
	page := `<head><script>alert('Hello, world.');</script><script type="module" crossorigin src="/assets/index.js"></script></head>`
	if got := inlineScripts([]byte(page)); !slices.Equal(got, []string{"'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng='"}) {
		t.Fatal(got)
	}
	if got := inlineScripts([]byte("<p>none</p>")); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestLicencesAreKnownByTheirSentences(t *testing.T) {
	for text, want := range map[string][]string{
		"\n   Apache License\n   Version 2.0, January 2004\n": {"Apache-2.0"},
		"Apache License Version 2.0, January 2004 ... Neither the name of Google nor the names of its\n// contributors may be used to endorse or promote products derived from": {"Apache-2.0", "BSD-3-Clause"},
		"Redistributions in binary form must reproduce the above\ncopyright notice ... may be used to endorse or promote products derived from":                                 {"BSD-3-Clause"},
		"Redistributions in binary form must reproduce the above copyright notice, this list":                                                                                   {"BSD-2-Clause"},
		"GNU GENERAL PUBLIC LICENSE Version 3": nil,
	} {
		if got := spdx(text); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestVersionsAPackageMayHave(t *testing.T) {
	for _, v := range []string{"1.0.0", "0.9.12", "1.0.0-rc.1"} {
		if !semver.MatchString(v) {
			t.Error(v)
		}
	}
	for _, v := range []string{"", "1.0", "v1.0.0", "01.0.0", "1.0.0-", "1.0.0+build", "1.0.0 ", "1.0.0/../x"} {
		if semver.MatchString(v) {
			t.Errorf("%q", v)
		}
	}
}

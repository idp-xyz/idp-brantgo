// release builds the release package of the commit the working tree is at: everything an installation
// needs and nothing else, in one archive that anybody can build again byte for byte.
//
//	make release VERSION=1.0.0 [WEB=../idp-brant-web/dist]
//
// dist/idp-brant-<version>-linux-amd64.tar.gz holds, under one directory of that name:
//
//	VERSION      version, commit, commit time, Go, number of migrations, SHA-256 of the contract (and of web/)
//	SHA256SUMS   of every other file; sha256sum -c SHA256SUMS checks an unpacked package
//	sbom.cdx.json, licenses/   the Go modules built in, with their versions and licences
//	bin/         the processes and brant-admin, static, for linux/amd64; brant-cli only makes synthetic data
//	contracts/, deploy/, migrations/, ops/   as they are in the repository, and README.md, whose paragraphs
//	             "Upgrading ..." say what a migration asks for besides being applied
//	web/, web.csp   the workbench's built files and the hashes of its page's inline scripts, when -web names them
//
// The same commit gives the same bytes: the package is built from a clone of the commit, by the Go that
// go.mod names, with nothing of the machine in it (paths, times, user), and then a second time from
// another clone in another directory with an empty build cache; the tool fails unless both are equal. What
// is not Brant's own is as reproducible as its source: web/ is taken as it is given.
//
// A working tree with changes is refused, and so is a module of somebody else whose licence is missing or
// not known here. The web's own modules (npm) are not in the list: web/ is what its build made.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

const versionPackage = "go.idp.xyz/idp-brant/internal/bootstrap/version"

// packaged are the directories of the repository a package holds as they are.
var packaged = []string{"contracts", "deploy", "migrations", "ops"}

// semver is a version of Semantic Versioning 2.0.0 without build metadata, which an image tag cannot hold.
var semver = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

func main() {
	version := flag.String("version", "", "version of the package, such as 1.0.0 or 1.0.0-rc.1")
	web := flag.String("web", "", "directory with the workbench's built files (its dist/); empty packs none")
	out := flag.String("out", "dist", "directory the package is written to")
	flag.Parse()
	if err := run(*version, *web, *out); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(version, web, out string) error {
	if !semver.MatchString(version) {
		return fmt.Errorf("version %q is not one such as 1.0.0 or 1.0.0-rc.1", version)
	}
	if changes, err := command("", nil, "git", "status", "--porcelain"); err != nil {
		return err
	} else if changes != "" {
		return fmt.Errorf("the working tree has changes a package would not hold; commit or remove them:\n%s", changes)
	}
	commit, err := command("", nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	stamp, err := command("", nil, "git", "show", "-s", "--format=%ct", "HEAD")
	if err != nil {
		return err
	}
	var seconds int64
	if _, err = fmt.Sscan(stamp, &seconds); err != nil {
		return err
	}
	b := build{version: version, commit: commit, time: time.Unix(seconds, 0).UTC(), web: web}
	if web != "" {
		if b.web, err = filepath.Abs(web); err != nil {
			return err
		}
	}
	work, err := os.MkdirTemp("", "idp-brant-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	first, err := b.files(filepath.Join(work, "a"), "")
	if err != nil {
		return err
	}
	// Another path, another length of it, and nothing compiled before.
	second, err := b.files(filepath.Join(work, "the-second-time"), filepath.Join(work, "empty-cache"))
	if err != nil {
		return err
	}
	if differing := differences(first, second); len(differing) > 0 {
		return fmt.Errorf("the second build of the same commit differs in %s", strings.Join(differing, ", "))
	}
	name := "idp-brant-" + version + "-linux-amd64"
	var archive bytes.Buffer
	if err = pack(&archive, name, first, b.time); err != nil {
		return err
	}
	if err = os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	target := filepath.Join(out, name+".tar.gz")
	sum := hash(archive.Bytes())
	if err = os.WriteFile(target, archive.Bytes(), 0o644); err != nil {
		return err
	}
	if err = os.WriteFile(target+".sha256", []byte(sum+"  "+filepath.Base(target)+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Printf("%sbuilt twice with equal bytes: %s, %d files, %.1f MiB\nsha256:%s\n", first["VERSION"].data, target, len(first), float64(archive.Len())/(1<<20), sum)
	for name := range first {
		if strings.HasSuffix(name, "/"+unstated) {
			fmt.Println("see", name)
		}
	}
	return nil
}

// file is one file of the package.
type file struct {
	data       []byte
	executable bool
}

type build struct {
	version, commit, web string
	time                 time.Time
}

// files builds the package's files from a clone of the commit in dir, with cache as the build cache
// (empty: the user's).
func (b build) files(dir, cache string) (map[string]file, error) {
	source := filepath.Join(dir, "source")
	if _, err := command("", nil, "git", "clone", "--quiet", "--shared", "--no-checkout", ".", source); err != nil {
		return nil, err
	}
	if _, err := command(source, nil, "git", append([]string{"checkout", "--quiet", b.commit, "--", "cmd", "internal", "go.mod", "go.sum", "README.md"}, packaged...)...); err != nil {
		return nil, err
	}
	goMod, err := os.ReadFile(filepath.Join(source, "go.mod"))
	if err != nil {
		return nil, err
	}
	toolchain := regexp.MustCompile(`(?m)^toolchain (\S+)$`).FindSubmatch(goMod)
	if toolchain == nil || string(toolchain[1]) != runtime.Version() {
		return nil, fmt.Errorf("go.mod does not name %s as its toolchain; make release runs the one it names", runtime.Version())
	}
	// Only what is said here decides the build, not the user's Go settings.
	env := []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64", "GOAMD64=v1", "GOFLAGS=", "GOWORK=off", "GOEXPERIMENT=", "GOTOOLCHAIN=" + runtime.Version()}
	if cache != "" {
		env = append(env, "GOCACHE="+cache)
	}
	set := func(name, value string) string { return " -X " + versionPackage + "." + name + "=" + value }
	bin := filepath.Join(dir, "bin")
	if _, err = command(source, env, "go", "build", "-trimpath", "-buildvcs=false",
		"-ldflags=-s -w"+set("release", b.version)+set("commit", b.commit)+set("commitTime", b.time.Format(time.RFC3339)), "-o", bin+"/",
		"./cmd/brant-admin", "./cmd/brant-api", "./cmd/brant-migrate", "./cmd/brant-worker"); err != nil {
		return nil, err
	}
	files := map[string]file{}
	add := func(name, path string, executable bool) error {
		data, err := os.ReadFile(path)
		files[name] = file{data, executable}
		return err
	}
	if err = add("README.md", filepath.Join(source, "README.md"), false); err != nil {
		return nil, err
	}
	for _, d := range packaged {
		if err = tree(filepath.Join(source, d), func(rel, path string, executable bool) error { return add(d+"/"+rel, path, executable) }); err != nil {
			return nil, err
		}
	}
	modules := map[string]*module{}
	if err = tree(bin, func(rel, path string, _ bool) error {
		if err := b.answersItsVersion(path, rel); err != nil {
			return err
		}
		info, err := buildinfo.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range info.Deps {
			modules[m.Path] = &module{Path: m.Path, Version: m.Version, Sum: m.Sum}
		}
		return add("bin/"+rel, path, true)
	}); err != nil {
		return nil, err
	}
	if err = licences(source, env, modules, files); err != nil {
		return nil, err
	}
	if files["sbom.cdx.json"], err = b.sbom(modules); err != nil {
		return nil, err
	}
	plan, err := command(source, nil, filepath.Join(bin, "brant-migrate"))
	if err != nil {
		return nil, err
	}
	about := fmt.Sprintf("BRANT_VERSION=%s\nBRANT_COMMIT=%s\nBRANT_COMMIT_TIME=%s\nBRANT_GO=%s\nBRANT_MIGRATIONS=%d\nBRANT_CONTRACT_SHA256=%s\n",
		b.version, b.commit, b.time.Format(time.RFC3339), runtime.Version(), strings.Count("\n"+plan, "\nPLAN "), hash(files["contracts/openapi/brant-api.openapi.json"].data))
	if b.web != "" {
		sum, err := workbench(b.web, files)
		if err != nil {
			return nil, err
		}
		about += "BRANT_WEB_SHA256=" + sum + "\n"
	}
	files["VERSION"] = file{data: []byte(about)}
	files["SHA256SUMS"] = file{data: sums(files)}
	return files, nil
}

// answersItsVersion runs a built process with -version.
func (b build) answersItsVersion(path, name string) error {
	got, err := command("", nil, path, "-version")
	want := fmt.Sprintf("%s %s\ncommit %s %s\n%s linux/amd64", name, b.version, b.commit, b.time.Format(time.RFC3339), runtime.Version())
	if err == nil && got != want {
		err = fmt.Errorf("%s -version answers %q, want %q", name, got, want)
	}
	return err
}

// module is a Go module built into a process.
type module struct {
	Path, Version, Sum string
	licences           []string // SPDX identifiers
}

var licenceFile = regexp.MustCompile(`(?i)^(licen[sc]e|copying|notice|patents)([.-].*)?$`)

// licences puts the licence files that cover the packages built in into files under licenses/: those of each
// package's directory and of every directory above it up to its module's, and Go's own.
func licences(source string, env []string, modules map[string]*module, files map[string]file) error {
	listed, err := command(source, env, "go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Dir}}\t{{$.Dir}}{{end}}{{end}}", "./cmd/...")
	if err != nil {
		return err
	}
	goroot, err := command(source, env, "go", "env", "GOROOT")
	if err != nil {
		return err
	}
	modules["std"] = &module{Path: "std", Version: strings.TrimPrefix(runtime.Version(), "go")}
	for line := range strings.Lines(listed + "\nstd\t" + goroot + "\t" + goroot) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		of := strings.Split(line, "\t")
		m, root, dir := modules[of[0]], of[1], of[2]
		if m == nil {
			return fmt.Errorf("module %s is linked in and no process says so", of[0])
		}
		for ; strings.HasPrefix(dir, root); dir = filepath.Dir(dir) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if e.IsDir() || !licenceFile.MatchString(e.Name()) {
					continue
				}
				data, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(root, filepath.Join(dir, e.Name()))
				if err != nil {
					return err
				}
				name := "licenses/" + m.Path + "@" + m.Version + "/" + filepath.ToSlash(rel)
				if _, seen := files[name]; seen {
					continue
				}
				files[name] = file{data: data}
				for _, id := range spdx(string(data)) {
					if !slices.Contains(m.licences, id) {
						m.licences = append(m.licences, id)
					}
				}
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(modules)) {
		m := modules[path]
		if len(m.licences) > 0 {
			continue
		}
		if !strings.HasPrefix(m.Path, "go.idp.xyz/") {
			return fmt.Errorf("module %s %s has no licence this tool knows (function spdx); read what it says before it is delivered", m.Path, m.Version)
		}
		files["licenses/"+m.Path+"@"+m.Version+"/"+unstated] = file{data: []byte("This module of Brant's owner states no licence.\n")}
	}
	return nil
}

// unstated is the file a package holds in place of the licence of a module of Brant's owner that has none.
const unstated = "NO-LICENCE-STATED"

// spdx names the licences a text holds, by sentences only they have; none for a text it does not know.
func spdx(text string) []string {
	text = strings.Join(strings.Fields(text), " ")
	var ids []string
	for _, l := range []struct{ id, sentence string }{
		{"Apache-2.0", "Apache License Version 2.0, January 2004"},
		{"BSL-1.0", "Boost Software License - Version 1.0"},
		{"BSD-3-Clause", "may be used to endorse or promote products derived from"},
		{"BSD-2-Clause", "Redistributions in binary form must reproduce the above copyright notice"},
		{"MIT", "The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software"},
	} {
		if strings.Contains(text, l.sentence) && (l.id != "BSD-2-Clause" || !slices.Contains(ids, "BSD-3-Clause")) {
			ids = append(ids, l.id)
		}
	}
	return ids
}

type component struct {
	Type       string        `json:"type"`
	Ref        string        `json:"bom-ref"`
	Name       string        `json:"name"`
	Version    string        `json:"version"`
	Licenses   []licenceItem `json:"licenses,omitempty"`
	PURL       string        `json:"purl,omitempty"`
	Properties []property    `json:"properties,omitempty"`
}

type licenceItem struct {
	License struct {
		ID string `json:"id"`
	} `json:"license"`
}

type property struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// sbom is the list of the Go modules built in, a CycloneDX 1.6 document. It has no serial number, which
// would differ from build to build.
func (b build) sbom(modules map[string]*module) (file, error) {
	components := []component{}
	for _, path := range slices.Sorted(maps.Keys(modules)) {
		m := modules[path]
		purl := "pkg:golang/" + m.Path + "@" + m.Version
		c := component{Type: "library", Ref: purl, Name: m.Path, Version: m.Version, PURL: purl}
		for _, id := range m.licences {
			var l licenceItem
			l.License.ID = id
			c.Licenses = append(c.Licenses, l)
		}
		if m.Sum != "" {
			c.Properties = []property{{Name: "go.sum", Value: m.Sum}}
		}
		components = append(components, c)
	}
	doc := map[string]any{"bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1, "components": components,
		"metadata": map[string]any{"timestamp": b.time.Format(time.RFC3339),
			"component": component{Type: "application", Ref: "idp-brant", Name: "idp-brant", Version: b.version}}}
	data, err := json.MarshalIndent(doc, "", "  ")
	return file{data: append(data, '\n')}, err
}

// workbench puts the built files of the web workbench under web/ and the Content-Security-Policy sources
// of its page's inline scripts into web.csp. It returns the SHA-256 of the sums of its files.
func workbench(dir string, files map[string]file) (string, error) {
	page, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		return "", fmt.Errorf("-web is the directory of the workbench's built files: %w", err)
	}
	of := map[string]file{}
	if err = tree(dir, func(rel, path string, _ bool) error {
		data, err := os.ReadFile(path)
		of["web/"+rel] = file{data: data}
		return err
	}); err != nil {
		return "", err
	}
	maps.Copy(files, of)
	files["web.csp"] = file{data: []byte(strings.Join(inlineScripts(page), " ") + "\n")}
	return hash(sums(of)), nil
}

var script = regexp.MustCompile(`(?is)<script([^>]*)>(.*?)</script>`)

// inlineScripts returns the source expression 'sha256-...' of every script a page holds in itself.
func inlineScripts(page []byte) []string {
	var out []string
	for _, m := range script.FindAllSubmatch(page, -1) {
		if !regexp.MustCompile(`(?i)\ssrc\s*=`).Match(m[1]) {
			sum := sha256.Sum256(m[2])
			out = append(out, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
		}
	}
	return out
}

// tree calls visit for every regular file under dir, with its slash-separated path in dir.
func tree(dir string, visit func(rel, path string, executable bool) error) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		return visit(filepath.ToSlash(rel), path, info.Mode()&0o100 != 0)
	})
}

// sums lists the files as sha256sum does.
func sums(files map[string]file) []byte {
	var b bytes.Buffer
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(&b, "%s  %s\n", hash(files[name].data), name)
	}
	return b.Bytes()
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func differences(a, b map[string]file) []string {
	names := maps.Clone(a)
	maps.Copy(names, b)
	return slices.DeleteFunc(slices.Sorted(maps.Keys(names)), func(name string) bool {
		x, inA := a[name]
		y, inB := b[name]
		return inA && inB && x.executable == y.executable && bytes.Equal(x.data, y.data)
	})
}

// pack writes the files as a gzipped tar under root: in the order of their names, all of one time and of
// no user, so that equal files are equal bytes.
func pack(w io.Writer, root string, files map[string]file, at time.Time) error {
	zipped, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(zipped)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f := files[name]
		mode := int64(0o644)
		if f.executable {
			mode = 0o755
		}
		if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: root + "/" + name, Size: int64(len(f.data)), Mode: mode, ModTime: at}); err != nil {
			return err
		}
		if _, err := archive.Write(f.data); err != nil {
			return err
		}
	}
	return errors.Join(archive.Close(), zipped.Close())
}

// command runs name in dir with env added to the environment and returns its output without the last newline.
func command(dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, stderr.Bytes())
	}
	return strings.TrimRight(string(out), "\n"), nil
}

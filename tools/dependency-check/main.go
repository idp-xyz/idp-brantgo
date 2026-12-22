// dependency-check enforces the package rules of the IDP Brant repository structure baseline:
//
//   - the executable Context Map and the layer rules D1–D6, with the api leaf rule (AC2, AC3);
//   - root tests/ importing no internal package (AC6), which the compiler does not stop inside one
//     module;
//   - CODEOWNERS covering every bounded context and the kernel (AC7);
//   - no Go code inside the master archive under docs/ (AC10);
//   - test-support packages (pgtest, mailtest) imported from test files only;
//   - restricted packages (the AI layer's approval-grant proof, foundation/aigrant) imported outside
//     test files only by the packages named for them;
//   - confined external modules (the platform library, go.idp.xyz/idp-platform-go) imported by the
//     one package named for each, test files included;
//   - tools that run before or around the test suite (tools/testshard) importing the standard
//     library only.
//
// D7 (the <bc>api import alias) is a "should" rule and only produces warnings.
//
// The cross-context allowlist is generated from the Context Map's relationships with -generate and
// lists only contexts that exist under internal/contexts. A relationship whose upstream is one of
// the Context Map's platform providers (S5R-D34: REF, reference data under internal/reference) gives
// its downstream context the line "<bc> ref", which lets it import internal/reference/api; a context
// without such a line may not (rule D1).
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

func main() {
	allowPath := flag.String("allowlist", "tools/dependency-check/allowlist.txt", "generated cross-context import allowlist")
	ownersPath := flag.String("codeowners", ".github/CODEOWNERS", "CODEOWNERS file that must cover every context and the kernel")
	contextMap := flag.String("generate", "", "write the allowlist from this Context Map JSON instead of checking")
	flag.Parse()
	var err error
	if *contextMap != "" {
		err = runGenerate(*contextMap, *allowPath)
	} else {
		err = runCheck(*allowPath, *ownersPath)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dependency-check:", err)
		os.Exit(1)
	}
}

// listedPackage is the part of `go list -json` output the rules need.
type listedPackage struct {
	ImportPath   string
	Dir          string
	GoFiles      []string
	TestGoFiles  []string
	XTestGoFiles []string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

type finding struct {
	rule, pkg, detail string
}

func (f finding) String() string { return fmt.Sprintf("%s %s: %s", f.rule, f.pkg, f.detail) }

func runCheck(allowPath, ownersPath string) error {
	module, err := goOutput("list", "-m")
	if err != nil {
		return err
	}
	module = strings.TrimSpace(module)
	raw, err := goOutput("list", "-tags", "integration", "-json", "./...")
	if err != nil {
		return err
	}
	pkgs, err := decodePackages(strings.NewReader(raw))
	if err != nil {
		return err
	}
	allowText, err := os.ReadFile(allowPath)
	if err != nil {
		return err
	}
	allow, err := parseAllowlist(string(allowText))
	if err != nil {
		return err
	}
	violations := checkImports(module, pkgs, allow)
	docs, err := checkDocs(".")
	if err != nil {
		return err
	}
	violations = append(violations, docs...)
	required, err := requiredOwnedDirs(".")
	if err != nil {
		return err
	}
	owners, err := os.ReadFile(ownersPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	violations = append(violations, checkCodeowners(string(owners), required)...)
	for _, w := range checkAliases(module, pkgs) {
		fmt.Println("warning", w)
	}
	if len(violations) > 0 {
		for _, v := range violations {
			fmt.Println(v)
		}
		return fmt.Errorf("%d violation(s)", len(violations))
	}
	fmt.Printf("dependency-check: %d packages, %d allowlisted context relationships, CODEOWNERS covers %s, docs/ holds no Go code; no violations\n",
		len(pkgs), len(allow), strings.Join(required, ", "))
	return nil
}

func goOutput(args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

func decodePackages(r io.Reader) ([]listedPackage, error) {
	var pkgs []listedPackage
	dec := json.NewDecoder(r)
	for {
		var p listedPackage
		err := dec.Decode(&p)
		if err == io.EOF {
			return pkgs, nil
		}
		if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
}

// Layers of the baseline's runtime layering (§05).
const (
	layerEntry      = "entry"
	layerBootstrap  = "bootstrap"
	layerContext    = "context"
	layerKernel     = "kernel"
	layerReference  = "reference"
	layerFoundation = "foundation"
	layerPlugin     = "plugin"
	layerInbound    = "inbound"
	layerTests      = "tests"
	layerTool       = "tool"
	layerUnknown    = "unknown"
)

// Parts of a bounded context (§07).
const (
	partModule = "module"
	partAPI    = "api"
	partDomain = "domain"
	partOther  = "internal"
	partStray  = "stray"
	partStdlib = "stdlib" // a tool that imports the standard library only
)

// testSupport lists packages that exist for tests and may be imported from test files only.
var testSupport = []string{"internal/foundation/database/pgtest", "internal/foundation/mail/mailtest"}

// restricted lists packages that, outside test files, only the named packages may import. The
// proof that an approval grant was used for an AI actor's call (S4 decision D-7, unit F1) is minted
// by the AI layer's gateway and checked by the command ledger; no transport or context may set it.
var restricted = map[string][]string{
	"internal/foundation/aigrant": {"internal/ai/gateway", "internal/foundation/action"},
}

// confined lists external modules that one package alone imports, test files included. The platform
// library forms document numbers (S7-10) and POL owns everything around it, so there is one adapter
// and no second place where a template or a period could be handled.
var confined = map[string]string{
	"go.idp.xyz/idp-platform-go": "internal/contexts/pol/internal/adapters/docnumber",
}

// confinedTo returns the package that alone may import imp, if imp belongs to a confined module.
func confinedTo(imp string) (string, bool) {
	for module, only := range confined {
		if imp == module || strings.HasPrefix(imp, module+"/") {
			return only, true
		}
	}
	return "", false
}

// stdlibTools lists tools that import the standard library only, test files included.
var stdlibTools = []string{"tools/testshard"}

type class struct {
	layer, context, part string
}

func classify(module, importPath string) class {
	rel := strings.TrimPrefix(importPath, module+"/")
	seg := strings.Split(rel, "/")
	switch {
	case seg[0] == "cmd":
		return class{layer: layerEntry}
	case seg[0] == "tools":
		for _, t := range stdlibTools {
			if rel == t {
				return class{layer: layerTool, part: partStdlib}
			}
		}
		return class{layer: layerTool}
	case seg[0] == "tests":
		return class{layer: layerTests}
	case seg[0] != "internal" || len(seg) < 2:
		return class{layer: layerUnknown}
	}
	switch seg[1] {
	case "bootstrap":
		return class{layer: layerBootstrap}
	case "kernel":
		return class{layer: layerKernel}
	case "foundation":
		return class{layer: layerFoundation}
	case "plugins":
		if len(seg) < 3 {
			return class{layer: layerUnknown}
		}
		return class{layer: layerPlugin, context: seg[2]}
	case "transport", "ai", "processes":
		return class{layer: layerInbound}
	case "reference":
		if len(seg) > 2 && seg[2] == "api" {
			return class{layer: layerReference, part: partAPI}
		}
		return class{layer: layerReference}
	case "contexts":
		if len(seg) < 3 {
			return class{layer: layerUnknown}
		}
		c := class{layer: layerContext, context: seg[2]}
		switch {
		case len(seg) == 3:
			c.part = partModule
		case seg[3] == "api":
			c.part = partAPI
		case seg[3] == "internal" && len(seg) > 4 && seg[4] == "domain":
			c.part = partDomain
		case seg[3] == "internal":
			c.part = partOther
		default:
			c.part = partStray
		}
		return c
	}
	return class{layer: layerUnknown}
}

func isStandard(importPath string) bool {
	return !strings.Contains(strings.SplitN(importPath, "/", 2)[0], ".")
}

func isTestSupport(module, importPath string) bool {
	for _, p := range testSupport {
		if importPath == module+"/"+p {
			return true
		}
	}
	return false
}

func checkImports(module string, pkgs []listedPackage, allow map[[2]string]bool) []finding {
	var out []finding
	for _, p := range pkgs {
		from := classify(module, p.ImportPath)
		name := strings.TrimPrefix(p.ImportPath, module+"/")
		switch {
		case strings.HasPrefix(name, "docs/") || name == "docs":
			out = append(out, finding{"AC10", name, "the master archive under docs/ holds no Go packages"})
			continue
		case from.layer == layerUnknown:
			out = append(out, finding{"layer", name, "package is in no layer of the baseline (§05)"})
			continue
		case from.layer == layerContext && from.part == partStray:
			out = append(out, finding{"layout", name, "a context holds only module.go, api/ and internal/ (§07)"})
			continue
		}
		seen := map[string]bool{}
		judgeAll := func(imports []string, test bool) {
			for _, imp := range imports {
				if seen[imp] || imp == p.ImportPath {
					continue
				}
				seen[imp] = true
				if from.part == partStdlib && !isStandard(imp) {
					out = append(out, finding{"stdlib", name, "imports " + imp + "; this tool uses the standard library only"})
					continue
				}
				if only, ok := confinedTo(imp); ok && name != only {
					out = append(out, finding{"confined", name, "imports " + imp + ", which only " + only + " imports"})
					continue
				}
				if isTestSupport(module, imp) {
					if !test && from.layer != layerTool {
						out = append(out, finding{"testsupport", name, "imports " + strings.TrimPrefix(imp, module+"/") + ", which only test files may import"})
					}
					continue
				}
				if allowed, ok := restricted[strings.TrimPrefix(imp, module+"/")]; ok && !test && !slices.Contains(allowed, name) {
					out = append(out, finding{"restricted", name, "imports " + strings.TrimPrefix(imp, module+"/") +
						", which outside test files only " + strings.Join(allowed, ", ") + " may import"})
					continue
				}
				if f, bad := judge(module, from, imp, allow); bad {
					f.pkg = name
					out = append(out, f)
				}
			}
		}
		judgeAll(p.Imports, false)
		judgeAll(append(append([]string{}, p.TestImports...), p.XTestImports...), true)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// judge decides one import. It returns the finding and true for a violation.
func judge(module string, from class, imp string, allow map[[2]string]bool) (finding, bool) {
	bad := func(rule, detail string) (finding, bool) { return finding{rule: rule, detail: detail}, true }
	if isStandard(imp) {
		// A plugin is pure calculation. net/http is the outbound client; the standard library
		// otherwise is allowed.
		if from.layer == layerPlugin && (imp == "net/http" || strings.HasPrefix(imp, "net/http/")) {
			return bad("plugin", "imports "+imp+"; a plugin does not make outbound HTTP calls")
		}
		return finding{}, false
	}
	ours := imp == module || strings.HasPrefix(imp, module+"/")
	target := strings.TrimPrefix(imp, module+"/")
	if !ours {
		switch {
		case from.layer == layerKernel:
			return bad("kernel", "imports "+imp+"; the kernel depends on the standard library only")
		case from.layer == layerContext && from.part == partAPI:
			return bad("D2", "imports "+imp+"; api packages import only the standard library and the kernel (AC3)")
		case from.layer == layerContext && from.part == partDomain:
			return bad("domain", "imports "+imp+"; the domain depends on the standard library and the kernel only (§07)")
		case from.layer == layerPlugin:
			return bad("plugin", "imports "+imp+"; a plugin imports the standard library, the kernel, foundation/plugin and published api packages only")
		}
		return finding{}, false
	}
	to := classify(module, imp)
	switch from.layer {
	case layerBootstrap, layerTool:
		return finding{}, false
	case layerEntry:
		if to.layer != layerBootstrap {
			return bad("entry", "imports "+target+"; process entry points reach Brant code through internal/bootstrap (§05)")
		}
	case layerTests:
		if strings.HasPrefix(target, "internal/") {
			return bad("AC6", "imports "+target+"; root tests/ drive the system through its processes and published contracts")
		}
	case layerKernel:
		if to.layer != layerKernel {
			return bad("kernel", "imports "+target+"; the kernel depends on the standard library only")
		}
	case layerFoundation:
		if to.layer != layerKernel && to.layer != layerFoundation {
			return bad("D5", "imports "+target+"; foundation imports only external modules, the standard library, the kernel and foundation")
		}
	case layerReference:
		if to.layer != layerKernel && to.layer != layerFoundation && to.layer != layerReference {
			return bad("reference", "imports "+target+"; reference data depends on the kernel and foundation only")
		}
	case layerInbound:
		ok := to.layer == layerKernel || to.layer == layerFoundation || to.layer == layerInbound ||
			((to.layer == layerContext || to.layer == layerReference) && to.part == partAPI)
		if !ok {
			return bad("D6", "imports "+target+"; transport, ai and processes import only context and reference data api packages, kernel and foundation")
		}
	case layerContext:
		return judgeContext(from, to, target, allow)
	case layerPlugin:
		return judgePlugin(to, target)
	}
	return finding{}, false
}

// judgePlugin is the import rule for internal/plugins/<name>: the standard library (except net/http,
// decided before this), the kernel, internal/foundation/plugin, and context or reference api packages.
func judgePlugin(to class, target string) (finding, bool) {
	bad := func(detail string) (finding, bool) {
		return finding{rule: "plugin", detail: detail}, true
	}
	switch to.layer {
	case layerKernel:
		return finding{}, false
	case layerFoundation:
		if target == "internal/foundation/plugin" || strings.HasPrefix(target, "internal/foundation/plugin/") {
			return finding{}, false
		}
		return bad("imports " + target + "; a plugin reaches foundation only through internal/foundation/plugin")
	case layerContext:
		if to.part == partAPI {
			return finding{}, false
		}
		return bad("imports " + target + "; a plugin reaches a context only through its api package")
	case layerReference:
		if to.part == partAPI {
			return finding{}, false
		}
		return bad("imports " + target + "; a plugin reaches reference data only through internal/reference/api")
	case layerPlugin:
		return bad("imports " + target + "; a plugin does not import another plugin")
	default:
		return bad("imports " + target + "; a plugin does not import bootstrap, transport, ai or a context's internals")
	}
}

func judgeContext(from, to class, target string, allow map[[2]string]bool) (finding, bool) {
	bad := func(rule, detail string) (finding, bool) { return finding{rule: rule, detail: detail}, true }
	switch from.part {
	case partAPI:
		if to.layer != layerKernel {
			return bad("D2", "imports "+target+"; api packages import only the standard library and the kernel (AC3)")
		}
		return finding{}, false
	case partDomain:
		ownDomain := to.layer == layerContext && to.context == from.context && to.part == partDomain
		if to.layer != layerKernel && !ownDomain {
			return bad("domain", "imports "+target+"; the domain depends on the standard library and the kernel only (§07)")
		}
		return finding{}, false
	}
	switch to.layer {
	case layerKernel, layerFoundation:
		return finding{}, false
	case layerReference:
		if to.part != partAPI {
			return bad("D1", "imports "+target+"; contexts use reference data through internal/reference/api")
		}
		if !allow[[2]string{from.context, referenceProvider}] {
			return bad("D1", fmt.Sprintf("imports %s; reference data (%s) is not an upstream of %s in the allowlist generated from the Context Map (S5R-D34)",
				target, referenceProvider, from.context))
		}
		return finding{}, false
	case layerBootstrap, layerInbound:
		return bad("D4", "imports "+target+"; contexts do not import transport, ai, processes or bootstrap")
	case layerContext:
		if to.context == from.context {
			return finding{}, false
		}
		if to.part != partAPI {
			return bad("D1", "imports "+target+"; other contexts are reachable only through their api package")
		}
		if !allow[[2]string{from.context, to.context}] {
			return bad("D1", fmt.Sprintf("imports %s; %s is not an upstream of %s in the allowlist generated from the Context Map (AC2)", target, to.context, from.context))
		}
		return finding{}, false
	}
	return bad("layer", "imports "+target+", which no context may import")
}

// checkDocs reports Go source files and go.mod files under docs/; go list does not see files that
// build tags or a nested module hide, so the tree is walked.
func checkDocs(root string) ([]finding, error) {
	var out []finding
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return filepath.SkipDir
			}
			return err
		}
		if !d.IsDir() && (strings.HasSuffix(d.Name(), ".go") || d.Name() == "go.mod") {
			rel, _ := filepath.Rel(root, path)
			out = append(out, finding{"AC10", filepath.ToSlash(rel), "the master archive under docs/ holds no Go code"})
		}
		return nil
	})
	return out, err
}

// parseAllowlist reads "downstream upstream" lines.
func parseAllowlist(text string) (map[[2]string]bool, error) {
	allow := map[[2]string]bool{}
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			return nil, fmt.Errorf("allowlist line %d: want \"downstream upstream\", got %q", n+1, line)
		}
		allow[[2]string{f[0], f[1]}] = true
	}
	return allow, nil
}

// requiredOwnedDirs lists the directories CODEOWNERS must name: every context and the kernel.
func requiredOwnedDirs(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, "internal", "contexts"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, "internal/contexts/"+e.Name()+"/")
		}
	}
	if info, err := os.Stat(filepath.Join(root, "internal", "kernel")); err == nil && info.IsDir() {
		dirs = append(dirs, "internal/kernel/")
	}
	plugins, err := os.ReadDir(filepath.Join(root, "internal", "plugins"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range plugins {
		if e.IsDir() {
			dirs = append(dirs, "internal/plugins/"+e.Name()+"/")
		}
	}
	sort.Strings(dirs)
	return dirs, nil
}

// checkCodeowners requires an explicit CODEOWNERS entry with at least one owner for each directory.
func checkCodeowners(text string, required []string) []finding {
	owned := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		dir := strings.TrimSuffix(strings.TrimPrefix(f[0], "/"), "**")
		if !strings.HasSuffix(dir, "/") {
			dir += "/"
		}
		owned[dir] = len(f) > 1
	}
	var out []finding
	for _, dir := range required {
		if !owned[dir] {
			out = append(out, finding{"AC7", dir, "CODEOWNERS needs an explicit entry with an owner for this directory"})
		}
	}
	return out
}

// checkAliases warns when code outside a context imports that context's api without the <bc>api alias (D7).
func checkAliases(module string, pkgs []listedPackage) []finding {
	var out []finding
	fset := token.NewFileSet()
	for _, p := range pkgs {
		from := classify(module, p.ImportPath)
		files := append(append(append([]string{}, p.GoFiles...), p.TestGoFiles...), p.XTestGoFiles...)
		for _, name := range files {
			where := strings.TrimPrefix(p.ImportPath, module+"/") + "/" + name
			file, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.ImportsOnly)
			if err != nil {
				out = append(out, finding{"D7", where, err.Error()})
				continue
			}
			for _, spec := range file.Imports {
				imp, _ := strconv.Unquote(spec.Path.Value)
				to := classify(module, imp)
				if to.layer != layerContext || to.part != partAPI || (from.layer == layerContext && from.context == to.context) {
					continue
				}
				if want := to.context + "api"; spec.Name == nil || spec.Name.Name != want {
					out = append(out, finding{"D7", where, fmt.Sprintf("import %s as %s", imp, want)})
				}
			}
		}
	}
	return out
}

// contextMapDoc is the part of the Context Map JSON the generator reads.
type contextMapDoc struct {
	Version       string `json:"version"`
	Relationships []struct {
		From string `json:"frm"`
		To   string `json:"to"`
	} `json:"relationships"`
	PlatformProviders []struct {
		ID string `json:"id"`
	} `json:"platformProviders"`
}

// referenceProvider is the allowlist name of reference data, the Context Map's platform provider
// REF (S5R-D34): an "<bc> ref" line lets context <bc> import internal/reference/api.
const referenceProvider = "ref"

// providerDirs are the directories of the platform providers the repository holds, by allowlist name.
var providerDirs = map[string]string{referenceProvider: "internal/reference"}

// generate returns the allowlist lines for the contexts and platform providers present: the
// downstream context may import the upstream context's api, or the platform provider's
// (internal/reference/api for ref). An upstream that is a platform provider counts only when the
// Context Map registers it under platformProviders.
func generate(doc contextMapDoc, present, providers []string) []string {
	have, provider := map[string]bool{}, map[string]bool{}
	for _, c := range present {
		have[c] = true
	}
	for _, p := range doc.PlatformProviders {
		if id := strings.ToLower(p.ID); slices.Contains(providers, id) {
			provider[id] = true
		}
	}
	lines := map[string]bool{}
	for _, r := range doc.Relationships {
		up, down := strings.ToLower(r.From), strings.ToLower(r.To)
		if (have[up] || provider[up]) && have[down] && up != down {
			lines[down+" "+up] = true
		}
	}
	var out []string
	for l := range lines {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

func runGenerate(contextMapPath, allowPath string) error {
	raw, err := os.ReadFile(contextMapPath)
	if err != nil {
		return err
	}
	var doc contextMapDoc
	if err = json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	if len(doc.Relationships) == 0 {
		return fmt.Errorf("%s has no relationships", contextMapPath)
	}
	dirs, err := requiredOwnedDirs(".")
	if err != nil {
		return err
	}
	var present []string
	for _, d := range dirs {
		if c, ok := strings.CutPrefix(d, "internal/contexts/"); ok {
			present = append(present, strings.TrimSuffix(c, "/"))
		}
	}
	presentText := strings.Join(present, ", ")
	if presentText == "" {
		presentText = "none yet"
	}
	var providers []string
	for name, dir := range providerDirs {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			providers = append(providers, name)
		}
	}
	sort.Strings(providers)
	providersText := strings.Join(providers, ", ")
	if providersText == "" {
		providersText = "none"
	}
	sum := sha256.Sum256(raw)
	var b strings.Builder
	fmt.Fprintf(&b, "# Generated by `go run ./tools/dependency-check -generate <Context Map JSON>`; do not edit.\n")
	fmt.Fprintf(&b, "# Context Map %s, version %s, sha256 %s, %d relationships; contexts present: %s; platform providers present: %s.\n",
		filepath.ToSlash(contextMapPath), doc.Version, hex.EncodeToString(sum[:]), len(doc.Relationships), presentText, providersText)
	fmt.Fprintf(&b, "# Each line lets the downstream context import the upstream context's api package; upstream ref is the platform\n")
	fmt.Fprintf(&b, "# provider reference data (internal/reference/api, S5R-D34).\n")
	fmt.Fprintf(&b, "# downstream upstream\n")
	for _, l := range generate(doc, present, providers) {
		fmt.Fprintln(&b, l)
	}
	return os.WriteFile(allowPath, []byte(b.String()), 0o644)
}

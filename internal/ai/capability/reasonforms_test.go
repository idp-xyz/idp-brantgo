package capability

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// contracts/reasons/brant-api.reasons.json is what field_errors[].reason of a refusal can say: the
// fixed texts, and the sentences a refusal composes, with {} for each value it puts in. A client
// that says them in another language can so prove that it leaves none out. The list is found in the
// source by the scan of reasons_test.go, over more of it (the transport and the plugins answer too)
// and followed through local variables, fmt.Sprintf and the functions a text comes from. A place
// whose text nothing here can follow is counted, not guessed at.

// publishedRoots is where a reason of an answer is written.
var publishedRoots = append(slices.Clone(reasonRoots), "internal/plugins", "internal/reference", "internal/transport", "internal/bootstrap")

const (
	publishedReasons = "../../../contracts/reasons/brant-api.reasons.json"
	hole             = "{}"
	mostForms        = 48 // of one expression; beyond, its parts are holes
)

// speakers are the methods that give the sentence of a verdict of another package.
var speakers = map[string]bool{"Reason": true, "Explain": true, "Text": true, "refusal": true, "reason": true, "rejectionReason": true}

// values are methods whose text is a value, not a sentence.
var values = map[string]bool{"String": true, "ID": true, "Code": true, "Error": true, "Number": true, "Name": true}

var verb = regexp.MustCompile(`%(?:\[(\d+)\])?[-+# 0]*\d*(?:\.\d+)?([a-zA-Z%])`)

type reasonForms struct {
	*reasonScan
	byName map[string][]*reasonFunc
	byKey  map[string][]*reasonFunc
}

func newReasonForms(s *reasonScan) *reasonForms {
	r := &reasonForms{reasonScan: s, byName: map[string][]*reasonFunc{}, byKey: map[string][]*reasonFunc{}}
	for _, fn := range s.funcs {
		name := fn.key[strings.LastIndex(fn.key, ".")+1:]
		r.byKey[fn.key], r.byName[name] = append(r.byKey[fn.key], fn), append(r.byName[name], fn)
		// A function that puts a parameter into a refusal's member hands it on, too.
		ast.Inspect(fn.body, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			for _, member := range reasonMembers(lit) {
				if id, ok := member.(*ast.Ident); ok {
					if j := slices.Index(fn.params, id.Name); j >= 0 {
						s.flows[id.Pos()] = true
						if s.ctors[fn.key] == nil {
							s.ctors[fn.key] = map[int]bool{}
						}
						s.ctors[fn.key][j] = true
					}
				}
			}
			return true
		})
	}
	s.handOn()
	return r
}

// product joins every form of a with every form of b.
func product(a, b []string) []string {
	if len(a)*len(b) > mostForms {
		if len(a) > len(b) {
			a = []string{hole}
		} else {
			b = []string{hole}
		}
	}
	var out []string
	for _, x := range a {
		for _, y := range b {
			out = append(out, x+y)
		}
	}
	return out
}

// of returns the sentences an expression of the function body in can give.
func (r *reasonForms) of(e ast.Expr, f *reasonFile, in ast.Node, depth int) []string {
	if text, ok := r.literal(e, f); ok {
		return []string{text}
	}
	unknown := []string{hole}
	if depth > 6 {
		return unknown
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return r.of(e.X, f, in, depth)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return product(r.of(e.X, f, in, depth), r.of(e.Y, f, in, depth))
		}
	case *ast.Ident:
		return r.assigned(e.Name, f, in, depth+1)
	case *ast.CallExpr:
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "fmt" && sel.Sel.Name == "Sprintf" && len(e.Args) > 0 {
				return r.sprintf(e, f, in, depth)
			}
		}
		return r.returned(e, 0, f, depth+1)
	}
	return unknown
}

func (r *reasonForms) sprintf(call *ast.CallExpr, f *reasonFile, in ast.Node, depth int) []string {
	format, ok := r.literal(call.Args[0], f)
	if !ok {
		return []string{hole}
	}
	out, last, next := []string{""}, 0, 1
	for _, m := range verb.FindAllStringSubmatchIndex(format, -1) {
		out = product(out, []string{format[last:m[0]]})
		last = m[1]
		if format[m[4]:m[5]] == "%" {
			out = product(out, []string{"%"})
			continue
		}
		arg := []string{hole}
		if next < len(call.Args) && m[2] < 0 {
			arg = r.of(call.Args[next], f, in, depth+1)
			next++
		}
		if format[m[4]:m[5]] == "q" {
			arg = product(product([]string{`"`}, arg), []string{`"`})
		}
		out = product(out, arg)
	}
	return product(out, []string{format[last:]})
}

// assigned returns what the function body in gives the variable name: every text assigned to it.
func (r *reasonForms) assigned(name string, f *reasonFile, in ast.Node, depth int) []string {
	var out []string
	add := func(forms ...string) {
		for _, x := range forms {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	if in == nil {
		return []string{hole}
	}
	ast.Inspect(in, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, l := range n.Lhs {
				id, ok := l.(*ast.Ident)
				if !ok || id.Name != name {
					continue
				}
				switch {
				case n.Tok == token.ADD_ASSIGN:
					add(hole)
				case len(n.Rhs) == len(n.Lhs):
					if self(n.Rhs[i], name) {
						add(hole)
					} else {
						add(r.of(n.Rhs[i], f, in, depth+1)...)
					}
				case len(n.Rhs) == 1:
					if call, ok := n.Rhs[0].(*ast.CallExpr); ok {
						add(r.returned(call, i, f, depth+1)...)
					} else {
						add(hole)
					}
				}
			}
		case *ast.ValueSpec:
			for i, id := range n.Names {
				if id.Name == name && i < len(n.Values) {
					add(r.of(n.Values[i], f, in, depth+1)...)
				}
			}
		case *ast.RangeStmt:
			for _, x := range []ast.Expr{n.Key, n.Value} {
				if id, ok := x.(*ast.Ident); ok && id.Name == name {
					add(hole)
				}
			}
		}
		return true
	})
	if len(out) == 0 || len(out) > mostForms {
		return []string{hole} // a parameter, a field of a pattern, or too much to say
	}
	// A value read later starts out empty: only beside wordings is "" one of them.
	if !slices.ContainsFunc(out, func(x string) bool { return words.MatchString(strings.ReplaceAll(x, hole, "")) }) {
		if out = slices.DeleteFunc(out, func(x string) bool { return x == "" }); len(out) == 0 {
			return []string{hole}
		}
	}
	return out
}

// self reports whether an expression uses the variable it is assigned to.
func self(e ast.Expr, name string) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			found = true
		}
		return true
	})
	return found
}

// returned returns the texts a function of the module gives as its result i.
func (r *reasonForms) returned(call *ast.CallExpr, i int, f *reasonFile, depth int) []string {
	name := ""
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		name = fun.Name
	case *ast.SelectorExpr:
		name = fun.Sel.Name
	}
	fns := r.byKey[r.callee(call, f)]
	if len(fns) == 0 && speakers[name] {
		fns = r.byName[name]
	}
	if len(fns) == 0 || values[name] || depth > 6 {
		return []string{hole}
	}
	var out []string
	for _, fn := range fns {
		ast.Inspect(fn.body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				if i < len(n.Results) {
					for _, x := range r.of(n.Results[i], fn.file, fn.body, depth+1) {
						if !slices.Contains(out, x) {
							out = append(out, x)
						}
					}
				}
			}
			return true
		})
	}
	if len(out) == 0 || len(out) > mostForms {
		return []string{hole}
	}
	return out
}

var (
	holes = regexp.MustCompile(`(?:\{\})+`)
	words = regexp.MustCompile(`[A-Za-z]{2,}`)
)

// sentences returns the fixed texts and the composed sentences of the source, both in order, and
// the places whose text is not found.
func (r *reasonForms) sentences() (fixed, composed, silent []string) {
	fixedSet, composedSet, silentSet := map[string]bool{}, map[string]bool{}, map[string]bool{}
	note := func(e ast.Expr, f *reasonFile, in ast.Node) {
		if text, ok := r.literal(e, f); ok {
			if text != "" && text[0] != '/' { // a path is the place, given at the same position by a function of the same name
				fixedSet[text] = true
			}
			return
		}
		if r.flows[e.Pos()] || f.path == "../../../internal/kernel/rejection.go" {
			return // a parameter handed on: judged where the function is called
		}
		if sel, ok := e.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Reason" || sel.Sel.Name == "Message") {
			return // the reason of another refusal or finding: judged where that one is made
		}
		said := false
		for _, form := range r.of(e, f, in, 0) {
			form = holes.ReplaceAllString(form, hole)
			switch {
			case form == "" || form[0] == '/' || form[len(form)-1] == ' ': // nothing, a place, or a sentence whose end is not found
			case !words.MatchString(strings.ReplaceAll(form, hole, "")): // a value alone says nothing
			case strings.Contains(form, hole):
				composedSet[form], said = true, true
			default:
				fixedSet[form], said = true, true
			}
		}
		if !said {
			p := r.fset.Position(e.Pos())
			silentSet[strings.TrimPrefix(filepath.ToSlash(p.Filename), "../../../")+": "+r.text(e)] = true
		}
	}
	for _, f := range r.files {
		var stack []ast.Node
		ast.Inspect(f.ast, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			var in ast.Node // the outermost function around the place: its closures see its variables
			for _, x := range stack {
				if fn, ok := x.(*ast.FuncDecl); ok {
					in = fn.Body
				}
			}
			switch n := n.(type) {
			case *ast.CallExpr:
				for i := range r.ctors[r.callee(n, f)] {
					if i < len(n.Args) {
						note(n.Args[i], f, in)
					}
				}
			case *ast.CompositeLit:
				for _, member := range reasonMembers(n) {
					note(member, f, in)
				}
			}
			return true
		})
	}
	// A calculation of the kernel that fails is a reason in some places as it stands: its cause, and
	// what it was given.
	for _, f := range r.files {
		if f.dir != "internal/kernel" {
			continue
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "New" {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "errors" {
					if text, ok := r.literal(call.Args[0], f); ok {
						fixedSet[text], composedSet[text+": "+hole] = true, true
					}
				}
			}
			return true
		})
	}
	list := func(set map[string]bool) []string {
		out := make([]string, 0, len(set))
		for x := range set {
			out = append(out, x)
		}
		slices.Sort(out)
		return out
	}
	return list(fixedSet), list(composedSet), list(silentSet)
}

// The refusal to close an order result lists what is open, "receivables: receivable s.1 open 672.00 USD; …": the name
// of a condition and its items. The items and the gaps of a result are collected where they are listed.
const listingPackage = "internal/contexts/stl/internal/domain/orderresult"

var listNames = map[string]bool{"items": true, "Items": true, "gaps": true, "Gaps": true, "Gap": true}

// listed returns the texts that stand in such a list.
func (r *reasonForms) listed() []string {
	set := map[string]bool{}
	last := func(e ast.Expr) string {
		switch e := e.(type) {
		case *ast.Ident:
			return e.Name
		case *ast.SelectorExpr:
			return e.Sel.Name
		case *ast.IndexExpr:
			if id, ok := e.X.(*ast.Ident); ok {
				return id.Name
			}
		}
		return ""
	}
	for _, f := range r.files {
		if f.dir != listingPackage {
			continue
		}
		for _, d := range f.ast.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			say := func(e ast.Expr) {
				if lit, ok := e.(*ast.CompositeLit); ok {
					for _, el := range lit.Elts {
						for _, form := range r.of(el, f, fn.Body, 0) {
							set[holes.ReplaceAllString(form, hole)] = true
						}
					}
					return
				}
				for _, form := range r.of(e, f, fn.Body, 0) {
					set[holes.ReplaceAllString(form, hole)] = true
				}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "append" && len(n.Args) > 1 && listNames[last(n.Args[0])] {
						for _, x := range n.Args[1:] {
							say(x)
						}
					} else if ok && id.Name == "dim" && len(n.Args) == 3 {
						say(n.Args[2])
					}
				case *ast.AssignStmt:
					for i, l := range n.Lhs {
						if _, ok := l.(*ast.IndexExpr); ok && listNames[last(l)] && i < len(n.Rhs) {
							say(n.Rhs[i])
						}
					}
				case *ast.KeyValueExpr:
					if listNames[last(n.Key)] {
						say(n.Value)
					}
				}
				return true
			})
		}
	}
	var out []string
	for x := range set {
		if words.MatchString(strings.ReplaceAll(x, hole, "")) {
			out = append(out, x)
		}
	}
	slices.Sort(out)
	return out
}

// reasonMembers returns the members of a composite literal that are the text of a refusal: Reason
// of a field error (also in a list of them) and of a file EVD does not keep, and Message of a plugin's finding.
func reasonMembers(lit *ast.CompositeLit) []ast.Expr {
	name := func(e ast.Expr) string {
		switch e := e.(type) {
		case *ast.Ident:
			return e.Name
		case *ast.SelectorExpr:
			return e.Sel.Name
		}
		return ""
	}
	member := map[string]string{"FieldError": "Reason", "Finding": "Message", "Invalid": "Reason"}
	var out []ast.Expr
	take := func(lit *ast.CompositeLit, key string) {
		for _, el := range lit.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok && name(kv.Key) == key {
				out = append(out, kv.Value)
			}
		}
	}
	if list, ok := lit.Type.(*ast.ArrayType); ok {
		if key := member[name(list.Elt)]; key != "" {
			for _, el := range lit.Elts {
				if inner, ok := el.(*ast.CompositeLit); ok && inner.Type == nil {
					take(inner, key)
				}
			}
		}
	} else if lit.Type != nil {
		if key := member[name(lit.Type)]; key != "" {
			take(lit, key)
		}
	}
	return out
}

func (r *reasonForms) text(e ast.Expr) string {
	from, to := r.fset.Position(e.Pos()), r.fset.Position(e.End())
	src, err := os.ReadFile(from.Filename)
	if err != nil {
		return ""
	}
	return strings.Join(strings.Fields(string(src[from.Offset:to.Offset])), " ")
}

// publishReasons writes the published list when update is set, and otherwise fails when it is not
// the source's.
func publishReasons(t *testing.T, stated []string, update bool) {
	t.Helper()
	forms := newReasonForms(scanReasonsOf(t, publishedRoots))
	fixed, composed, silent := forms.sentences()
	listed := forms.listed()
	for _, text := range stated {
		if !slices.Contains(fixed, text) {
			t.Errorf("%q is a reason of reasons.txt and is not published", text)
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(struct {
		Title    string   `json:"title"`
		Fixed    []string `json:"fixed"`
		Composed []string `json:"composed"`
		Listed   []string `json:"listed"`
	}{"What field_errors[].reason of a refusal can say. {} stands for a value the refusal puts in. The refusal to close an order " +
		"result names a condition and lists what is open in it, name: item; item. The items are in listed, with the gaps its read " +
		"gives. A reason has at most 200 characters; a longer one is cut.", fixed, composed, listed}); err != nil {
		t.Fatal(err)
	}
	if update {
		if err := os.MkdirAll(filepath.Dir(publishedReasons), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(publishedReasons, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s written", publishedReasons)
	} else if have, err := os.ReadFile(publishedReasons); err != nil || !bytes.Equal(have, b.Bytes()) {
		t.Errorf("%s is not what the source says (%v); regenerate it with BRANT_UPDATE_REASONS=1 "+
			"go test ./internal/ai/capability -run TestStatedReasonsAreTheSourcesLiterals", publishedReasons, err)
	}
	t.Logf("published: %d fixed texts, %d composed sentences, %d items of lists; %d places say something this scan cannot follow",
		len(fixed), len(composed), len(listed), len(silent))
	if os.Getenv("BRANT_SHOW_REASONS") == "1" {
		t.Logf("not followed:\n%s", strings.Join(silent, "\n"))
	}
}

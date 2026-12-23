package bootstrap_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
)

// The catalogue of document types (S7-11) against the rest of the code.

// Every job that holds a command at which a document takes its number, by the design or today,
// holds number.issue: POL issues the number as the actor of that command, so a job without it
// would run the command and be refused the number. (The numbering design's column of the jobs that
// lack it is empty from this unit on.)
func TestEveryJobThatRunsANumberedCommandIssuesNumbers(t *testing.T) {
	for _, d := range polapi.DocumentTypes() {
		for _, command := range slices.Concat(d.Commands, d.NumberedBy) {
			held := false
			for _, tpl := range authorization.Templates() {
				if !slices.Contains(tpl.Permissions, command) {
					continue
				}
				if held = true; !slices.Contains(tpl.Permissions, "number.issue") {
					t.Errorf("%s runs %s, which numbers a %s, without number.issue", tpl.Code, command, d.Code)
				}
			}
			if !held {
				t.Errorf("%s: no job holds %s", d.Code, command)
			}
		}
	}
}

// Which document types take a number today is read from the code, not from the design: the
// contexts whose code forms a request of NumberIssue v1 (polapi.IssueNumber) are the contexts of the
// document types the catalogue marks as numbered (INQ among them from S7-12 batch 1, SUP and MFG
// from batch 2, QLT, CNX, STK and CLM from batch 3, STL from batch 4). A context that starts to take numbers without its row saying so, or a row that says
// so of a context that takes none, fails here.
func TestTheNumberedDocumentTypesAreThoseOfTheContextsThatTakeNumbers(t *testing.T) {
	var calling []string
	err := filepath.WalkDir("../contexts", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		context := strings.Split(filepath.ToSlash(path), "/")[2]
		if context == "pol" || slices.Contains(calling, context) {
			return nil
		}
		src, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(src), "polapi.IssueNumber{") {
			calling = append(calling, context)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var numbered []string
	for _, d := range polapi.DocumentTypes() {
		if len(d.NumberedBy) > 0 && !slices.Contains(numbered, d.Context) {
			numbered = append(numbered, d.Context)
		}
	}
	slices.Sort(calling)
	slices.Sort(numbered)
	if !slices.Equal(calling, numbered) || !slices.Equal(calling, []string{"clm", "cnx", "ful", "inq", "mfg", "pur", "qlt", "stk", "stl", "sup", "trd"}) {
		t.Fatalf("the code of %v takes numbers; the catalogue says %v", calling, numbered)
	}
}

// Which command asks POL for which document type is read from the code, command by command, and
// the catalogue's NumberedBy (numbered_by of GET /pol/document_types) must say exactly that. Every
// request of NumberIssue v1 a context forms (a polapi.IssueNumber literal outside POL) is read for
// the command that sends it — the context's api.Command constant in its idempotency key, directly,
// through the function that forms the key, through a field of the command struct the request is
// formed from, or as the argument of each call of the helper the literal stands in — and for the
// document type it asks for: a polapi.DocumentType constant, the same way, or none when the request
// names a sequence. A request whose command, or whose type when it names no sequence, cannot be read
// so fails here: the next one must be written so that it can.
//
//   - A request by type (no sequence, the form of every command of S7-12): its command is in the
//     NumberedBy of its type, a type of its own context, and not one of the four types numbered from
//     the sequence their commands name (quote, invoice, packing_list, proforma_invoice). The purchase
//     order is both: purchase.commitment.issue names a sequence, its paper asks by type.
//   - A request that names a sequence: its command is in the NumberedBy of a type of its context;
//     which type the sequence numbers is the integration tests' (each reads the number it took back
//     from POL's list of issued numbers).
//   - Every command of every row's NumberedBy is found asking for that row's type by type, or asking
//     with a sequence in the row's context (order.document.generate numbers the order with the S/C's
//     sequence).
//
// Until the second review round of S7-12 batch 2 this was checked type by type only, and
// supplier_rfq.record_issued, which takes the number of a draft from before, was missing from the
// supplier RFQ's row.
func TestEveryCommandThatAsksForANumberIsInItsTypesNumberedBy(t *testing.T) {
	types := map[string]polapi.DocumentType{}
	numberedBy := map[string][]string{} // context -> every command its rows say takes a number
	for _, d := range polapi.DocumentTypes() {
		types[d.Code] = d
		numberedBy[d.Context] = append(numberedBy[d.Context], d.NumberedBy...)
	}
	bySequence := []string{polapi.DocumentTypeQuote, polapi.DocumentTypeInvoice, polapi.DocumentTypePackingList,
		polapi.DocumentTypeProformaInvoice}
	requests := numberRequests(t)
	askedByType := map[[2]string]bool{}       // {command, type}
	askedWithSequence := map[[2]string]bool{} // {context, command}
	for _, r := range requests {
		switch {
		case r.sequence:
			askedWithSequence[[2]string{r.context, r.command}] = true
			if !slices.Contains(numberedBy[r.context], r.command) {
				t.Errorf("%s: %s asks POL for a number with a sequence; no row of %s says it is numbered by it", r.at, r.command, r.context)
			}
		case slices.Contains(bySequence, r.docType):
			t.Errorf("%s: %s asks POL for %s by type; %s is numbered from the sequence its command names", r.at, r.command, r.docType, r.docType)
		default:
			askedByType[[2]string{r.command, r.docType}] = true
			if d := types[r.docType]; d.Context != r.context || !slices.Contains(d.NumberedBy, r.command) {
				t.Errorf("%s: %s of %s asks POL for %s by type; the catalogue says %s is %s's, numbered by %v", r.at, r.command, r.context,
					r.docType, r.docType, d.Context, d.NumberedBy)
			}
		}
	}
	for _, d := range polapi.DocumentTypes() {
		for _, command := range d.NumberedBy {
			if !askedByType[[2]string{command, d.Code}] && !askedWithSequence[[2]string{d.Context, command}] {
				t.Errorf("the catalogue says %s is numbered by %s; no code of %s has %s ask POL for it", d.Code, command, d.Context, command)
			}
		}
	}
	if len(askedByType) == 0 || len(askedWithSequence) == 0 {
		t.Fatalf("no request was read: %d by type, %d with a sequence", len(askedByType), len(askedWithSequence))
	}
}

// numberRequest is one request of NumberIssue v1 as the code forms it, for one command.
type numberRequest struct {
	at, context, command string
	docType              string // the type asked for by type; "" when the request names a sequence
	sequence             bool
}

const (
	modulePath = "go.idp.xyz/idp-brant/internal/contexts/"
	polAPIPath = modulePath + "pol/api"
)

// numberRequests reads every polapi.IssueNumber literal of the contexts' code other than POL's.
func numberRequests(t *testing.T) []numberRequest {
	t.Helper()
	docTypes := stringConsts(t, "../contexts/pol/api", "DocumentType")
	var out []numberRequest
	dirs := map[string][]string{} // a package's directory -> its files
	err := filepath.WalkDir("../contexts", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") &&
			strings.Split(filepath.ToSlash(path), "/")[2] != "pol" {
			dirs[filepath.Dir(path)] = append(dirs[filepath.Dir(path)], path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, files := range dirs {
		context := strings.Split(filepath.ToSlash(dir), "/")[2]
		p := &goPackage{t: t, fset: token.NewFileSet(), context: context, commands: stringConsts(t, "../contexts/"+context+"/api", "Command"),
			docTypes: docTypes}
		for _, path := range files {
			f, err := parser.ParseFile(p.fset, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			p.files = append(p.files, f)
		}
		out = append(out, p.requests()...)
	}
	return out
}

// stringConsts returns the string constants of the package in dir whose names start with prefix.
func stringConsts(t *testing.T, dir, prefix string) map[string]string {
	t.Helper()
	out := map[string]string{}
	paths, err := filepath.Glob(dir + "/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			if g, ok := decl.(*ast.GenDecl); ok && g.Tok == token.CONST {
				for _, spec := range g.Specs {
					v := spec.(*ast.ValueSpec)
					for i, name := range v.Names {
						if lit, ok := valueAt(v.Values, i).(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.HasPrefix(name.Name, prefix) {
							out[name.Name], _ = strconv.Unquote(lit.Value)
						}
					}
				}
			}
		}
	}
	return out
}

func valueAt(values []ast.Expr, i int) ast.Expr {
	if i < len(values) {
		return values[i]
	}
	return nil
}

// goPackage is one package of a context, parsed.
type goPackage struct {
	t                  *testing.T
	fset               *token.FileSet
	files              []*ast.File
	context            string
	commands, docTypes map[string]string // constant name -> value
}

// scope is where an expression is read: its file, its function and, for a helper read at one of
// its calls, the arguments its parameters are bound to there.
type scope struct {
	file *ast.File
	fn   *ast.FuncDecl
	args map[string]argument
}

type argument struct {
	expr ast.Expr
	file *ast.File
}

// requests reads the package's polapi.IssueNumber literals.
func (p *goPackage) requests() []numberRequest {
	var out []numberRequest
	for _, f := range p.files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if ok && p.imported(f, lit.Type, polAPIPath, "IssueNumber") {
					out = append(out, p.request(f, fn, lit)...)
				}
				return true
			})
		}
	}
	return out
}

// request reads one literal: once, or at each call of its function when its key or type is one of
// the function's parameters.
func (p *goPackage) request(f *ast.File, fn *ast.FuncDecl, lit *ast.CompositeLit) []numberRequest {
	at := p.fset.Position(lit.Pos())
	where := fmt.Sprintf("%s:%d", filepath.ToSlash(at.Filename), at.Line)
	fields := map[string]ast.Expr{}
	for _, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			fields[kv.Key.(*ast.Ident).Name] = kv.Value
		}
	}
	_, sequence := fields["Sequence"]
	params := paramNames(fn)
	bound := slices.ContainsFunc(append(bareIdents(fields["IdempotencyKey"]), bareIdents(fields["DocumentType"])...), func(name string) bool {
		return slices.Contains(params, name)
	})
	scopes := []scope{{file: f, fn: fn}}
	if bound {
		scopes = p.callsOf(f, fn, params)
		if len(scopes) == 0 {
			p.t.Errorf("%s: the request's key or type is a parameter of %s, which nothing in the package calls", where, fn.Name.Name)
		}
	}
	var out []numberRequest
	for _, s := range scopes {
		commands := p.commandsIn(fields["IdempotencyKey"], s)
		docType, ok := p.docTypeOf(fields["DocumentType"], s)
		switch {
		case len(commands) == 0:
			p.t.Errorf("%s: which command asks for this number cannot be read from the code", where)
		case !sequence && !ok:
			p.t.Errorf("%s: a request by type whose type cannot be read from the code", where)
		}
		for _, c := range commands {
			out = append(out, numberRequest{at: where, context: p.context, command: c, docType: docType, sequence: sequence})
		}
	}
	return out
}

// callsOf returns a scope in fn of file for every call of fn in the package, its parameters bound
// to the call's arguments.
func (p *goPackage) callsOf(file *ast.File, fn *ast.FuncDecl, params []string) []scope {
	var out []scope
	for _, f := range p.files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != len(params) {
				return true
			}
			name := ""
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				name = fun.Name
			case *ast.SelectorExpr:
				name = fun.Sel.Name
			}
			if name == fn.Name.Name {
				s := scope{file: file, fn: fn, args: map[string]argument{}}
				for i, param := range params {
					s.args[param] = argument{expr: call.Args[i], file: f}
				}
				out = append(out, s)
			}
			return true
		})
	}
	return out
}

// commandsIn reads the commands an idempotency key is formed for.
func (p *goPackage) commandsIn(key ast.Expr, s scope) []string {
	var out []string
	switch e := key.(type) {
	case *ast.SelectorExpr:
		if c, ok := p.command(s.file, e); ok {
			return []string{c}
		}
		// A field of a command struct the function takes: the values the package's literals of
		// that struct give the field.
		if x, ok := e.X.(*ast.Ident); ok {
			if typ := paramType(s.fn, x.Name); typ != "" {
				return p.fieldCommands(typ, e.Sel.Name)
			}
		}
	case *ast.Ident:
		if a, ok := s.args[e.Name]; ok {
			if c, ok := p.command(a.file, a.expr); ok {
				return []string{c}
			}
		}
	case *ast.CallExpr:
		for _, arg := range e.Args {
			out = append(out, p.commandsIn(arg, s)...)
		}
		if fun, ok := e.Fun.(*ast.Ident); ok && len(out) == 0 {
			out = p.commandsInBodyOf(fun.Name) // a key function that names its command itself
		}
	}
	return out
}

// fieldCommands returns the commands the package's literals of struct typ give its field.
func (p *goPackage) fieldCommands(typ, field string) []string {
	var out []string
	for _, f := range p.files {
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if id, isIdent := typeIdent(lit); !ok || !isIdent || id != typ {
				return true
			}
			for _, e := range lit.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok && kv.Key.(*ast.Ident).Name == field {
					if c, ok := p.command(f, kv.Value); ok {
						out = append(out, c)
					}
				}
			}
			return true
		})
	}
	return out
}

// commandsInBodyOf returns the commands the package's function name names in its body.
func (p *goPackage) commandsInBodyOf(name string) []string {
	var out []string
	for _, f := range p.files {
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name && fn.Body != nil {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok {
						if c, ok := p.command(f, sel); ok {
							out = append(out, c)
						}
					}
					return true
				})
			}
		}
	}
	return out
}

// docTypeOf reads the document type a request names: a polapi.DocumentType constant, directly or
// as the argument bound to the parameter it names.
func (p *goPackage) docTypeOf(e ast.Expr, s scope) (string, bool) {
	if id, ok := e.(*ast.Ident); ok {
		if a, bound := s.args[id.Name]; bound {
			return p.constant(a.file, a.expr, polAPIPath, p.docTypes)
		}
	}
	if e == nil {
		return "", false
	}
	return p.constant(s.file, e, polAPIPath, p.docTypes)
}

// command reads e as a constant of the context's api package naming a command.
func (p *goPackage) command(f *ast.File, e ast.Expr) (string, bool) {
	return p.constant(f, e, modulePath+p.context+"/api", p.commands)
}

func (p *goPackage) constant(f *ast.File, e ast.Expr, path string, values map[string]string) (string, bool) {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || !p.imported(f, sel, path, "") {
		return "", false
	}
	v, ok := values[sel.Sel.Name]
	return v, ok
}

// imported reports whether e is a selector of the package path as f imports it (of name, unless
// name is empty).
func (p *goPackage) imported(f *ast.File, e ast.Expr, path, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok || (name != "" && sel.Sel.Name != name) {
		return false
	}
	for _, imp := range f.Imports {
		local := pathpkg.Base(strings.Trim(imp.Path.Value, `"`))
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if local == x.Name {
			return strings.Trim(imp.Path.Value, `"`) == path
		}
	}
	return false
}

// paramNames returns fn's parameters in order.
func paramNames(fn *ast.FuncDecl) []string {
	var out []string
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			out = append(out, name.Name)
		}
	}
	return out
}

// paramType returns the name of the struct type fn's parameter name has, "" for anything else.
func paramType(fn *ast.FuncDecl, name string) string {
	for _, field := range fn.Type.Params.List {
		for _, n := range field.Names {
			if n.Name != name {
				continue
			}
			typ := field.Type
			if star, ok := typ.(*ast.StarExpr); ok {
				typ = star.X
			}
			if id, ok := typ.(*ast.Ident); ok {
				return id.Name
			}
		}
	}
	return ""
}

// bareIdents returns the identifiers e uses as values: not the operand of a selector, not a
// called function.
func bareIdents(e ast.Expr) []string {
	switch x := e.(type) {
	case *ast.Ident:
		return []string{x.Name}
	case *ast.CallExpr:
		var out []string
		for _, arg := range x.Args {
			out = append(out, bareIdents(arg)...)
		}
		return out
	case *ast.BinaryExpr:
		return append(bareIdents(x.X), bareIdents(x.Y)...)
	case *ast.ParenExpr:
		return bareIdents(x.X)
	}
	return nil
}

func typeIdent(lit *ast.CompositeLit) (string, bool) {
	if lit == nil {
		return "", false
	}
	id, ok := lit.Type.(*ast.Ident)
	if !ok {
		return "", false
	}
	return id.Name, true
}

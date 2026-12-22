package application

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
)

// The contract states every code the rules give a finding, a discrepancy and a check, and no other: the web workbench words
// each of them.
func TestTheContractStatesTheCodesOfTheRules(t *testing.T) {
	for _, c := range []struct {
		rules, prefix string
		view          reflect.Type
		states        []string // what the prefix names besides codes
	}{
		{"../domain/lettercredit/compare.go", "Finding", reflect.TypeFor[api.LetterDifference](), nil},
		{"../domain/presentation/presentation.go", "Discrepancy", reflect.TypeFor[api.DiscrepancyView](), []string{"open", "resolved"}},
		{"../domain/presentation/presentation.go", "Check", reflect.TypeFor[api.PresentationCheck](), nil},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), c.rules, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var codes []string
		ast.Inspect(file, func(n ast.Node) bool {
			if s, ok := n.(*ast.ValueSpec); ok && strings.HasPrefix(s.Names[0].Name, c.prefix) {
				code, err := strconv.Unquote(s.Values[0].(*ast.BasicLit).Value)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Contains(c.states, code) {
					codes = append(codes, code)
				}
			}
			return true
		})
		member, _ := c.view.FieldByName("Code")
		if stated := strings.Split(member.Tag.Get("enum"), ","); len(codes) < 8 || !slices.Equal(slices.Sorted(slices.Values(stated)), slices.Sorted(slices.Values(codes))) {
			t.Errorf("%s states the codes %v; the rules have %v", c.view, stated, codes)
		}
	}
}

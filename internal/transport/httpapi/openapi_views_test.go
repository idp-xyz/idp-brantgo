package httpapi

import (
	"encoding"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// A read's 200 schema is generated from the structure the handler writes through wire, so the
// names agree by construction. What can still differ is a shape the generator does not describe
// as encoding/json writes it: bytes (written as Base64, described as a list), a type that encodes
// itself, a kind the generator has no schema for, an embedded structure one of whose members has
// the name of another member beside it (encoding/json then writes the shallower one or neither;
// the generator describes an embedded structure's members inline and settles no such contest). No
// structure with a response schema may hold one. A map of strings is described as any value, which
// is loose and not wrong.
func TestResponseSchemasDescribeWhatIsWritten(t *testing.T) {
	types := map[string]reflect.Type{}
	for path, view := range apiViews {
		types[path] = view
	}
	for path, list := range listRoutes {
		types[path] = list.page
	}
	for path, m := range memberViews {
		if m.tagged {
			types[path] = m.elem
		}
	}
	paths := make([]string, 0, len(types))
	for path := range types {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		for _, problem := range unwrittenShapes(taggedType(types[path]), "") {
			t.Errorf("%s: %s", path, problem)
		}
	}
}

func unwrittenShapes(t reflect.Type, at string) []string {
	for _, m := range []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()} {
		if t.Implements(m) || reflect.PointerTo(t).Implements(m) {
			return []string{at + ": " + t.String() + " encodes itself"}
		}
	}
	switch t.Kind() {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint32:
		return nil
	case reflect.Pointer:
		return unwrittenShapes(t.Elem(), at)
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return []string{at + ": bytes are written as Base64"}
		}
		return unwrittenShapes(t.Elem(), at+"[]")
	case reflect.Map:
		if t.Key().Kind() == reflect.String && t.Elem().Kind() == reflect.String {
			return nil
		}
	case reflect.Struct:
		var out []string
		seen := map[string]bool{}
		for _, name := range writtenMembers(t) {
			if seen[name] {
				out = append(out, at+": two members are written as "+name+", one of them of an embedded structure")
			}
			seen[name] = true
		}
		for f := range t.Fields() {
			if embedded := embeddedStruct(f); embedded != nil {
				out = append(out, unwrittenShapes(embedded, at)...)
				continue
			}
			out = append(out, unwrittenShapes(f.Type, at+"."+f.Name)...)
		}
		return out
	}
	return []string{at + ": no schema for " + t.String()}
}

// writtenMembers are the JSON names of t's members, those of the structures it embeds included.
func writtenMembers(t reflect.Type) []string {
	var out []string
	for f := range t.Fields() {
		if embedded := embeddedStruct(f); embedded != nil {
			out = append(out, writtenMembers(embedded)...)
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		out = append(out, name)
	}
	return out
}

// An embedded structure's members are described inline, as they are written: a fund record's view
// embeds FundRecordRef v1, a credit note's CreditNoteRef v1. A member of the embedded structure
// keeps its required "id" when the structure is a list element; a contest of names is refused by
// TestResponseSchemasDescribeWhatIsWritten.
func TestWireSchemaDescribesAnEmbeddedStructureInline(t *testing.T) {
	type Ref struct {
		RefID  string
		Amount string
		By     kernel.ActorRef
	}
	type view struct {
		Ref
		CheckedAt time.Time
	}
	b, err := json.Marshal(wire(view{Ref: Ref{RefID: "r"}, CheckedAt: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)}))
	if err != nil || string(b) != `{"ref_id":"r","by":{},"checked_at":"2026-12-15T00:00:00.000000Z"}` {
		t.Fatalf("a view that embeds is written as %s (%v)", b, err)
	}
	schema := wireSchemaOf(reflect.TypeFor[view]())
	props := schema["properties"].(map[string]any)
	names := slices.Sorted(maps.Keys(props))
	if !slices.Equal(names, []string{"amount", "by", "checked_at", "ref_id"}) || schema["required"] != nil {
		t.Errorf("the schema names %v and requires %v", names, schema["required"])
	}
	if problems := unwrittenShapes(taggedType(reflect.TypeFor[view]()), ""); problems != nil {
		t.Errorf("a view that embeds: %v", problems)
	}
	type contest struct {
		Ref
		Amount string
	}
	if problems := unwrittenShapes(taggedType(reflect.TypeFor[contest]()), ""); len(problems) != 1 {
		t.Errorf("a member named as one of the embedded structure's: %v", problems)
	}
}

// A structure that is a member by value is written even when it holds nothing, so its schema
// requires no member; a list element and a member behind a pointer are absent when they hold
// nothing and keep their required "id". The request schema (schemaOf) is not changed by this.
func TestWireSchemaRequiresNothingOfAStructureWrittenByValue(t *testing.T) {
	type view struct {
		ViewID string
		By     kernel.ActorRef
		Ref    *kernel.ActorRef
		Refs   []kernel.ActorRef
		Nested struct{ By kernel.ActorRef }
	}
	b, err := json.Marshal(wire(view{ViewID: "v"}))
	if err != nil || string(b) != `{"view_id":"v","by":{},"nested":{"by":{}}}` {
		t.Fatalf("an empty view is written as %s (%v)", b, err)
	}
	props := wireSchemaOf(reflect.TypeFor[view]())["properties"].(map[string]any)
	required := func(s any) []string {
		r, _ := s.(map[string]any)["required"].([]string)
		return r
	}
	if r := required(props["by"]); r != nil {
		t.Errorf("by, written as {}, requires %v", r)
	}
	if r := required(props["nested"].(map[string]any)["properties"].(map[string]any)["by"]); r != nil {
		t.Errorf("nested.by, written as {}, requires %v", r)
	}
	if r := required(props["ref"]); !slices.Equal(r, []string{"id"}) {
		t.Errorf("ref, absent when nil, requires %v", r)
	}
	if r := required(props["refs"].(map[string]any)["items"]); !slices.Equal(r, []string{"id"}) {
		t.Errorf("an element of refs requires %v", r)
	}
	if r := required(schemaOf(taggedType(reflect.TypeFor[view]()))["properties"].(map[string]any)["by"]); !slices.Equal(r, []string{"id"}) {
		t.Errorf("a request's by requires %v", r)
	}
}

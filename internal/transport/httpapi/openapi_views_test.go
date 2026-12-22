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
// as encoding/json writes it: a type that encodes itself, a kind the generator has no schema for, an embedded structure one of whose members has
// the name of another member beside it (encoding/json then writes the shallower one or neither;
// the generator describes an embedded structure's members inline and settles no such contest), and
// an embedding that is not a structure by value: an embedded pointer to a structure writes nothing
// when it is nil, an embedded named scalar is written as a member named after its type, which no
// schema names. No structure with a response schema may hold one. A map of strings is described as
// any value, which is loose and not wrong.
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
		// The embeddings are judged on the structure as the api package declares it: the tagged copy cannot hold some
		// of the shapes refused here.
		problems := unembeddable(types[path], "", map[reflect.Type]bool{})
		if problems == nil {
			problems = unwrittenShapes(taggedType(types[path]), "")
		}
		for _, problem := range problems {
			t.Errorf("%s: %s", path, problem)
		}
	}
}

// unembeddable returns the embedded members of t, at any depth, that are not structures by value.
func unembeddable(t reflect.Type, at string, seen map[reflect.Type]bool) []string {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice:
		return unembeddable(t.Elem(), at, seen)
	case reflect.Struct:
		if seen[t] || t == reflect.TypeFor[time.Time]() {
			return nil
		}
		seen[t] = true
		var out []string
		for f := range t.Fields() {
			if f.Anonymous && embeddedStruct(f) == nil {
				out = append(out, at+"."+f.Name+": an embedded "+f.Type.String()+" is not a structure by value")
				continue
			}
			out = append(out, unembeddable(f.Type, at+"."+f.Name, seen)...)
		}
		return out
	}
	return nil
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
			return nil // Base64 text, described as such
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
	// Embeddings the generator does not describe are refused where they are declared, however deep.
	type Code string
	type byPointer struct {
		*Ref
		CheckedAt time.Time
	}
	type scalar struct {
		Code
		Amount string
	}
	type deep struct {
		Items []struct{ Inner *scalar }
	}
	type clock struct {
		time.Time
		Amount string
	}
	for name, typ := range map[string]reflect.Type{"a pointer": reflect.TypeFor[byPointer](), "a named scalar": reflect.TypeFor[scalar](),
		"a named scalar in a list's element": reflect.TypeFor[deep](), "a time": reflect.TypeFor[clock]()} {
		if problems := unembeddable(typ, "", map[reflect.Type]bool{}); len(problems) != 1 {
			t.Errorf("a view that embeds %s: %v", name, problems)
		}
	}
	if problems := unembeddable(reflect.TypeFor[view](), "", map[reflect.Type]bool{}); problems != nil {
		t.Errorf("a view that embeds a structure by value: %v", problems)
	}
}

// A read that never writes some members of the structure it shares with other reads leaves them out of its schema
// (neverWritten): every path names a member of the read's view, and the schema no longer names it.
func TestNeverWrittenMembersAreLeftOutOfTheirReadsSchemas(t *testing.T) {
	for path, members := range neverWritten {
		view, ok := apiViews[path]
		if !ok {
			t.Errorf("%s has no view", path)
			continue
		}
		for _, member := range members {
			schema := wireSchemaOf(view)
			if !leaveOut(schema, member) {
				t.Errorf("%s: its view does not name %s", path, member)
			}
			if leaveOut(schema, member) {
				t.Errorf("%s: %s is still named after it was left out", path, member)
			}
		}
	}
	schema := wireSchemaOf(reflect.TypeFor[struct {
		Lines []struct {
			Source struct{ DeliveryID, LineID string }
		}
		Note string
	}]())
	if !leaveOut(schema, "lines[].source.delivery_id") || leaveOut(schema, "lines[]") || leaveOut(schema, "lines.source") || leaveOut(schema, "notes") {
		t.Fatal("a path names a member, through a list's elements with []")
	}
	source := schema["properties"].(map[string]any)["lines"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)["source"].(map[string]any)
	if names := slices.Sorted(maps.Keys(source["properties"].(map[string]any))); !slices.Equal(names, []string{"line_id"}) {
		t.Errorf("after leaving out the delivery the source names %v", names)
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

// A text member of a closed set of values states the set in its schema: the api structure names it with an enum
// tag, which the tagged copy keeps. The certificate list's not_intact_kind is one.
func TestWireSchemaStatesAClosedSetOfValues(t *testing.T) {
	type view struct {
		Kind  string   `enum:"a,b"`
		Kinds []string `enum:"a,b"`
		Other string
		Count int `enum:"1,2"` // only a text member states a set
	}
	props := wireSchemaOf(reflect.TypeFor[view]())["properties"].(map[string]any)
	if got, _ := props["kind"].(map[string]any)["enum"].([]string); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("kind states %v", props["kind"])
	}
	if got, _ := props["kinds"].(map[string]any)["items"].(map[string]any)["enum"].([]string); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("kinds states %v", props["kinds"])
	}
	if props["other"].(map[string]any)["enum"] != nil || props["count"].(map[string]any)["enum"] != nil {
		t.Errorf("other %v, count %v", props["other"], props["count"])
	}
	if b, err := json.Marshal(wire(view{Kind: "a"})); err != nil || string(b) != `{"kind":"a","count":0}` {
		t.Errorf("the view is written as %s (%v)", b, err)
	}
	page := wireSchemaOf(listRoutes[cnxCertificates].page)
	entry := page["properties"].(map[string]any)["certificates"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	if got, _ := entry["not_intact_kind"].(map[string]any)["enum"].([]string); !slices.Equal(got, []string{"no_revision", "revision_mismatch", "unreadable"}) {
		t.Errorf("a certificate entry's not_intact_kind states %v", entry["not_intact_kind"])
	}
}

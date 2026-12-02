package httpapi

import (
	"encoding"
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// A read's 200 schema is generated from the structure the handler writes through wire, so the
// names agree by construction. What can still differ is a shape the generator does not describe
// as encoding/json writes it: an embedded structure (written inline, described not at all), bytes
// (written as Base64, described as a list), a type that encodes itself, a kind the generator has
// no schema for. No structure with a response schema may hold one. A map of strings is described
// as any value, which is loose and not wrong.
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
		for f := range t.Fields() {
			if f.Anonymous {
				out = append(out, at+"."+f.Name+": an embedded structure is written inline")
				continue
			}
			out = append(out, unwrittenShapes(f.Type, at+"."+f.Name)...)
		}
		return out
	}
	return []string{at + ": no schema for " + t.String()}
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

package httpapi

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// everyContext is a configuration that serves every context the transport knows, each by a stand-in
// that must not be reached.
func everyContext() Config {
	return Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: struct{ INQ }{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, QLT: struct{ QLT }{}, STL: struct{ STL }{},
		CNX: struct{ CNX }{}, FUL: struct{ FUL }{}, STK: struct{ STK }{}, MFG: struct{ MFG }{}, CLM: struct{ CLM }{}, ICO: struct{ ICO }{},
		CRM: struct{ CRM }{}, TSK: struct{ TSK }{}, AI: struct{ AI }{}, EXT: struct{ EXT }{},
		Verifier: tokens{"Bearer good": alice}, Clock: application.Clock(fixedClock{})}
}

// Every command of every context can be reconciled (contract 06, 动作对账): a person whose connection
// broke while a command ran can learn whether it was committed, whichever command it was. The walk
// goes over the registry the command route serves, so a command added without a ledger identity for
// the reconciliation fails here. The route is there (a body it cannot read is refused as a body, not
// as an unknown route) and the OpenAPI document states it beside the command.
func TestEveryCommandCanBeReconciled(t *testing.T) {
	cfg := everyContext()
	contexts := registry(cfg)
	// A context is a member of Config with an audit trail of its own and an Auditor for what the
	// transport refuses; Accounts keeps the platform's trail and takes no command.
	var served int
	for f := range reflect.TypeFor[Config]().Fields() {
		if f.Type.Kind() != reflect.Interface {
			continue
		}
		if _, ok := f.Type.MethodByName("AuditRejected"); !ok {
			continue
		}
		served++
		if reflect.ValueOf(cfg).FieldByIndex(f.Index).IsNil() {
			t.Errorf("context %s has no stand-in here, so its commands are not walked", f.Name)
		}
	}
	if served != len(contexts) || served < 22 {
		t.Fatalf("the transport is configured with %d contexts and its registry has %d: %v", served, len(contexts), slices.Sorted(maps.Keys(contexts)))
	}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	commands := 0
	for bc, set := range contexts {
		if set.bc != bc || len(set.commands) == 0 {
			t.Errorf("context %s: %d commands under the name %q", bc, len(set.commands), set.bc)
		}
		for name := range set.commands {
			commands++
			route := "/api/brant/v1/" + bc + "/commands/" + name
			if !set.reconcilable(name) {
				t.Errorf("%s/%s cannot be reconciled: its command type needs the context's Command marker and the context a Reconciler", bc, name)
				continue
			}
			if a := call(t, h, "POST", route+"/reconcile", "Bearer good", `{}`); a.status != http.StatusBadRequest || a.body["code"] != kernel.CodeUnsupportedContract {
				t.Errorf("%s: the reconcile route answers %d %v to an empty envelope", route, a.status, a.body)
			}
			if doc.Paths[route]["post"] == nil || doc.Paths[route+"/reconcile"]["post"] == nil {
				t.Errorf("%s: the OpenAPI document does not state the command or its reconciliation", route)
			}
		}
	}
	if commands < 200 {
		t.Fatalf("the walk saw %d commands only", commands)
	}
}

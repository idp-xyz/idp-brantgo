package httpapi

import (
	"reflect"
	"slices"
	"testing"

	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// The values a list's filter takes are the ones its rows hold. A status that a context adds to only one of them would
// be refused as a filter, or be an answer that the schema of the answer refuses.
func TestAListsFilterAndItsRowsStateTheSameSet(t *testing.T) {
	compared := 0
	for path, l := range listRoutes {
		page := wireSchemaOf(l.page)["properties"].(map[string]any)
		for filter, values := range l.enums {
			for _, member := range page {
				rows, _ := member.(map[string]any)["items"].(map[string]any)
				props, _ := rows["properties"].(map[string]any)
				held, _ := props[filter].(map[string]any)
				if held["type"] != "string" {
					continue // the page has no such list, its rows no such member, or the filter asks something of them
				}
				compared++
				stated, _ := held["enum"].([]string)
				if !slices.Equal(slices.Sorted(slices.Values(stated)), slices.Sorted(slices.Values(values))) {
					t.Errorf("%s: the filter %s takes %v, and its rows hold %v", path, filter, values, stated)
				}
			}
		}
	}
	if compared < 40 {
		t.Fatalf("%d filters compared with their rows", compared)
	}
}

// A member a command takes states its set in its contract tag, and the answers that hold the member state that set too.
func TestAnAnswerStatesTheSetOfItsCommand(t *testing.T) {
	delivery := wireSchemaOf(reflect.TypeFor[trdapi.Delivery]())["properties"].(map[string]any)
	if got := delivery["kind"].(map[string]any)["enum"]; !reflect.DeepEqual(got, []string{"fixed", "lead_time"}) {
		t.Fatalf("a delivery's kind states %v", got)
	}
	if got, stated := delivery["time_zone"].(map[string]any)["enum"]; stated {
		t.Fatalf("a time zone, which no contract closes, states %v", got)
	}
}

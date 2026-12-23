// wordgen writes internal/foundation/tenantexit/words_gen.json from the design data of the master archive: the Chinese
// names of the bounded contexts, aggregates and terms, with which the export of a tenant describes its tables and columns
// (schema.json, README.txt). Run it with `make words` after the archive files change; the package's test fails while the
// generated file is stale.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The archive files this tool reads, relative to the repository, and the file it writes.
const (
	ContextMap = "docs/03_STRATEGIC_DDD/01_IDP_Brant_Strategic_Context_Map_V0.1_Draft.json"
	Language   = "docs/02_UBIQUITOUS_LANGUAGE/01_IDP_Brant_Ubiquitous_Language_V0.1_Draft.json"
	Tactical   = "docs/05_TACTICAL_DDD/02_IDP_Brant_Tactical_DDD_Candidate_V0.1.json"
	Target     = "internal/foundation/tenantexit/words_gen.json"
)

// Words is the generated file: what a schema holds, by schema, and what a name means, by context and name as tables and
// columns are named ("trd.sales_order").
type Words struct {
	Schemas map[string]string `json:"schemas"`
	Names   map[string]string `json:"names"`
}

func main() {
	root := flag.String("root", ".", "the repository")
	flag.Parse()
	out, err := Generate(*root)
	if err == nil {
		err = os.WriteFile(filepath.Join(*root, Target), out, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "wordgen:", err)
		os.Exit(1)
	}
}

// Generate returns the generated file for the archive in root.
func Generate(root string) ([]byte, error) {
	var m struct {
		Contexts []struct {
			ID, Name, Role string
		}
		PlatformProviders []struct {
			Name, Schema string
		}
	}
	var language struct {
		Terms []struct {
			Context, En, Cn, Definition string
		}
	}
	var tactical struct {
		Contexts []struct {
			ID         string
			Aggregates []struct {
				Name, Cn string
				Entities []string
			}
		}
	}
	for path, into := range map[string]any{ContextMap: &m, Language: &language, Tactical: &tactical} {
		raw, err := os.ReadFile(filepath.Join(root, path))
		if err == nil {
			err = json.Unmarshal(raw, into)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	w := Words{Schemas: map[string]string{}, Names: map[string]string{}}
	for _, c := range m.Contexts {
		w.Schemas["brant_"+strings.ToLower(c.ID)] = c.Name + "：" + c.Role
	}
	for _, p := range m.PlatformProviders {
		w.Schemas[p.Schema] = p.Name
	}
	for _, c := range tactical.Contexts {
		for _, a := range c.Aggregates {
			for _, e := range a.Entities {
				w.Names[strings.ToLower(c.ID)+"."+snake(e)] = a.Cn + "（" + e + "）"
			}
		}
		for _, a := range c.Aggregates {
			w.Names[strings.ToLower(c.ID)+"."+snake(a.Name)] = a.Cn
		}
	}
	for _, t := range language.Terms {
		w.Names[strings.ToLower(t.Context)+"."+snake(t.En)] = t.Cn + "：" + t.Definition
	}
	out, err := json.MarshalIndent(w, "", "  ")
	return append(out, '\n'), err
}

var (
	other    = regexp.MustCompile(`[^A-Za-z0-9]+`)
	boundary = regexp.MustCompile(`([a-z0-9])([A-Z])|([A-Z])([A-Z][a-z])`)
)

// snake writes a name of the design data as a table or column is named: QuoteApproval is quote_approval.
func snake(name string) string {
	return strings.ToLower(boundary.ReplaceAllString(other.ReplaceAllString(name, "_"), "${1}${3}_${2}${4}"))
}

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// secrets is every token, password and code the drill saw, and the names of its people. None of them may stand in
// a log or in the report.
type secrets struct {
	mu   sync.Mutex
	kept []secret
}

type secret struct{ what, value string }

func (s *secrets) add(what, value string) {
	if value == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kept = append(s.kept, secret{what, value})
}

// random makes a secret for this run and remembers it.
func (s *secrets) random(what string) string {
	v := random()
	s.add(what, v)
	return v
}

// token remembers a token and, of a JWT, the claims and the signature apart: a log that cuts a token short would
// still show one of them. The header is the same for every token of a key and gives nothing away.
func (s *secrets) token(what, raw string) {
	s.add(what, raw)
	if parts := strings.Split(raw, "."); len(parts) == 3 {
		s.add(what+" (claims)", parts[1])
		s.add(what+" (signature)", parts[2])
	}
}

func (s *secrets) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.kept)
}

// find looks for every secret in files and says what stands where, never the value.
func (s *secrets) find(files []string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		for _, k := range s.kept {
			if bytes.Contains(raw, []byte(k.value)) {
				found = append(found, k.what+" in "+filepath.Base(f))
			}
		}
	}
	return found, nil
}

package bootstrap

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai/adapters/model/openaicompat"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// brant-worker -agent's model choice: the scripted model from a script file (the default and the
// only one in CI) or the OpenAI-compatible adapter (decision E-4); both are free unless a price list is named.
func TestNewModel(t *testing.T) {
	m, p, err := NewModel(ModelConfig{Script: []byte(`[{"content":"done"}]`)})
	if err != nil || p.Provider != "scripted" || p.Model != "scripted-q01-v1" || !p.Free() || m == nil {
		t.Fatalf("%+v %v", p, err)
	}
	if _, _, err = NewModel(ModelConfig{Kind: ModelScripted, Script: []byte(`{}`)}); err == nil {
		t.Fatal("a broken script")
	}
	m, p, err = NewModel(ModelConfig{Kind: ModelOpenAICompat, BaseURL: "http://127.0.0.1:8080", APIKey: "secret-key-value"})
	if err != nil || p.Provider != "openaicompat" || p.Model != "qwen3.8-flash-next-iq3_xxs" || !p.Free() {
		t.Fatalf("%+v %v", p, err)
	}
	if c, ok := m.(*openaicompat.Client); !ok || strings.Contains(c.String(), "secret-key-value") {
		t.Fatalf("%v", m)
	}
	if _, _, err = NewModel(ModelConfig{Kind: "claude"}); err == nil {
		t.Fatal("an unknown kind")
	}
	if _, _, err = NewModel(ModelConfig{Kind: ModelOpenAICompat, BaseURL: "file:///x"}); err == nil {
		t.Fatal("a bad base URL")
	}
}

// A service that charges is called at its price list only: the free profile refuses OpenAI's own hosts, and
// the price list refuses a model it is not the price of.
func TestNewModelOfAServiceThatCharges(t *testing.T) {
	open := func(base, name, profile string) (executionevidence.ModelProfile, error) {
		_, p, err := NewModel(ModelConfig{Kind: ModelOpenAICompat, BaseURL: base, Name: name, Profile: profile})
		return p, err
	}
	p, err := open("https://api.openai.com/v1", "gpt-5.5-2026-04-23", "openai.gpt-5.5.v1")
	if err != nil || p.Validate() != nil || p.ProfileID != "openai.gpt-5.5.v1" || p.Provider != "openai" || p.Model != "gpt-5.5-2026-04-23" || p.Free() {
		t.Fatalf("%+v %v", p, err)
	}
	usd, err := kernel.NewCurrency("USD", 2)
	if err != nil {
		t.Fatal(err)
	}
	// 100,000 x 5.00 + 4,000 x 30.00 per million = 0.62
	if m, err := p.Cost(usd, 100_000, 4_000); err != nil || m.Amount() != "0.62" {
		t.Fatalf("%v %v", m, err)
	}
	if m, err := p.Reservation(usd); err != nil || m.Amount() != "0.25" {
		t.Fatalf("%v %v", m, err)
	}
	for _, c := range [][3]string{
		{"https://api.openai.com/v1", "gpt-5.5", ""},
		{"https://api.openai.com/v1", "gpt-5.5", "strata.local.v1"},
		{"https://EU.API.OpenAI.com./v1", "gpt-5.5", ""},
		{"https://api.openai.com/v1", "gpt-5.5-pro", "openai.gpt-5.5.v1"},
		{"https://api.openai.com/v1", "", "openai.gpt-5.5.v1"},
		{"https://api.openai.com/v1", "gpt-5.5", "openai.gpt-6.v1"},
	} {
		if _, err := open(c[0], c[1], c[2]); err == nil {
			t.Errorf("%q accepted", c)
		}
	}
	if p, err := open("http://127.0.0.1:8080", "", "strata.local.v1"); err != nil || !p.Free() {
		t.Fatalf("%+v %v", p, err)
	}
	if _, _, err := NewModel(ModelConfig{Script: []byte(`[{"content":"done"}]`), Profile: "openai.gpt-5.5.v1"}); err == nil {
		t.Fatal("the scripted model took a price list")
	}
}

func TestParseScopes(t *testing.T) {
	s, err := ParseScopes("t.1/c.1, t.1/c.2")
	if err != nil || len(s) != 2 || s[1].Company != "c.2" {
		t.Fatalf("%v %v", s, err)
	}
	for _, bad := range []string{"", "t.1", "t.1/", "/c", "t 1/c"} {
		if _, err := ParseScopes(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

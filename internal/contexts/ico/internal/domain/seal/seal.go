// Package seal is what two companies of one group say to each other: a message in canonical JSON, sealed with its
// SHA-256 by the company that says it (S8-02, ICO-INV-002). Both companies derive the state of what they share from
// the same sealed messages with the same code, so neither can hold another content than the other.
package seal

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Contract is the form of a message; a message of another form is not read.
const Contract = "brant.ico-message/0.1.0"

// ErrForm is why a content is not read: it is not exactly what New writes, or its act is not of its kind.
var ErrForm = errors.New("ico: not a sealed message")

// Message is one act of company From for company To, the Sequence-th of From to To. Body is the act of Kind on object
// ObjectID.
type Message struct {
	Contract string          `json:"contract"`
	ID       string          `json:"message_id"`
	Tenant   string          `json:"tenant_id"`
	From     string          `json:"from_company_id"`
	To       string          `json:"to_company_id"`
	Sequence int64           `json:"sequence"`
	Kind     string          `json:"kind"`
	ObjectID string          `json:"object_id"`
	By       Actor           `json:"sealed_by"`
	At       time.Time       `json:"sealed_at"`
	Body     json.RawMessage `json:"body"`
}

// Actor is who acted in the company that sealed the message.
type Actor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Stamp is who acted when, in which company.
type Stamp struct {
	Company string
	By      kernel.ActorRef
	At      time.Time
}

// Stamp returns who sealed m.
func (m Message) Stamp() Stamp {
	return Stamp{Company: m.From, By: kernel.ActorRef{Kind: kernel.ActorKind(m.By.Kind), ID: m.By.ID}, At: kernel.Instant(m.At)}
}

// Currency is a currency with its minor units, as both companies count it.
type Currency struct {
	Code       string `json:"code"`
	MinorUnits int    `json:"minor_units"`
}

// CurrencyOf returns c as a message states it.
func CurrencyOf(c kernel.Currency) Currency {
	return Currency{Code: c.Code(), MinorUnits: c.MinorUnits()}
}

// Kernel returns c as the kernel counts with it.
func (c Currency) Kernel() (kernel.Currency, error) { return kernel.NewCurrency(c.Code, c.MinorUnits) }

// Canonical returns v in canonical JSON: the members in the order of its Go type, without white space or HTML
// escapes.
func Canonical(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// Hash returns the SHA-256 of content in lower-case hexadecimal.
func Hash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// HashOf returns the SHA-256 of v in canonical JSON.
func HashOf(v any) (string, error) {
	b, err := Canonical(v)
	return Hash(b), err
}

// New returns the message that says body, with its content and the content's SHA-256.
func New(m Message, body any) (sealed Message, content, sha string, err error) {
	raw, err := Canonical(body)
	if err != nil {
		return Message{}, "", "", err
	}
	m.Contract, m.At, m.Body = Contract, kernel.Instant(m.At), raw
	b, err := Canonical(m)
	return m, string(b), Hash(b), err
}

// Open reads a message from content. It refuses a content that is not exactly what New wrote.
func Open(content string) (Message, error) {
	var m Message
	if err := strict([]byte(content), &m); err != nil {
		return Message{}, err
	}
	if b, err := Canonical(m); err != nil || m.Contract != Contract || string(b) != content {
		return Message{}, fmt.Errorf("%w in the form %s", ErrForm, Contract)
	}
	return m, nil
}

// Body reads the act of m.
func Body[T any](m Message) (T, error) {
	var v T
	err := strict(m.Body, &v)
	return v, err
}

func strict(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %w", ErrForm, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: more than one JSON value", ErrForm)
	}
	return nil
}

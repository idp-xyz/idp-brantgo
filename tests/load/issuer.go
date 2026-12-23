package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// issuer is a local OpenID Connect issuer on loopback: discovery, a JWKS with one RSA key, and a
// signer for RFC 9068 access tokens carrying Brant's claims (brant_tenant, brant_company,
// brant_actor_kind). No real identity provider is connected before the B0 pilot gate; the tests of
// internal/bootstrap use the same shape.
type issuer struct {
	url    string
	srv    *http.Server
	signer jose.Signer

	mu     sync.Mutex
	tokens map[string]cachedToken
}

type cachedToken struct {
	raw     string
	renewAt time.Time
}

// tokenLifetime is how long an access token is valid; a client renews it at half its lifetime,
// as an OAuth client reuses its token instead of asking for one per request.
const tokenLifetime = 15 * time.Minute

func newIssuer() (*issuer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	is, err := newSigner("http://"+ln.Addr().String(), key)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": is.url, "jwks_uri": is.url + "/jwks"})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "load-key", Algorithm: "RS256", Use: "sig"}}})
	})
	is.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = is.srv.Serve(ln) }()
	return is, nil
}

// newSigner signs the tokens of the issuer at url.
func newSigner(url string, key *rsa.PrivateKey) (*issuer, error) {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("at+jwt").WithHeader("kid", "load-key"))
	if err != nil {
		return nil, err
	}
	return &issuer{url: url, signer: signer, tokens: map[string]cachedToken{}}, nil
}

// issuerWithKey signs for an issuer that others serve, with its key from a PEM file.
func issuerWithKey(url, path string) (*issuer, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("%s holds no PEM block", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s holds a %T, not an RSA key", path, parsed)
	}
	return newSigner(url, key)
}

func (is *issuer) close() {
	if is.srv != nil {
		_ = is.srv.Close()
	}
}

// token returns a valid access token for a human actor in tenant and company.
func (is *issuer) token(tenant, company, actor string) (string, error) {
	key := tenant + "\x00" + company + "\x00" + actor
	now := time.Now()
	is.mu.Lock()
	defer is.mu.Unlock()
	if c, ok := is.tokens[key]; ok && now.Before(c.renewAt) {
		return c.raw, nil
	}
	raw, err := jwt.Signed(is.signer).Claims(jwt.Claims{Issuer: is.url, Subject: actor, Audience: jwt.Audience{audience},
		Expiry: jwt.NewNumericDate(now.Add(tokenLifetime)), IssuedAt: jwt.NewNumericDate(now)}).
		Claims(map[string]any{"brant_tenant": tenant, "brant_company": company, "brant_actor_kind": "human"}).Serialize()
	if err != nil {
		return "", fmt.Errorf("sign a token for %s: %w", actor, err)
	}
	is.tokens[key] = cachedToken{raw: raw, renewAt: now.Add(tokenLifetime / 2)}
	return raw, nil
}

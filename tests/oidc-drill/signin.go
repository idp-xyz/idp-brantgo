package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"golang.org/x/net/html"
)

// tokens are what a sign-in or a renewal gives.
type tokens struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ID        string `json:"id_token"`
	ExpiresIn int    `json:"expires_in"`
	Scope     string `json:"scope"`
	Error     string `json:"error"`
	Reason    string `json:"error_description"`
}

// browser is one person's browser: it keeps the provider's cookies, so a second sign-in needs no password.
type browser struct {
	k   *keycloak
	jar *jar
	hc  *http.Client
}

func (k *keycloak) browser() *browser {
	j := &jar{kept: map[string]*http.Cookie{}}
	return &browser{k: k, jar: j, hc: &http.Client{Jar: j, Timeout: k.hc.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// jar keeps the cookies of one loopback host. Keycloak marks them Secure on http://127.0.0.1 too, as browsers
// take loopback for a secure origin; the standard library's jar does not.
type jar struct {
	mu   sync.Mutex
	kept map[string]*http.Cookie
}

func (j *jar) SetCookies(_ *url.URL, cookies []*http.Cookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, c := range cookies {
		if key := c.Path + ";" + c.Name; c.MaxAge < 0 || c.Value == "" {
			delete(j.kept, key)
		} else {
			j.kept[key] = c
		}
	}
}

func (j *jar) Cookies(u *url.URL) []*http.Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []*http.Cookie
	for _, c := range j.kept {
		if strings.HasPrefix(u.Path, c.Path) {
			out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	return out
}

// grant is what one sign-in asks for. The zero values of the optional fields are what brant-web asks.
type grant struct {
	realm, client, redirect, scope string
	// noPKCE, plain and implicit ask for what the client must not get.
	noPKCE, plain, implicit bool
}

// errPassword is the login page shown again after a password it did not take.
var errPassword = errors.New("the login page did not take the password")

// signIn asks the provider for a code on its login page and exchanges it. With cookies of an earlier sign-in the
// provider sends the code without asking.
func (b *browser) signIn(ctx context.Context, g grant, p person) (tokens, error) {
	verifier, state := random(), random()
	b.k.seen.add("PKCE verifier", verifier)
	q := url.Values{"response_type": {"code"}, "client_id": {g.client}, "redirect_uri": {g.redirect}, "scope": {g.scope}, "state": {state}, "nonce": {random()}}
	sum := sha256.Sum256([]byte(verifier))
	switch {
	case g.implicit:
		q.Set("response_type", "token")
	case g.plain:
		q.Set("code_challenge", verifier)
		q.Set("code_challenge_method", "plain")
	case !g.noPKCE:
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		q.Set("code_challenge_method", "S256")
	}
	page, next, err := b.open(ctx, http.MethodGet, b.k.issuer(g.realm)+"/protocol/openid-connect/auth?"+q.Encode(), nil)
	if err != nil {
		return tokens{}, err
	}
	if next == "" {
		action, err := loginForm(page)
		if err != nil {
			return tokens{}, err
		}
		if page, next, err = b.open(ctx, http.MethodPost, action, url.Values{"username": {p.username}, "password": {p.password}}); err != nil {
			return tokens{}, err
		}
		if next == "" {
			if _, err = loginForm(page); err == nil {
				return tokens{}, errPassword
			}
			return tokens{}, fmt.Errorf("after the password the provider asks for something else: %s", pageText(page))
		}
	}
	back, err := url.Parse(next)
	if err != nil || !strings.HasPrefix(next, g.redirect) {
		return tokens{}, fmt.Errorf("the provider sent the browser elsewhere: %s", strings.SplitN(next, "?", 2)[0])
	}
	answer := back.Query()
	if g.implicit {
		answer, _ = url.ParseQuery(back.Fragment)
	}
	if answer.Get("error") != "" {
		return tokens{}, fmt.Errorf("the provider refused: %s %s", answer.Get("error"), answer.Get("error_description"))
	}
	if answer.Get("state") != state {
		return tokens{}, errors.New("the answer carries another state")
	}
	code := answer.Get("code")
	b.k.seen.add("authorization code", code)
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {g.client}, "code": {code}, "redirect_uri": {g.redirect}}
	if !g.noPKCE {
		form.Set("code_verifier", verifier)
	}
	return b.k.token(ctx, g.realm, form)
}

// token asks the token endpoint and remembers what it gave.
func (k *keycloak) token(ctx context.Context, realm string, form url.Values) (tokens, error) {
	var t tokens
	status, err := k.form(ctx, k.issuer(realm)+"/protocol/openid-connect/token", form, &t)
	if err != nil {
		return t, err
	}
	k.seen.token("access token", t.Access)
	k.seen.token("ID token", t.ID)
	k.seen.token("refresh token", t.Refresh)
	if status != http.StatusOK {
		return t, fmt.Errorf("the provider refused: HTTP %d %s %s", status, t.Error, t.Reason)
	}
	return t, nil
}

// renew exchanges a refresh token, as the web workbench does while a page is open.
func (k *keycloak) renew(ctx context.Context, realm, client, refresh string) (tokens, error) {
	return k.token(ctx, realm, url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {refresh}})
}

// renewAsAnswered renews as many client libraries do: for the scope the provider's last answer named.
func (k *keycloak) renewAsAnswered(ctx context.Context, realm, client string, last tokens) (tokens, error) {
	return k.token(ctx, realm, url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {last.Refresh}, "scope": {last.Scope}})
}

// open sends the browser to address and returns the page, or where the provider sends it next. Redirects inside
// the provider are followed.
func (b *browser) open(ctx context.Context, method, address string, form url.Values) (page, next string, err error) {
	for range 10 {
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequestWithContext(ctx, method, address, body)
		if err != nil {
			return "", "", err
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		resp, err := b.hc.Do(req)
		if err != nil {
			return "", "", err
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if err != nil {
			return "", "", err
		}
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			if resp.StatusCode >= 400 {
				return "", "", fmt.Errorf("the provider's page answers HTTP %d: %s", resp.StatusCode, pageText(string(raw)))
			}
			return string(raw), "", nil
		}
		to, err := resp.Location()
		if err != nil {
			return "", "", err
		}
		if !strings.HasPrefix(to.String(), b.k.base+"/realms/") || strings.Contains(to.Path, "/account") {
			return "", to.String(), nil
		}
		method, address, form = http.MethodGet, to.String(), nil
	}
	return "", "", errors.New("the provider redirects without end")
}

// loginForm returns where the provider's login form posts to.
func loginForm(page string) (string, error) {
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return "", err
	}
	action := ""
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "form" {
			continue
		}
		if attr(n, "id") == "kc-form-login" {
			action = attr(n, "action")
		}
	}
	if action == "" {
		return "", fmt.Errorf("no login form on the page: %s", pageText(page))
	}
	return action, nil
}

// pageText is what a page says to a person, shortened: its title and Keycloak's message.
func pageText(page string) string {
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return "a page that is not HTML"
	}
	var out []string
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && (n.Data == "title" || attr(n, "id") == "kc-page-title" || attr(n, "id") == "kc-error-message" ||
			strings.Contains(attr(n, "class"), "alert__title")) {
			var text strings.Builder
			for c := range n.Descendants() {
				if c.Type == html.TextNode {
					text.WriteString(c.Data)
				}
			}
			out = append(out, strings.Join(strings.Fields(text.String()), " "))
		}
	}
	s := []rune(strings.Join(out, " / "))
	return string(s[:min(len(s), 200)])
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

// random is 256 bits for a password, a verifier or a state.
func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// part decodes the header (0) or the claims (1) of a JWT without checking it.
func part(token string, i int) map[string]any {
	var out map[string]any
	if parts := strings.Split(token, "."); len(parts) == 3 {
		if raw, err := base64.RawURLEncoding.DecodeString(parts[i]); err == nil {
			_ = json.Unmarshal(raw, &out)
		}
	}
	return out
}

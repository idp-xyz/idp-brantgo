package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What the runbook promises (ops/runbook-identity-provider.md) and the cases measure.
const (
	lifetime  = 5 * time.Minute  // of an access token, in the realm file
	leeway    = 60 * time.Second // Brant takes a token this long after its exp: clocks differ
	keyMaxAge = 5 * time.Minute  // a key the provider withdrew is known this long at most
	keyRetry  = 10 * time.Second // least time between two looks at the provider's keys
	slowest   = 3 * time.Second  // of a request while the provider hangs
	// long keeps the tokens of the cases about keys alive until these are through.
	long = 20 * time.Minute
)

const (
	companyA = "drill-hk"
	companyB = "drill-cn"
	aSource  = "/api/brant/v1/evd/sources/source.1"
)

// web is what the workbench asks the provider for.
func web(scope string) grant {
	return grant{realm: realmName, client: "brant-web", redirect: webURL + "/signin-callback", scope: scope}
}

// try records one case. fn says what it observed and measured, and returns an error when that is not what was
// expected.
func (d *drill) try(id, name, expected string, fn func() (observed, measured string, err error)) {
	c := caseResult{ID: id, Case: name, Expected: expected, Outcome: passed}
	var err error
	if c.Observed, c.Measured, err = fn(); err != nil {
		c.Outcome = failed
		c.Observed = strings.TrimPrefix(c.Observed+"; "+withoutQuery(err), "; ")
	}
	d.rep.add(c)
}

func (d *drill) leftOut(id, name, expected string) {
	d.rep.add(caseResult{ID: id, Case: name, Expected: expected, Outcome: notExecuted, Observed: "left out by -quick"})
}

// withoutQuery is an error's text without the query of the address it names: a query can carry a code.
func withoutQuery(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = strings.SplitN(ue.URL, "?", 2)[0]
	}
	return err.Error()
}

func (d *drill) cases(ctx context.Context) error {
	who, err := d.prepare(ctx)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	d.signIns(ctx, who)
	d.refusals(ctx, who)
	waiting := d.disabledPerson(ctx, who["leaver"])
	d.changes(ctx, who)
	d.keys(ctx, who["sales"])
	waiting()
	d.outage(ctx, who["sales"])
	return ctx.Err()
}

// prepare adds the companies with the runbook's script, the people at the provider and their permissions at Brant.
func (d *drill) prepare(ctx context.Context) (map[string]person, error) {
	for _, c := range []string{companyA, companyB} {
		if err := d.k.addCompany(ctx, d.cfg.script, c); err != nil {
			return nil, err
		}
	}
	d.seen.add("name of a person", personName)
	who := map[string]person{}
	for name, company := range map[string]string{"sales": companyA, "leaver": companyA, "mover": companyA, "guessed": companyA, "both": "", "one": ""} {
		p, err := d.k.addPerson(ctx, realmName, "drill-"+name, attributes(name+".1", d.tenant, company, "human"))
		if err != nil {
			return nil, err
		}
		who[name] = p
	}
	for _, r := range [][2]string{{"both", companyA}, {"both", companyB}, {"one", companyA}} {
		if err := d.k.giveRole(ctx, realmName, who[r[0]], "brant-company-"+r[1]); err != nil {
			return nil, err
		}
	}
	stranger, err := d.k.addPerson(ctx, otherRealm, "drill-stranger", attributes("sales.1", d.tenant, companyA, "human"))
	if err != nil {
		return nil, err
	}
	who["stranger"] = stranger
	for _, g := range [][3]string{{companyA, "sales.1", "source.register,evd.read,evd.audit"}, {companyA, "leaver.1", "evd.read"}, {companyA, "mover.1", "evd.read"},
		{companyA, "both.1", "evd.read"}, {companyA, "one.1", "evd.read"}, {companyB, "both.1", "evd.read"}, {companyB, "mover.1", "evd.read"}} {
		if err := d.grant(ctx, g[0], g[1], "human", g[2]); err != nil {
			return nil, err
		}
	}
	// The operator writes how colleagues know a person; that name may stand in no log.
	return who, d.b.admin(ctx, "name", "-tenant", d.tenant, "-company", companyA, "-actor", "sales.1", "-name", personName)
}

func (d *drill) grant(ctx context.Context, company, actor, kind, permissions string) error {
	return d.b.admin(ctx, "grant", "-tenant", d.tenant, "-company", company, "-actor", actor, "-kind", kind, "-permissions", permissions, "-data-scope", "company")
}

func (d *drill) signIns(ctx context.Context, who map[string]person) {
	desk := d.k.browser()
	var first, renewed tokens
	d.try("A1", "A person signs in on Keycloak's login page: authorization code with PKCE", "an access token of typ at+jwt for brant-api that names the person, "+
		"the tenant, the company and the kind, and tells no name or address; the ID token has the login name, which fills in the next login page", func() (string, string, error) {
		started := time.Now()
		var err error
		if first, err = desk.signIn(ctx, web("openid"), who["sales"]); err != nil {
			return "", "", err
		}
		took := time.Since(started)
		claims := part(first.Access, 1)
		names := slices.Sorted(maps.Keys(claims))
		observed := fmt.Sprintf("typ %v, alg %v, %d bytes, lives %d s; claims %s", part(first.Access, 0)["typ"], part(first.Access, 0)["alg"], len(first.Access),
			first.ExpiresIn, strings.Join(names, ", "))
		want := map[string]any{"iss": d.k.issuer(realmName), "aud": "brant-api", "brant_actor": "sales.1", "brant_tenant": d.tenant, "brant_company": companyA, "brant_actor_kind": "human"}
		for name, value := range want {
			if claims[name] != value {
				return observed, "", fmt.Errorf("claim %s is not what the administrator wrote", name)
			}
		}
		for _, personal := range []string{"name", "given_name", "family_name", "email", "preferred_username"} {
			if slices.Contains(names, personal) {
				return observed, "", fmt.Errorf("the access token carries %s", personal)
			}
		}
		if part(first.Access, 0)["typ"] != "at+jwt" || first.ExpiresIn != int(lifetime.Seconds()) || part(first.ID, 1)["preferred_username"] != who["sales"].username {
			return observed, "", errors.New("another typ or lifetime, or no login name in the ID token")
		}
		return observed, seconds(took), nil
	})
	d.try("A2", "The person writes and reads with it", "a command and a read are answered", func() (string, string, error) {
		wrote, err := d.b.register(ctx, first.Access, "source.1")
		if err != nil {
			return "", "", err
		}
		read, err := d.b.get(ctx, first.Access, aSource)
		if err != nil || wrote.status != http.StatusOK || read.status != http.StatusOK {
			return fmt.Sprintf("source.register %s, read %s", wrote, read), "", errors.Join(err, errors.New("not both answered"))
		}
		return "source.register HTTP 200, read HTTP 200", "", nil
	})
	d.try("A3", "The page stays open: the refresh token is exchanged for new tokens", "a new access token, which Brant takes, and a new refresh token", func() (string, string, error) {
		started := time.Now()
		var err error
		if renewed, err = d.k.renew(ctx, realmName, "brant-web", first.Refresh); err != nil {
			return "", "", err
		}
		took := time.Since(started)
		a, err := d.b.get(ctx, renewed.Access, aSource)
		if err != nil || a.status != http.StatusOK || renewed.Access == first.Access || renewed.Refresh == first.Refresh {
			return a.String(), "", errors.Join(err, errors.New("not renewed"))
		}
		return "renewed; Brant answers the new token with HTTP 200", seconds(took), nil
	})
	d.try("A4", "A refresh token that was used is used again, as a thief would", "refused, and the sign-in it belongs to ends; the person signs in again, in the same browser without the password",
		func() (string, string, error) {
			_, replay := d.k.renew(ctx, realmName, "brant-web", first.Refresh)
			if replay == nil {
				return "", "", errors.New("the used refresh token was taken again")
			}
			_, after := d.k.renew(ctx, realmName, "brant-web", renewed.Refresh)
			observed := "the replay: " + withoutQuery(replay)
			if after == nil {
				return observed, "", errors.New("the newer refresh token still works")
			}
			observed += "; the newer refresh token then: " + withoutQuery(after)
			if _, err := desk.signIn(ctx, web("openid"), person{}); err != nil {
				return observed, "", fmt.Errorf("the next sign-in in the same browser: %w", err)
			}
			return observed + "; the next sign-in in the same browser needs no password", "", nil
		})
	d.try("A5", "A person of two companies asks for one, then for the other; a person of one company asks for the other one",
		"the company asked for, one at a time; never a company the person has no role for, and Brant refuses a token without one", func() (string, string, error) {
			both, one := d.k.browser(), d.k.browser()
			var said []string
			for _, c := range []struct {
				b              *browser
				p              person
				ask, get, name string
				status         int
			}{
				{both, who["both"], companyA, companyA, "both", http.StatusOK}, {both, who["both"], companyB, companyB, "both", http.StatusOK},
				{one, who["one"], companyA, companyA, "one", http.StatusOK}, {one, who["one"], companyB, "", "one", http.StatusUnauthorized},
			} {
				t, err := c.b.signIn(ctx, web("openid brant-company-"+c.ask), c.p)
				if err != nil {
					return strings.Join(said, "; "), "", err
				}
				got, _ := part(t.Access, 1)["brant_company"].(string)
				a, err := d.b.get(ctx, t.Access, "/api/brant/v1/evd/sources")
				if err != nil {
					return strings.Join(said, "; "), "", err
				}
				said = append(said, fmt.Sprintf("%s.1 asks for %s: the token names %q, Brant %s", c.name, c.ask, got, a))
				if got != c.get || a.status != c.status {
					return strings.Join(said, "; "), "", errors.New("another company or answer than expected")
				}
			}
			return strings.Join(said, "; "), "", nil
		})
	d.try("A6", "A program of the company (client brant-integration, set up as the runbook says)", "a token of a system actor: it reads what it was granted and may not confirm anything",
		func() (string, string, error) { return d.machine(ctx) })
	d.try("A7", "Colleagues see the name of a person, which the operator wrote with brant-admin name", "a colleague of the company reads it beside the staff code; the other company does not",
		func() (string, string, error) {
			said := map[string]int{}
			for _, c := range []string{companyA, companyB} {
				t, err := d.k.browser().signIn(ctx, web("openid brant-company-"+c), who["both"])
				if err != nil {
					return "", "", err
				}
				a, err := d.b.get(ctx, t.Access, "/api/brant/v1/auth/names")
				if err != nil || a.status != http.StatusOK {
					return a.String(), "", errors.Join(err, errors.New("no names"))
				}
				names, _ := a.body["names"].([]any)
				for _, n := range names {
					m, _ := n.(map[string]any)
					if actor, _ := m["actor"].(map[string]any); actor["id"] == "sales.1" && m["name"] == personName {
						said[c]++
					}
				}
			}
			observed := fmt.Sprintf("read %d time in %s, %d times in %s", said[companyA], companyA, said[companyB], companyB)
			if said[companyA] != 1 || said[companyB] != 0 {
				return observed, "", errors.New("not as expected")
			}
			return observed, "", nil
		})
	d.try("A8", "A person of two companies keeps the page open: one renewal without a scope, as the workbench does it, and one for the scope of the last answer, as many libraries do",
		"both renewed tokens name the company of the sign-in", func() (string, string, error) {
			t, err := d.k.browser().signIn(ctx, web("openid brant-company-"+companyB), who["both"])
			if err != nil {
				return "", "", err
			}
			plain, err := d.k.renew(ctx, realmName, "brant-web", t.Refresh)
			if err != nil {
				return "", "", err
			}
			answered, err := d.k.renewAsAnswered(ctx, realmName, "brant-web", plain)
			if err != nil {
				return "", "", err
			}
			a, b := part(plain.Access, 1)["brant_company"], part(answered.Access, 1)["brant_company"]
			observed := fmt.Sprintf("without a scope: %v; for %q: %v", a, plain.Scope, b)
			if a != companyB || b != companyB {
				return observed, "", errors.New("the company is gone")
			}
			return observed, "", nil
		})
}

// machine sets up brant-integration the way the runbook tells and lets it call.
func (d *drill) machine(ctx context.Context) (string, string, error) {
	c, err := d.k.client(ctx, realmName, "brant-integration")
	if err != nil {
		return "", "", err
	}
	id, _ := c["id"].(string)
	secret, _ := c["secret"].(string)
	d.seen.add("secret of brant-integration", secret)
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {"brant-integration"}, "client_secret": {secret}}
	if _, err = d.k.token(ctx, realmName, form); err == nil {
		return "", "", errors.New("the client works although the realm file leaves it disabled")
	}
	c["enabled"] = true
	if _, err = d.k.admin(ctx, http.MethodPut, realmName+"/clients/"+id, c, nil); err != nil {
		return "", "", err
	}
	var account map[string]any
	if _, err = d.k.admin(ctx, http.MethodGet, realmName+"/clients/"+id+"/service-account-user", nil, &account); err != nil {
		return "", "", err
	}
	account["attributes"] = attributes("erp.sync", d.tenant, companyA, "system")
	if _, err = d.k.admin(ctx, http.MethodPut, realmName+"/users/"+account["id"].(string), account, nil); err != nil {
		return "", "", err
	}
	if err = d.grant(ctx, companyA, "erp.sync", "system", "pty.read,party.confirm"); err != nil {
		return "", "", err
	}
	t, err := d.k.token(ctx, realmName, form)
	if err != nil {
		return "", "", err
	}
	read, err := d.b.get(ctx, t.Access, "/api/brant/v1/pty/parties")
	if err != nil {
		return "", "", err
	}
	confirm, err := d.b.post(ctx, t.Access, "pty", "brant.pty/0.1.0", "party.confirm", map[string]any{"id": "party.1", "expected_version": 1, "evidence_ids": []string{"source.1"}})
	if err != nil {
		return "", "", err
	}
	observed := fmt.Sprintf("disabled until set up; then %v:%v reads: %s; party.confirm, although granted: %s", part(t.Access, 1)["brant_actor_kind"], part(t.Access, 1)["brant_actor"], read, confirm)
	if read.status != http.StatusOK || confirm.status != http.StatusForbidden {
		return observed, "", errors.New("not as expected")
	}
	return observed, "", nil
}

func (d *drill) refusals(ctx context.Context, who map[string]person) {
	desk := d.k.browser()
	good, err := desk.signIn(ctx, web("openid"), who["sales"])
	refuse := func(id, what, because string, token func() (string, error)) {
		d.try(id, what, "HTTP 401, and the log says: "+because, func() (string, string, error) {
			if err != nil {
				return "", "", err
			}
			t, err := token()
			if err != nil {
				return "", "", err
			}
			a, err := d.b.get(ctx, t, aSource)
			if err != nil {
				return "", "", err
			}
			said := d.b.reason(a.correlation)
			observed := a.String() + "; the log says: " + said
			if a.status != http.StatusUnauthorized || said != because {
				return observed, "", errors.New("not as expected")
			}
			return observed, "", nil
		})
	}
	ofClient := func(client string, edit func(map[string]any)) func() (string, error) {
		return func() (string, error) {
			if err := d.k.addClient(ctx, realmName, client, edit); err != nil {
				return "", err
			}
			g := web("openid")
			g.client = client
			t, err := desk.signIn(ctx, g, who["sales"])
			return t.Access, err
		}
	}
	refuse("B1", "A token the same provider made for another application", "audience mismatch", ofClient("drill-other-api", func(c map[string]any) {
		eachMapper(c, func(m map[string]any) bool {
			if m["protocolMapper"] == "oidc-audience-mapper" {
				m["config"].(map[string]any)["included.custom.audience"] = "another-api"
			}
			return true
		})
	}))
	refuse("B2", "The ID token in place of the access token", "token type not accepted", func() (string, error) { return good.ID, nil })
	refuse("B3", "A token of another realm of the same Keycloak, with the same claims", "unknown key ID", func() (string, error) {
		g := web("openid")
		g.realm = otherRealm
		t, err := d.k.browser().signIn(ctx, g, who["stranger"])
		return t.Access, err
	})
	refuse("B4", "The signature is altered by one character", "invalid signature", func() (string, error) {
		return d.forged("altered signature", altered(good.Access, 2)), nil
	})
	refuse("B5", "The claims are altered: another company under the old signature", "invalid signature", func() (string, error) {
		claims := part(good.Access, 1)
		claims["brant_company"] = companyB
		parts := strings.Split(good.Access, ".")
		return d.forged("altered claims", parts[0]+"."+encoded(claims)+"."+parts[2]), nil
	})
	refuse("B6", "alg: none", "signature algorithm not accepted", func() (string, error) {
		return d.forged("alg none", encoded(header(good.Access, "none"))+"."+strings.Split(good.Access, ".")[1]+"."), nil
	})
	refuse("B7", "HS256 with the provider's public key as the secret", "signature algorithm not accepted", func() (string, error) {
		var set struct {
			Keys []struct {
				Kid string   `json:"kid"`
				X5c []string `json:"x5c"`
			} `json:"keys"`
		}
		if _, err := d.k.call(ctx, http.MethodGet, d.k.issuer(realmName)+"/protocol/openid-connect/certs", "none", nil, &set); err != nil {
			return "", err
		}
		for _, k := range set.Keys {
			if k.Kid == part(good.Access, 0)["kid"] && len(k.X5c) > 0 {
				signed := encoded(header(good.Access, "HS256")) + "." + strings.Split(good.Access, ".")[1]
				mac := hmac.New(sha256.New, []byte(k.X5c[0]))
				mac.Write([]byte(signed))
				return d.forged("HS256", signed+"."+base64.RawURLEncoding.EncodeToString(mac.Sum(nil))), nil
			}
		}
		return "", errors.New("the key set does not hold the key of the token")
	})
	d.try("B8", "The token expired", "HTTP 401 from 60 s after its end on", func() (string, string, error) {
		if err := d.k.tokenLifetime(ctx, realmName, 5*time.Second); err != nil {
			return "", "", err
		}
		t, err := desk.signIn(ctx, web("openid"), who["sales"])
		if back := d.k.tokenLifetime(ctx, realmName, lifetime); err != nil || back != nil {
			return "", "", errors.Join(err, back)
		}
		ends := expiry(t.Access)
		a, _, err := d.until(ctx, t.Access, http.StatusUnauthorized, time.Second, leeway+15*time.Second)
		if err != nil {
			return a.String(), "", err
		}
		after, said := time.Since(ends), d.b.reason(a.correlation)
		if said != "token expired" || after > leeway+3*time.Second || after < leeway-2*time.Second {
			return a.String() + "; the log says: " + said, seconds(after) + " after exp", errors.New("not when expected")
		}
		return a.String() + "; the log says: " + said, seconds(after) + " after exp", nil
	})
	refuse("B9", "A token without the actor kind", "missing claim brant_actor_kind", ofClient("drill-no-kind", func(c map[string]any) {
		eachMapper(c, func(m map[string]any) bool { return m["name"] != "brant_actor_kind" })
	}))
	d.try("B10", "What the realm does not let the web client do", "no PKCE, plain PKCE, the implicit grant, the password grant, an address that is not registered and a token for months: each refused by Keycloak",
		func() (string, string, error) {
			var said []string
			for _, c := range []struct {
				name string
				edit func(*grant)
			}{
				{"without PKCE", func(g *grant) { g.noPKCE = true }}, {"plain PKCE", func(g *grant) { g.plain = true }}, {"implicit grant", func(g *grant) { g.implicit = true }},
				{"another address", func(g *grant) { g.redirect = "http://127.0.0.1:9/elsewhere" }}, {"offline_access", func(g *grant) { g.scope = "openid offline_access" }},
			} {
				g := web("openid")
				c.edit(&g)
				if _, err := desk.signIn(ctx, g, who["sales"]); err == nil {
					return strings.Join(said, "; "), "", errors.New(c.name + " was let through")
				} else {
					said = append(said, c.name+": "+withoutQuery(err))
				}
			}
			_, err := d.k.token(ctx, realmName, url.Values{"grant_type": {"password"}, "client_id": {"brant-web"}, "username": {who["sales"].username}, "password": {who["sales"].password}})
			if err == nil {
				return strings.Join(said, "; "), "", errors.New("the password grant was let through")
			}
			return strings.Join(append(said, "password grant: "+withoutQuery(err)), "; "), "", nil
		})
	d.try("B11", "A person changes their own staff code, company and kind in Keycloak's account pages", "Keycloak does not take it, and the next token says what the administrator wrote", func() (string, string, error) {
		account := d.k.issuer(realmName) + "/account/"
		t, err := desk.signIn(ctx, grant{realm: realmName, client: "account-console", redirect: account, scope: "openid"}, who["sales"])
		if err != nil {
			return "", "", err
		}
		var me map[string]any
		if _, err = d.k.call(ctx, http.MethodGet, account, t.Access, nil, &me); err != nil {
			return "", "", fmt.Errorf("the account pages do not open: %w", err)
		}
		me["attributes"] = attributes("boss.1", d.tenant, companyB, "system")
		answer := "the account pages answer as if it were saved"
		if _, err = d.k.call(ctx, http.MethodPost, account, t.Access, me, nil); err != nil {
			answer = "the account pages answer " + err.Error()
		}
		after, err := d.k.browser().signIn(ctx, web("openid"), who["sales"])
		if err != nil {
			return answer, "", err
		}
		claims := part(after.Access, 1)
		observed := fmt.Sprintf("%s; the next token: %v, %v, %v", answer, claims["brant_actor"], claims["brant_company"], claims["brant_actor_kind"])
		if claims["brant_actor"] != "sales.1" || claims["brant_company"] != companyA || claims["brant_actor_kind"] != "human" {
			return observed, "", errors.New("the change reached the token")
		}
		return observed, "", nil
	})
	d.try("B12", "Somebody guesses a password", "after 5 wrong ones the account takes none, not even the right one, for a minute", func() (string, string, error) {
		guess := who["guessed"]
		guess.password = "Wrong-guess-1"
		for range 5 {
			if _, err := d.k.browser().signIn(ctx, web("openid"), guess); !errors.Is(err, errPassword) {
				return "", "", fmt.Errorf("a wrong password: %w", err)
			}
		}
		locked := time.Now()
		if _, err := d.k.browser().signIn(ctx, web("openid"), who["guessed"]); !errors.Is(err, errPassword) {
			return "", "", errors.Join(errors.New("the right password is taken"), err)
		}
		if err := sleep(ctx, time.Until(locked.Add(61*time.Second))); err != nil {
			return "", "", err
		}
		if _, err := d.k.browser().signIn(ctx, web("openid"), who["guessed"]); err != nil {
			return "the right password was refused after 5 wrong ones", "", fmt.Errorf("a minute later: %w", err)
		}
		return "the right password was refused after 5 wrong ones, with the same words as a wrong one; a minute later it was taken", seconds(time.Since(locked)), nil
	})
}

// disabledPerson lets a person be disabled at the provider and watches the token they hold in the background, with
// the realm's real lifetime. The returned function waits for the end.
func (d *drill) disabledPerson(ctx context.Context, leaver person) func() {
	const name = "A person is disabled at the provider and nowhere else"
	const expected = "no new token at once; the token in hand works until it ends: 5 min and Brant's 60 s"
	if d.cfg.quick {
		d.leftOut("E1", name, expected)
		return func() {}
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		d.try("E1", name, expected, func() (string, string, error) {
			t, err := d.k.browser().signIn(ctx, web("openid"), leaver)
			if err != nil {
				return "", "", err
			}
			if err = d.k.changePerson(ctx, realmName, leaver, func(u map[string]any) { u["enabled"] = false }); err != nil {
				return "", "", err
			}
			disabled := time.Now()
			_, renewal := d.k.renew(ctx, realmName, "brant-web", t.Refresh)
			_, again := d.k.browser().signIn(ctx, web("openid"), leaver)
			if renewal == nil || again == nil {
				return "", "", errors.New("a disabled person still gets a token")
			}
			a, n, err := d.until(ctx, t.Access, http.StatusUnauthorized, 2*time.Second, lifetime+leeway+20*time.Second)
			took := time.Since(disabled)
			observed := fmt.Sprintf("renewal: %s; sign-in: %s; the token in hand was taken %d times, then %s: %s", withoutQuery(renewal), withoutQuery(again), n, a, d.b.reason(a.correlation))
			if err != nil || took > lifetime+leeway+5*time.Second {
				return observed, seconds(took), errors.Join(err, errors.New("longer than promised"))
			}
			return observed, seconds(took) + " after the person was disabled", nil
		})
	})
	return wg.Wait
}

func (d *drill) changes(ctx context.Context, who map[string]person) {
	desk := d.k.browser()
	sales, err := desk.signIn(ctx, web("openid"), who["sales"])
	d.try("E2", "The administrator signs a person out everywhere: a lost computer", "no renewal any more; the token in hand works until it ends, as in E1", func() (string, string, error) {
		lost, err := d.k.browser().signIn(ctx, web("openid"), who["mover"])
		if err != nil {
			return "", "", err
		}
		if _, err = d.k.admin(ctx, http.MethodPost, realmName+"/users/"+who["mover"].id+"/logout", nil, nil); err != nil {
			return "", "", err
		}
		_, renewal := d.k.renew(ctx, realmName, "brant-web", lost.Refresh)
		a, err := d.b.get(ctx, lost.Access, "/api/brant/v1/evd/sources")
		if err != nil || renewal == nil || a.status != http.StatusOK {
			return a.String(), "", errors.Join(err, errors.New("not as expected"))
		}
		return "renewal: " + withoutQuery(renewal) + "; the token in hand: " + a.String(), "", nil
	})
	d.try("E3", "The operator takes a permission away with brant-admin between two commands", "the second command is refused at once, with the same token; the audit trail shows both: the first with the authority epoch it was allowed under, the second refused, which has none",
		func() (string, string, error) {
			if err != nil {
				return "", "", err
			}
			before, err := d.b.register(ctx, sales.Access, "source.before")
			if err != nil || before.status != http.StatusOK {
				return before.String(), "", errors.Join(err, errors.New("the first command was not taken"))
			}
			if err = d.grant(ctx, companyA, "sales.1", "human", "evd.read,evd.audit"); err != nil {
				return "", "", err
			}
			taken := time.Now()
			after, err := d.b.register(ctx, sales.Access, "source.after")
			took := time.Since(taken)
			if err != nil {
				return "", "", err
			}
			first, second, err := d.trail(ctx, sales.Access)
			observed := fmt.Sprintf("the second command: %s; the audit trail: source.before %s; source.after %s", after, first, second)
			if err != nil || after.status != http.StatusForbidden || !strings.HasPrefix(first, "succeeded at epoch ") || second != "rejected PERMISSION_DENIED without an epoch" {
				return observed, "", errors.Join(err, errors.New("not as expected"))
			}
			return observed, seconds(took) + " after brant-admin ended", d.grant(ctx, companyA, "sales.1", "human", "source.register,evd.read,evd.audit")
		})
	d.try("E4", "The operator closes the account with brant-admin revoke", "every request is refused at once, with a token that has minutes to live, and works again after the next grant", func() (string, string, error) {
		t, err := d.k.browser().signIn(ctx, web("openid"), who["mover"])
		if err != nil {
			return "", "", err
		}
		if err = d.b.admin(ctx, "revoke", "-tenant", d.tenant, "-company", companyA, "-actor", "mover.1"); err != nil {
			return "", "", err
		}
		closed := time.Now()
		a, err := d.b.get(ctx, t.Access, "/api/brant/v1/evd/sources")
		took := time.Since(closed)
		if err != nil || a.status != http.StatusForbidden {
			return a.String(), "", errors.Join(err, errors.New("not refused"))
		}
		if err = d.grant(ctx, companyA, "mover.1", "human", "evd.read"); err != nil {
			return "", "", err
		}
		b, err := d.b.get(ctx, t.Access, "/api/brant/v1/evd/sources")
		if err != nil || b.status != http.StatusOK {
			return b.String(), "", errors.Join(err, errors.New("the new grant does not work"))
		}
		return a.String() + " with the same token; after the next grant " + b.String(), seconds(took) + " after brant-admin ended", nil
	})
	d.try("E5", "The administrator moves a person to another company at the provider", "the token in hand names the old company until it ends; the next renewal names the new one", func() (string, string, error) {
		t, err := d.k.browser().signIn(ctx, web("openid"), who["mover"])
		if err != nil {
			return "", "", err
		}
		if err = d.k.changePerson(ctx, realmName, who["mover"], func(u map[string]any) { u["attributes"] = attributes("mover.1", d.tenant, companyB, "human") }); err != nil {
			return "", "", err
		}
		n, err := d.k.renew(ctx, realmName, "brant-web", t.Refresh)
		if err != nil {
			return "", "", err
		}
		old, now := part(t.Access, 1)["brant_company"], part(n.Access, 1)["brant_company"]
		observed := fmt.Sprintf("the token in hand: %v; the next renewal: %v", old, now)
		if old != companyA || now != companyB {
			return observed, "", errors.New("not as expected")
		}
		return observed, "", nil
	})
}

// trail reads what the audit trail of EVD says of the two commands of E3.
func (d *drill) trail(ctx context.Context, token string) (first, second string, err error) {
	a, err := d.b.get(ctx, token, "/api/brant/v1/evd/audit?command=source.register&limit=20")
	if err != nil || a.status != http.StatusOK {
		return "", "", errors.Join(err, errors.New("the audit trail: "+a.String()))
	}
	entries, _ := a.body["entries"].([]any)
	for _, e := range entries {
		m, _ := e.(map[string]any)
		said := fmt.Sprint(m["outcome"])
		if code, _ := m["code"].(string); code != "" {
			said += " " + code
		}
		if epoch, ok := m["authority_epoch"].(float64); ok {
			said += " at epoch " + strconv.Itoa(int(epoch))
		} else {
			said += " without an epoch"
		}
		switch m["object_id"] {
		case "source.before":
			first = said
		case "source.after":
			second = said
		}
	}
	return first, second, nil
}

func (d *drill) keys(ctx context.Context, sales person) {
	desk := d.k.browser()
	lasting := func() error { return d.k.tokenLifetime(ctx, realmName, long) }
	d.try("C1", "Key rotation: the provider signs with a new key", "the first token of the new key is taken at once, without a restart", func() (string, string, error) {
		if err := errors.Join(lasting(), sleep(ctx, keyRetry+time.Second)); err != nil {
			return "", "", err
		}
		return d.rotated(ctx, desk, sales, 200, 0)
	})
	d.try("C2", "The same, just after somebody sent a token with an invented key: the provider was asked a moment ago", "taken within "+seconds(keyRetry), func() (string, string, error) {
		if err := sleep(ctx, keyRetry+time.Second); err != nil {
			return "", "", err
		}
		return d.rotated(ctx, desk, sales, 300, keyRetry)
	})
	const name, expected = "The provider withdraws a key and nobody shows a token of the new one", "tokens of the withdrawn key are refused within 5 min"
	if d.cfg.quick {
		d.leftOut("C3", name, expected)
	} else {
		d.try("C3", name, expected, func() (string, string, error) {
			held, err := desk.signIn(ctx, web("openid"), sales)
			if err != nil {
				return "", "", err
			}
			// The key set is as young as it can be when the key goes: the longest wait.
			if err = errors.Join(sleep(ctx, keyRetry+time.Second), d.inventedKey(ctx, held.Access)); err != nil {
				return "", "", err
			}
			if err = d.replaceKey(ctx, 300, 400); err != nil {
				return "", "", err
			}
			gone := time.Now()
			a, n, err := d.until(ctx, held.Access, http.StatusUnauthorized, time.Second, keyMaxAge+time.Minute)
			took := time.Since(gone)
			observed := fmt.Sprintf("taken %d more times, then %s: %s", n, a, d.b.reason(a.correlation))
			if err != nil || took > keyMaxAge+5*time.Second {
				return observed, seconds(took), errors.Join(err, errors.New("longer than promised"))
			}
			return observed, seconds(took) + " after the key was withdrawn", nil
		})
	}
	d.try("C4", "The provider withdraws a key and somebody shows a token of the new one", "tokens of the withdrawn key are refused from then on", func() (string, string, error) {
		if err := sleep(ctx, keyRetry+time.Second); err != nil {
			return "", "", err
		}
		held, err := desk.signIn(ctx, web("openid"), sales)
		if err != nil {
			return "", "", err
		}
		if a, err := d.b.get(ctx, held.Access, aSource); err != nil || a.status != http.StatusOK {
			return a.String(), "", errors.Join(err, errors.New("the token was not taken before"))
		}
		if err = errors.Join(sleep(ctx, keyRetry+time.Second), d.replaceKey(ctx, 400, 500)); err != nil {
			return "", "", err
		}
		other, err := d.k.browser().signIn(ctx, web("openid"), sales)
		if err != nil {
			return "", "", err
		}
		fresh, err := d.b.get(ctx, other.Access, aSource)
		if err != nil {
			return "", "", err
		}
		old, err := d.b.get(ctx, held.Access, aSource)
		observed := fmt.Sprintf("the new key's token: %s; the next request with the withdrawn key: %s: %s", fresh, old, d.b.reason(old.correlation))
		if err != nil || fresh.status != http.StatusOK || old.status != http.StatusUnauthorized {
			return observed, "", errors.Join(err, errors.New("not as expected"))
		}
		return observed, "", nil
	})
	if err := d.k.tokenLifetime(ctx, realmName, lifetime); err != nil {
		d.rep.add(caseResult{ID: "Z", Case: "Set the tokens' lifetime back", Expected: "done", Outcome: failed, Observed: withoutQuery(err)})
	}
}

// replaceKey adds a key of priority next, which signs from then on, and withdraws the one of priority old.
func (d *drill) replaceKey(ctx context.Context, old, next int) error {
	var keys []struct {
		ID     string              `json:"id"`
		Config map[string][]string `json:"config"`
	}
	if _, err := d.k.admin(ctx, http.MethodGet, realmName+"/components?type=org.keycloak.keys.KeyProvider", nil, &keys); err != nil {
		return err
	}
	if _, err := d.k.addKey(ctx, realmName, next); err != nil {
		return err
	}
	for _, k := range keys {
		if slices.Contains(k.Config["priority"], strconv.Itoa(old)) {
			return d.k.removeKey(ctx, realmName, k.ID)
		}
	}
	return nil // -quick: the key of the case that was left out
}

// rotated activates a new key and measures until Brant takes its first token.
func (d *drill) rotated(ctx context.Context, desk *browser, p person, priority int, within time.Duration) (string, string, error) {
	before, err := desk.signIn(ctx, web("openid"), p)
	if err != nil {
		return "", "", err
	}
	if within > 0 {
		if err = d.inventedKey(ctx, before.Access); err != nil {
			return "", "", err
		}
	}
	if _, err = d.k.addKey(ctx, realmName, priority); err != nil {
		return "", "", err
	}
	t, err := desk.signIn(ctx, web("openid"), p)
	if err != nil {
		return "", "", err
	}
	if part(t.Access, 0)["kid"] == part(before.Access, 0)["kid"] {
		return "", "", errors.New("the provider still signs with the old key")
	}
	first := time.Now()
	a, n, err := d.until(ctx, t.Access, http.StatusOK, 250*time.Millisecond, keyMaxAge+time.Minute)
	took := time.Since(first)
	observed := fmt.Sprintf("the new key's token was refused %d times, then %s", n, a)
	old, oldErr := d.b.get(ctx, before.Access, aSource)
	if err != nil || oldErr != nil || old.status != http.StatusOK || took > within+2*time.Second {
		return observed + "; the old key's: " + old.String(), seconds(took), errors.Join(err, oldErr, errors.New("not as expected"))
	}
	return observed + "; a token of the old key still works", seconds(took) + " after the first request", nil
}

// inventedKey sends a token that names a key nobody has: anybody can, without an account.
func (d *drill) inventedKey(ctx context.Context, token string) error {
	h := part(token, 0)
	h["kid"] = random()
	parts := strings.Split(token, ".")
	a, err := d.b.get(ctx, d.forged("invented key", encoded(h)+"."+parts[1]+"."+parts[2]), aSource)
	if err != nil {
		return err
	}
	if a.status != http.StatusUnauthorized {
		return errors.New("an invented key: " + a.String())
	}
	return nil
}

func (d *drill) outage(ctx context.Context, sales person) {
	var held, unseen tokens
	ready := func() error {
		err := errors.Join(d.k.tokenLifetime(ctx, realmName, long), sleep(ctx, keyRetry+time.Second))
		if err == nil {
			held, err = d.k.browser().signIn(ctx, web("openid"), sales)
		}
		if err == nil { // the key of this token must be one Brant knows before the provider goes away
			_, _, err = d.until(ctx, held.Access, http.StatusOK, 250*time.Millisecond, keyMaxAge+time.Minute)
		}
		return err
	}()
	const name, expected = "The provider hangs: it takes connections and answers nothing", "who holds a token of a known key works on past the 5 min after which Brant asks for the keys again, and no request waits longer than 3 s"
	if d.cfg.quick {
		d.leftOut("D1", name, expected)
	} else {
		d.try("D1", name, expected, func() (string, string, error) {
			if ready != nil {
				return "", "", ready
			}
			if _, err := d.k.docker(ctx, "pause", d.k.container); err != nil {
				return "", "", err
			}
			hung := time.Now()
			var worst time.Duration
			n := 0
			for time.Since(hung) < keyMaxAge+45*time.Second {
				a, err := d.b.get(ctx, held.Access, aSource)
				if err != nil || a.status != http.StatusOK {
					return fmt.Sprintf("after %s and %d requests: %s", seconds(time.Since(hung)), n, a), "", errors.Join(err, errors.New("refused"))
				}
				n, worst = n+1, max(worst, a.took)
				if err = sleep(ctx, 250*time.Millisecond); err != nil {
					return "", "", err
				}
			}
			observed := fmt.Sprintf("%d requests in %s, all answered", n, seconds(time.Since(hung)))
			_, err := d.k.docker(ctx, "unpause", d.k.container)
			if worst > slowest {
				err = errors.Join(err, errors.New("too slow"))
			}
			return observed, "slowest request " + seconds(worst), err
		})
	}
	// The key Brant must not have seen is made last: what Brant asked of the hanging provider is answered when
	// that one wakes. From here to the first request of D2 nobody asks Brant anything, so it asks for no keys.
	stopped := ready
	if stopped == nil {
		stopped = sleep(ctx, keyRetry+time.Second)
	}
	if stopped == nil {
		_, stopped = d.k.addKey(ctx, realmName, 600)
	}
	if stopped == nil {
		unseen, stopped = d.k.browser().signIn(ctx, web("openid"), sales)
	}
	if stopped == nil {
		_, stopped = d.k.docker(ctx, "stop", "-t", "20", d.k.container)
	}
	if stopped == nil {
		stopped = sleep(ctx, keyRetry+time.Second)
	}
	d.try("D2", "The provider is down, and somebody holds a token of a key Brant has not seen", "HTTP 503: Brant cannot tell, and says so; a known key works on", func() (string, string, error) {
		if stopped != nil {
			return "", "", stopped
		}
		a, err := d.b.get(ctx, unseen.Access, aSource)
		if err != nil {
			return "", "", err
		}
		b, err := d.b.get(ctx, held.Access, aSource)
		observed := fmt.Sprintf("the unseen key: %s; a known key: %s", a, b)
		if err != nil || a.status != http.StatusServiceUnavailable || b.status != http.StatusOK {
			return observed, "", errors.Join(err, errors.New("not as expected"))
		}
		return observed, seconds(a.took), nil
	})
	d.try("D3", "The provider is down, and somebody wants to sign in or renew", "neither is possible; the browser cannot open the login page", func() (string, string, error) {
		if stopped != nil {
			return "", "", stopped
		}
		_, page := d.k.browser().signIn(ctx, web("openid"), sales)
		_, renewal := d.k.renew(ctx, realmName, "brant-web", held.Refresh)
		if page == nil || renewal == nil {
			return "", "", errors.New("a provider that is down answered")
		}
		return "the login page: " + withoutQuery(page) + "; the renewal: " + withoutQuery(renewal), "", nil
	})
	d.try("D4", "The provider is down, and somebody restarts brant-api", "it does not start, and says why", func() (string, string, error) {
		if stopped != nil {
			return "", "", stopped
		}
		port, err := freePort()
		if err != nil {
			return "", "", err
		}
		cmd := d.b.command("brant-api", d.b.apiArgs("127.0.0.1:"+strconv.Itoa(port))...)
		started := time.Now()
		out, err := cmd.CombinedOutput()
		took := time.Since(started)
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if err == nil {
			return lines[len(lines)-1], "", errors.New("it started")
		}
		return "exit " + strconv.Itoa(cmd.ProcessState.ExitCode()) + ": " + lines[len(lines)-1], seconds(took), nil
	})
	d.try("D5", "The provider is back", "nobody has to sign in again: the renewal works, and so does the token of the unseen key", func() (string, string, error) {
		if stopped != nil {
			return "", "", stopped
		}
		started := time.Now()
		if _, err := d.k.docker(ctx, "start", d.k.container); err != nil {
			return "", "", err
		}
		if err := d.k.waitUp(ctx, 4*time.Minute); err != nil {
			return "", "", err
		}
		up := time.Since(started)
		renewed, err := d.k.renew(ctx, realmName, "brant-web", held.Refresh)
		if err != nil {
			return "", "", fmt.Errorf("the renewal: %w", err)
		}
		a, n, err := d.until(ctx, unseen.Access, http.StatusOK, 250*time.Millisecond, keyRetry+5*time.Second)
		if err != nil {
			return "renewed; the unseen key: " + a.String(), "", err
		}
		b, err := d.b.get(ctx, renewed.Access, aSource)
		if err != nil || b.status != http.StatusOK {
			return "the renewed token: " + b.String(), "", errors.Join(err, errors.New("not taken"))
		}
		return fmt.Sprintf("the renewal works; the unseen key's token was refused %d more times, then taken", n), "Keycloak answered " + seconds(up) + " after its start", nil
	})
}

// until asks with token every interval until the API answers want. It returns that answer and how many times the
// API said something else before, and gives up after limit.
func (d *drill) until(ctx context.Context, token string, want int, interval, limit time.Duration) (answer, int, error) {
	deadline := time.Now().Add(limit)
	for n := 0; ; n++ {
		a, err := d.b.get(ctx, token, aSource)
		if err != nil || a.status == want {
			return a, n, err
		}
		if time.Now().After(deadline) {
			return a, n, fmt.Errorf("still %s after %s", a, limit)
		}
		if err = sleep(ctx, interval); err != nil {
			return a, n, err
		}
	}
}

// forged remembers a token the drill made itself: it holds the claims of a true one.
func (d *drill) forged(what, token string) string {
	d.seen.token("forged token ("+what+")", token)
	return token
}

// altered changes one character in the middle of part i of a token; the last one can hold bits nobody reads.
func altered(token string, i int) string {
	parts := strings.Split(token, ".")
	at := len(parts[i]) / 2
	c := byte('A')
	if parts[i][at] == c {
		c = 'B'
	}
	parts[i] = parts[i][:at] + string(c) + parts[i][at+1:]
	return strings.Join(parts, ".")
}

func header(token, alg string) map[string]any {
	h := part(token, 0)
	h["alg"] = alg
	return h
}

func encoded(v any) string {
	raw, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func expiry(token string) time.Time {
	exp, _ := part(token, 1)["exp"].(float64)
	return time.Unix(int64(exp), 0)
}

// eachMapper keeps the claim mappers of a client for which keep says so; keep may change them.
func eachMapper(client map[string]any, keep func(map[string]any) bool) {
	mappers, _ := client["protocolMappers"].([]any)
	client["protocolMappers"] = slices.DeleteFunc(mappers, func(m any) bool { return !keep(m.(map[string]any)) })
}

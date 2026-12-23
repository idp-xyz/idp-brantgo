package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// realmName is the realm of deploy/keycloak/brant-realm.json, otherRealm a second one made from the same file:
// its tokens differ from the first one's in nothing but who issued them.
const (
	realmName  = "brant"
	otherRealm = "brant-other"
	adminUser  = "drill-admin"
)

// keycloak is the container the drill started, in production mode on loopback http.
type keycloak struct {
	container string
	base      string // http://127.0.0.1:<port>
	password  string // of adminUser in the realm master, made for this run
	seen      *secrets
	hc        *http.Client
}

// imageThere reports whether Docker answers and holds the image; the drill never pulls one.
func imageThere(ctx context.Context, image string) error {
	out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker image inspect %s: %w: %s", image, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// startKeycloak runs image with the realm file, and with the second realm, imported at its start. web is what
// the file's placeholder BRANT_WEB_URL becomes.
func startKeycloak(ctx context.Context, cfg config, seen *secrets, web string) (*keycloak, error) {
	imports := filepath.Join(cfg.out, "import")
	if err := writeRealms(cfg.realm, imports); err != nil {
		return nil, err
	}
	port := cfg.port
	if port == 0 {
		var err error
		if port, err = freePort(); err != nil {
			return nil, err
		}
	}
	k := &keycloak{container: cfg.container, base: "http://127.0.0.1:" + strconv.Itoa(port), password: seen.random("Keycloak administrator's password"),
		seen: seen, hc: &http.Client{Timeout: 20 * time.Second}}
	run := exec.CommandContext(ctx, "docker", "run", "-d", "--pull", "never", "--name", k.container, "-p", fmt.Sprintf("127.0.0.1:%d:8080", port),
		"-v", imports+":/opt/keycloak/data/import:ro", "-e", "BRANT_WEB_URL", "-e", "KC_BOOTSTRAP_ADMIN_USERNAME", "-e", "KC_BOOTSTRAP_ADMIN_PASSWORD",
		cfg.image, "start", "--import-realm", "--db=dev-file", "--http-enabled=true", "--hostname="+k.base)
	// By name only: a value on the command line would stand in the process list.
	run.Env = append(os.Environ(), "BRANT_WEB_URL="+web, "KC_BOOTSTRAP_ADMIN_USERNAME="+adminUser, "KC_BOOTSTRAP_ADMIN_PASSWORD="+k.password)
	if out, err := run.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("docker run: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return k, k.waitUp(ctx, 4*time.Minute)
}

// writeRealms puts the realm file and its copy under the other name into dir.
func writeRealms(file, dir string) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var realm map[string]any
	if err = json.Unmarshal(raw, &realm); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if realm["realm"] != realmName {
		return fmt.Errorf("%s names realm %v, not %s", file, realm["realm"], realmName)
	}
	realm["realm"] = otherRealm
	other, err := json.Marshal(realm)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, realmName+"-realm.json"), raw, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, otherRealm+"-realm.json"), other, 0o644)
}

func (k *keycloak) issuer(realm string) string { return k.base + "/realms/" + realm }

func (k *keycloak) waitUp(ctx context.Context, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.issuer(realmName)+"/.well-known/openid-configuration", nil)
		if err != nil {
			return err
		}
		if resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if err = sleep(ctx, 500*time.Millisecond); err != nil {
			return err
		}
	}
	return fmt.Errorf("keycloak did not serve realm %s within %s", realmName, limit)
}

func (k *keycloak) docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// remove deletes the container with the volume it may have, and keeps its log.
func (k *keycloak) remove(log string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "logs", k.container).CombinedOutput(); err == nil {
		_ = os.WriteFile(log, out, 0o600)
	}
	_, err := k.docker(ctx, "rm", "-f", "-v", k.container)
	return err
}

// admin calls Keycloak's administration API as its administrator; out may be nil. It returns the ID in the
// Location of what a POST created.
func (k *keycloak) admin(ctx context.Context, method, path string, body, out any) (string, error) {
	token, err := k.adminToken(ctx)
	if err != nil {
		return "", err
	}
	return k.call(ctx, method, k.base+"/admin/realms/"+path, token, body, out)
}

func (k *keycloak) adminToken(ctx context.Context) (string, error) {
	t, err := k.token(ctx, "master", url.Values{"grant_type": {"password"}, "client_id": {"admin-cli"}, "username": {adminUser}, "password": {k.password}})
	return t.Access, err
}

// version is Keycloak's own word on what it is.
func (k *keycloak) version(ctx context.Context) (string, error) {
	token, err := k.adminToken(ctx)
	if err != nil {
		return "", err
	}
	var info struct {
		SystemInfo struct {
			Version string `json:"version"`
		} `json:"systemInfo"`
	}
	_, err = k.call(ctx, http.MethodGet, k.base+"/admin/serverinfo", token, nil, &info)
	return info.SystemInfo.Version, err
}

// call sends JSON with a bearer token.
func (k *keycloak) call(ctx context.Context, method, address, token string, body, out any) (string, error) {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return "", err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, payload)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := k.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", &refusal{status: resp.StatusCode, body: strings.TrimSpace(string(raw))}
	}
	if out != nil {
		if err = json.Unmarshal(raw, out); err != nil {
			return "", fmt.Errorf("%s %s: %w", method, address, err)
		}
	}
	location := resp.Header.Get("Location")
	return location[strings.LastIndexByte(location, '/')+1:], nil
}

// refusal is Keycloak's answer to something it did not do.
type refusal struct {
	status int
	body   string
}

func (r *refusal) Error() string { return fmt.Sprintf("HTTP %d %s", r.status, r.body) }

// form posts a form to a token endpoint and decodes the JSON answer, whatever its status.
func (k *keycloak) form(ctx context.Context, address string, values url.Values, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(values.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := k.hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// personName is the name of everybody in the drill, at Keycloak and at Brant; it may stand in no log.
const personName = "演练甲 测试"

// person is somebody with an account in a realm.
type person struct {
	id, username, password string
}

// attributes are the four facts an administrator writes at the person.
func attributes(actor, tenant, company, kind string) map[string][]string {
	a := map[string][]string{"brant_actor": {actor}, "brant_tenant": {tenant}, "brant_actor_kind": {kind}}
	if company != "" {
		a["brant_company"] = []string{company}
	}
	return a
}

// addPerson creates an account with a password made for this run.
func (k *keycloak) addPerson(ctx context.Context, realm, username string, attrs map[string][]string) (person, error) {
	p := person{username: username, password: k.seen.random("password of " + username)}
	id, err := k.admin(ctx, http.MethodPost, realm+"/users", map[string]any{"username": username, "enabled": true,
		"firstName": "演练甲", "lastName": "测试", "attributes": attrs,
		"credentials": []map[string]any{{"type": "password", "value": p.password, "temporary": false}}}, nil)
	if err != nil {
		return p, fmt.Errorf("create %s: %w", username, err)
	}
	p.id = id
	return p, nil
}

// changePerson reads the account, lets change edit it and writes it back.
func (k *keycloak) changePerson(ctx context.Context, realm string, p person, change func(map[string]any)) error {
	var u map[string]any
	if _, err := k.admin(ctx, http.MethodGet, realm+"/users/"+p.id, nil, &u); err != nil {
		return err
	}
	change(u)
	_, err := k.admin(ctx, http.MethodPut, realm+"/users/"+p.id, u, nil)
	return err
}

// giveRole gives the person a realm role.
func (k *keycloak) giveRole(ctx context.Context, realm string, p person, role string) error {
	var r map[string]any
	if _, err := k.admin(ctx, http.MethodGet, realm+"/roles/"+url.PathEscape(role), nil, &r); err != nil {
		return err
	}
	_, err := k.admin(ctx, http.MethodPost, realm+"/users/"+p.id+"/role-mappings/realm", []any{r}, nil)
	return err
}

// tokenLifetime sets how long the realm's access tokens live from now on.
func (k *keycloak) tokenLifetime(ctx context.Context, realm string, d time.Duration) error {
	_, err := k.admin(ctx, http.MethodPut, realm, map[string]any{"accessTokenLifespan": int(d.Seconds())}, nil)
	return err
}

// addKey makes the realm a new RSA signing key that wins over every key of a lower priority, and returns the ID
// of its provider. The private key never leaves Keycloak.
func (k *keycloak) addKey(ctx context.Context, realm string, priority int) (string, error) {
	var r struct {
		ID string `json:"id"`
	}
	if _, err := k.admin(ctx, http.MethodGet, realm, nil, &r); err != nil {
		return "", err
	}
	return k.admin(ctx, http.MethodPost, realm+"/components", map[string]any{"name": "drill-" + strconv.Itoa(priority), "providerId": "rsa-generated",
		"providerType": "org.keycloak.keys.KeyProvider", "parentId": r.ID, "config": map[string][]string{"priority": {strconv.Itoa(priority)},
			"enabled": {"true"}, "active": {"true"}, "keySize": {"2048"}, "algorithm": {"RS256"}}}, nil)
}

func (k *keycloak) removeKey(ctx context.Context, realm, provider string) error {
	_, err := k.admin(ctx, http.MethodDelete, realm+"/components/"+provider, nil, nil)
	return err
}

// addClient creates another client of the realm like brant-web, changed by edit: the drill's way to tokens that
// lack one thing.
func (k *keycloak) addClient(ctx context.Context, realm, id string, edit func(map[string]any)) error {
	web, err := k.client(ctx, realm, "brant-web")
	if err != nil {
		return err
	}
	delete(web, "id")
	web["clientId"] = id
	edit(web)
	mappers, _ := web["protocolMappers"].([]any)
	for _, m := range mappers {
		delete(m.(map[string]any), "id")
	}
	_, err = k.admin(ctx, http.MethodPost, realm+"/clients", web, nil)
	return err
}

func (k *keycloak) client(ctx context.Context, realm, id string) (map[string]any, error) {
	var found []map[string]any
	if _, err := k.admin(ctx, http.MethodGet, realm+"/clients?clientId="+url.QueryEscape(id), nil, &found); err != nil {
		return nil, err
	}
	if len(found) != 1 {
		return nil, errors.New("realm " + realm + " has no client " + id)
	}
	return found[0], nil
}

// addCompany runs deploy/keycloak/add-company.sh inside the container, as the runbook has the operator do.
func (k *keycloak) addCompany(ctx context.Context, script, company string) error {
	login := exec.CommandContext(ctx, "docker", "exec", "-e", "KC_CLI_PASSWORD", k.container, "/opt/keycloak/bin/kcadm.sh", "config", "credentials",
		"--server", "http://localhost:8080", "--realm", "master", "--user", adminUser)
	login.Env = append(os.Environ(), "KC_CLI_PASSWORD="+k.password)
	if out, err := login.CombinedOutput(); err != nil {
		return fmt.Errorf("kcadm sign-in: %w: %s", err, strings.TrimSpace(string(out)))
	}
	f, err := os.Open(script)
	if err != nil {
		return err
	}
	defer f.Close()
	add := exec.CommandContext(ctx, "docker", "exec", "-i", k.container, "bash", "-s", "--", company)
	add.Stdin = f
	if out, err := add.CombinedOutput(); err != nil {
		return fmt.Errorf("add-company.sh %s: %w: %s", company, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

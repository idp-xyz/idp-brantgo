package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// target is an installation that runs already (deploy/compose): writes mode works in it over its own
// address instead of starting processes. scripts/dr-drill.sh lets the same people write before the
// installation is lost and after it was restored.
type target struct {
	url       string // its address, https://...
	ca        string // PEM file of the authority its certificate is from
	admin     string // the command that runs brant-admin in it
	issuer    string // the issuer of its identity provider
	issuerKey string // PEM file (PKCS #8) of the RSA key the provider publishes as load-key
}

func (t target) check(mode string) error {
	switch {
	case t == target{}:
		return nil
	case mode != "writes":
		return errors.New("-target is for writes mode")
	case t.url == "" || t.ca == "" || t.admin == "" || t.issuer == "" || t.issuerKey == "":
		return errors.New("-target needs -target-ca, -target-admin, -issuer and -issuer-key")
	}
	return nil
}

// attach provisions the run's tenant in the installation of -target and makes the client that works in it.
func (e *env) attach(ctx context.Context) error {
	t := e.cfg.target
	raw, err := os.ReadFile(t.ca)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return fmt.Errorf("%s holds no certificate", t.ca)
	}
	if e.is, err = issuerWithKey(t.issuer, t.issuerKey); err != nil {
		return err
	}
	command := strings.Fields(t.admin)
	if err = provision(e.cfg.tenant, func(args ...string) error {
		return admin(exec.CommandContext(ctx, command[0], append(command[1:len(command):len(command)], args...)...))
	}); err != nil {
		return err
	}
	e.c = e.client(t.url, &tls.Config{RootCAs: roots})
	return nil
}

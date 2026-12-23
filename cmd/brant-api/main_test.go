package main

import (
	"flag"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
)

func TestClaimFlags(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want bootstrap.ClaimNames
	}{
		"none keeps the defaults": {nil, bootstrap.ClaimNames{}},
		"each names its claim": {
			[]string{"-oidc-claim-actor", "staff_code", "-oidc-claim-tenant", "https://brant.example/tenant", "-oidc-claim-company=org", "-oidc-claim-actor-kind=kind"},
			bootstrap.ClaimNames{Actor: "staff_code", Tenant: "https://brant.example/tenant", Company: "org", ActorKind: "kind"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			fs := flag.NewFlagSet("brant-api", flag.ContinueOnError)
			got := claimFlags(fs)
			if err := fs.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			if *got != tc.want {
				t.Fatalf("claims %+v, want %+v", *got, tc.want)
			}
		})
	}
}

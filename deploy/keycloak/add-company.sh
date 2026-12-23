#!/usr/bin/env bash
# Adds one company of the tenant to the realm, for people who work in more than one: a realm role and an
# optional client scope of the same name, brant-company-<company ID>. A person who signs in and asks for
# the scope gets this company as the claim brant_company, but only with the role: without it Keycloak
# leaves the scope out, and its answer does not name it among the scopes it gave. It does name one it gave:
# many clients ask at a renewal for the scopes of the last answer, and would lose the company otherwise.
#
# It runs where Keycloak's own kcadm.sh is, after the administrator signed in there:
#
#   docker exec -it keycloak /opt/keycloak/bin/kcadm.sh config credentials --server http://localhost:8080 --realm master --user admin
#   docker exec -i keycloak bash -s -- hk-trading < deploy/keycloak/add-company.sh
#
# Then give the role to people or to a group, and leave the attribute brant_company of these people empty:
# with both, Keycloak does not say which of the two companies it writes.
set -euo pipefail
company=${1:?usage: add-company.sh <company ID>} realm=${BRANT_REALM:-brant} client=${BRANT_CLIENT:-brant-web}
[[ $company =~ ^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$ ]] || { echo "add-company: not a company ID: $company" >&2; exit 2; }
kc=${KCADM:-/opt/keycloak/bin/kcadm.sh} name=brant-company-$company

client_id=$("$kc" get clients -r "$realm" -q clientId="$client" --fields id --format csv --noquotes)
[ -n "$client_id" ] || { echo "add-company: realm $realm has no client $client" >&2; exit 1; }
"$kc" create roles -r "$realm" -s name="$name" -s description="IDP Brant: may work in company $company"
role=$("$kc" get "roles/$name" -r "$realm")
scope_id=$("$kc" create client-scopes -r "$realm" -i -f - <<JSON
{"name": "$name", "description": "IDP Brant: work in company $company; needs the role of the same name", "protocol": "openid-connect",
 "attributes": {"include.in.token.scope": "true", "display.on.consent.screen": "false"},
 "protocolMappers": [{"name": "brant_company", "protocol": "openid-connect", "protocolMapper": "oidc-hardcoded-claim-mapper", "consentRequired": false,
   "config": {"claim.name": "brant_company", "claim.value": "$company", "jsonType.label": "String", "access.token.claim": "true",
              "id.token.claim": "false", "userinfo.token.claim": "false", "introspection.token.claim": "true"}}]}
JSON
)
"$kc" create "client-scopes/$scope_id/scope-mappings/realm" -r "$realm" -b "[$role]"
"$kc" update "clients/$client_id/optional-client-scopes/$scope_id" -r "$realm"
echo "DONE company $company: role and optional scope $name of client $client in realm $realm"

# Runbook: Signing in with a company's identity provider

Operations runbook for the identity provider people sign in with: what it has to deliver for IDP Brant, how Keycloak is
set up for it, who does what first when a person joins, changes, leaves or loses a computer, how signing keys are
changed, what happens while the provider is down, and what is known of other products (WBS S8-03, first part).

> **Status.** Rehearsed on 2026-12-22 with Keycloak 26.8.2 on one development machine, over http on loopback, with
> Keycloak's own development database: by `make oidc-drill` (section 10) and with the web workbench in a browser. That
> is not a customer's provider. What depends on the customer's own (product, directory, second factor, network, TLS) is
> **NOT VERIFIED** until the list of section 9 was gone through there. Nothing of section 8 was tried.

## 1. Who decides what

- **The provider says who is calling**: the person's code, the tenant, the one company of this sign-in, and whether it is
  a person or a program. Brant takes these four from the signed access token and from nowhere else.
- **Brant says what the account may do**: roles, permissions and data scope, given with `brant-admin` for each company.
  Somebody the provider lets in and Brant does not know is refused everything (HTTP 403, PERMISSION_DENIED).
- So there are two switches, and they differ in speed. Brant's works **at once**, whatever token somebody holds. The
  provider's works when the token in hand ends: **5 minutes of the token and 60 seconds** Brant allows for clocks that
  differ.
- Brant never asks the provider about a person. It fetches the provider's public keys, and nothing else.

## 2. What any provider must deliver

| What | Exactly | Where it is set |
|---|---|---|
| Address | https; `<issuer>/.well-known/openid-configuration` states the same `issuer` to the letter, and no redirect. People's browsers and `brant-api` both reach it. Where `brant-api` cannot, give it the key set's own address, https as well | `-oidc-issuer`, `-oidc-jwks` |
| Keys | a JWKS, every key with a `kid`: RSA of 2048 to 4096 bits, P-256, P-384, P-521 or Ed25519 | — |
| Access token | a signed JWT, not an opaque string, of at most 8 KiB: `alg` RS256, PS256, ES256 or EdDSA, with a `kid` | — |
| `typ` in its header | `at+jwt` (RFC 9068). A product that writes `JWT` needs the flag; then only `aud` tells an access token from an ID token, so the next row matters all the more | `-oidc-token-types JWT` |
| `aud` | names Brant's API and **is not the client ID of the web workbench**, which is the audience of every ID token | `-oidc-audience` |
| `exp` | always; `iat` and `nbf` are checked when they are there. 60 s of difference between clocks are allowed: run NTP on both sides | — |
| Person's code | a claim of text, 1 to 64 letters, digits and `. _ : -`, a letter or digit first. **Unique in the tenant, never changed, never given to a second person, written by administrators only.** Brant's records name people by it for good | `-oidc-claim-actor`, default `sub` |
| Tenant | the same form, written by administrators only | `-oidc-claim-tenant`, default `brant_tenant` |
| Company | the same form; **one** per token. For people of several companies: a way to ask for one of them at the sign-in that the provider grants only to those who work there | `-oidc-claim-company`, default `brant_company` |
| Kind | exactly `human`, `ai` or `system`, written by administrators only. A token without it is refused, never guessed at: it decides who may confirm business facts | `-oidc-claim-actor-kind`, default `brant_actor_kind` |
| Web client | public (no secret), authorization code with PKCE S256 and nothing else; redirect address `https://<workbench>/signin-callback`, address after signing out `https://<workbench>/`, both exact; CORS for `https://<workbench>` at the token endpoint | `/brant-config.json` (section 3, step 6) |
| Refresh token | given to the web client and used once. Without one the workbench asks for a new sign-in when the token ends, beside the page, which stays | — |
| Life | access token 5 minutes; a session that ends after 2 hours without use and after 12 hours in any case | the provider |

**The person's code** is not a login name or an e-mail address: people marry and addresses are given on. It is not always
`sub` either. Keycloak's `sub` is a random UUID that is gone with the account; Entra ID's differs for every application. A
staff number is right. Colleagues read a name beside the code: `brant-admin` keeps it (section 4).

**How long a token should live.** A longer one carries people further through an outage of the provider, and gives
somebody disabled at the provider as much longer. The second does not matter where the first step of section 4 is kept.

**A session without use.** The workbench stops renewing when nobody has touched it for 15 minutes, so the provider's limit
means what it says. Somebody who comes back later than that signs in again in a window beside the page, which is as they
left it.

## 3. Keycloak, step by step

Shown for `https://login.example.test` (Keycloak) and `https://brant.example.test` (workbench). Rehearsed with 26.8.2.

1. **Keycloak itself**: its own PostgreSQL database, https, a fixed `--hostname`, two instances where an outage matters.
   Keycloak's guide "Configuring Keycloak for production" says how. This was not part of the rehearsal.
2. **The realm.** Keycloak reads `deploy/keycloak/brant-realm.json` at its start and fills in the workbench's address. It
   leaves a realm alone that is there already, so a later change is made in Keycloak itself.

   ```
   docker run ... -v "$PWD/deploy/keycloak/brant-realm.json:/opt/keycloak/data/import/brant-realm.json:ro" \
       -e BRANT_WEB_URL=https://brant.example.test quay.io/keycloak/keycloak:26.8.2 start --import-realm ...
   ```

   The file holds no secret and no person. It brings:
   - the client `brant-web` of the workbench, as section 2 asks, with the audience `brant-api`;
   - access tokens of 5 minutes, refresh tokens used once, sessions of 2 hours without use and 12 hours in any case;
   - the four attributes of a person, `brant_actor`, `brant_tenant`, `brant_company` and `brant_actor_kind`. The person sees
     them and cannot change them; the form refuses a person without a code, tenant or kind;
   - no registration, no password by mail (no mail server is set), passwords of 12 characters or more;
   - 5 wrong passwords in a row close an account for a minute, longer the next time, 15 minutes at most;
   - a log of sign-ins and of what administrators do, kept for 90 days (*Events*). It names people, and so does Keycloak's
     process log for every sign-in that failed, with the address it came from: keep both as personal data.
3. **A second factor.** The realm file asks for none. For people who approve, sign or pay, set one before real business:
   *Authentication → Required actions → Configure OTP → Set as default action* asks every new person for it at the first
   sign-in; for somebody who is there already, choose the same action under *Required user actions* of the person.
4. **Companies.** A person of one company has it in the attribute `brant_company`; nothing else is needed. When anybody works
   in two companies of the tenant, add each company once:

   ```
   docker exec -it keycloak /opt/keycloak/bin/kcadm.sh config credentials --server http://localhost:8080 --realm master --user admin
   docker exec -i keycloak bash -s -- hk-trading < deploy/keycloak/add-company.sh
   ```

   It makes the role `brant-company-hk-trading` and a scope of the same name that the workbench asks for. Without the role
   the token names no company, and Brant refuses it. Give the role to a person or to a group. **Leave the attribute
   `brant_company` empty for people who have such roles**: with both, Keycloak does not say which one it writes.
5. **`brant-api`**: `-oidc-issuer https://login.example.test/realms/brant -oidc-audience brant-api -oidc-claim-actor brant_actor`.
   Nothing else; the other claims have the default names. It fetches the keys at its start and does not start without them.
6. **The workbench** reads `/brant-config.json` beside the page. One build serves every customer:

   ```json
   {
     "sign_in": {
       "authority": "https://login.example.test/realms/brant",
       "client_id": "brant-web",
       "claims": { "actor": "brant_actor" },
       "tenant": "demo-group",
       "companies": [
         { "id": "cn-trading", "name": "示例贸易", "scope": "brant-company-cn-trading" },
         { "id": "hk-trading", "name": "示例香港", "scope": "brant-company-hk-trading" }
       ]
     }
   }
   ```

   Leave `companies` out when everybody works in one. A mistake in the file is named on the sign-in page. Where the web
   server sends a Content-Security-Policy, its `connect-src` allows the provider's address.
7. **A program that calls the API** (an ERP, a scheduler): enable the client `brant-integration`, give its service account
   the four attributes with `brant_actor_kind` = `system` and a code of its own, take the secret from *Credentials*, and grant
   it with `brant-admin grant -kind system`. It never confirms what only a person may, whatever it is granted. One client per
   program.
8. **Look at the first sign-in.** `brant-api` logs `request not authenticated` with the reason; section 7 says what to do.

## 4. People

The order matters: what opens a door comes last, what closes it comes first. `…` stands for `-tenant <tenant> -company <company>`.

| When | First | Then | From when |
|---|---|---|---|
| **Somebody joins** | At the provider, look for the code (*Users*, search by the attribute `brant_actor`): nobody may have it, disabled people included, and **Keycloak does not refuse it a second time**. Create the person with the attributes, or with the roles of several companies, and a password they change at the first sign-in | For each company: `brant-admin assign … -actor zhang.san -kind human -name 张三 -roles sales_clerk -data-scope own` | at once |
| **Another job** | `brant-admin assign` with **all** roles the person has from now on | — | with the next request; a form that is open already offers the new when it is opened again |
| **Another name** | `brant-admin name … -actor zhang.san -name 张三` | the name at the provider, if it is kept there | on pages loaded from then on. The code stays |
| **Another company** | `brant-admin assign` in the new company | the attribute or role at the provider, then `brant-admin revoke` in the old company | the old company answers nothing from then on. An open page says at its next renewal that the sign-in has ended; the person signs in again, without the password, and starts in the new company |
| **Somebody leaves** | **`brant-admin revoke … -actor zhang.san` in every company of theirs** | At the provider, switch *Enabled* off and *Sessions → Logout all sessions*. Do not delete the person: the code must not be given again | at once, also with the token in hand |
| **A computer or phone is lost** | **`brant-admin revoke` in every company of theirs** | At the provider: *Logout all sessions*, *Credentials → Reset password*, delete the lost phone's OTP credential. **Six minutes later** `brant-admin assign` with the same roles | at once. Opened earlier, the account would work again with the token on the lost computer |
| **A password is forgotten** | *Credentials → Reset password*, temporary | — | at once |
| **Somebody guesses a password** | Nothing has to be done. The account takes no sign-in for a minute or longer; who is signed in works on | *Temporarily locked* of the person lifts it by hand; *Events* shows where it came from | — |

- **Only disabled at the provider** is slower: no new sign-in and no renewal, but the token in hand works for up to
  6 minutes, for reading and for commands. Where nobody at hand can run `brant-admin`, do this first and call the operator.
- `revoke` closes the account in one company. Its roles stay recorded, `assign` or `grant` opens it again, and what the person
  did stays under their code and name.
- A command that is refused stands in the audit trail as PERMISSION_DENIED, without an authority epoch; one that was
  allowed names the epoch it was allowed under. So the trail shows on which side of the change a command was.
- `brant-admin` never prints a name. It stands in no event, no audit entry and no log; colleagues of the same company
  read it.

## 5. Changing the signing keys

`brant-api` fetches the key set again when a token names a key it does not know, but at most every 10 seconds, and in any
case every 5 minutes. It needs no restart.

- **As planned.** Keycloak's guide advises new keys every 3 to 6 months, and to delete an old one a month or two later.
  1. *Realm settings → Keys → Providers → Add provider → rsa-generated*, with a **lower** priority than the key that signs.
  2. Wait more than 5 minutes: every `brant-api` has it now.
  3. Raise its priority above the old one's. From here on it signs; tokens of the old key go on working.
  4. Delete the old key a month or two later.

  Without steps 1 and 2 it works as well, but when somebody sent an unknown key just before, the first tokens of the new
  key are refused for up to 10 seconds. The workbench may say 服务端不接受这次登录 meanwhile; that goes away by itself.
- **A key became known to somebody.** Add a new key of higher priority and delete the old one at once. Brant stops taking
  the old key as soon as it sees one token of the new key, within 5 minutes at the latest; a restart of `brant-api` does it
  now. Everybody's token in hand ends with it, and the workbench renews it.

## 6. The provider is down

| Who | What they see | When |
|---|---|---|
| Signed in, working | Nothing at first. When a renewal has failed twice, a line above the page: 暂时连不上登录服务, with the time until when the sign-in lasts | the line: at most 3.5 minutes after the outage began |
| Signed in, their token has ended | 登录已经到期，登录服务还连不上. Nothing can be read or sent. The page and what was typed into it stay as long as it is not loaded again | from 1.5 to 5 minutes after the outage began |
| Signing in | the browser cannot open the login page | from the first moment |
| Programs with a token | as people: it works until it ends | — |

1. **Do not restart `brant-api`.** It holds the keys and goes on with them, however long. Started anew it finds none and
   stops: `oidc: signing keys unavailable`.
2. Its log says once `identity provider's keys not fetched`, with the number of keys it goes on with, and once
   `identity provider's keys fetched again`.
3. HTTP 503 UNAVAILABLE for a token means: the provider signed it with a key that `brant-api` has not seen and cannot fetch
   now. The token may be good.
4. Tell people to leave their pages open. When the provider is back, a page goes on by itself within about a minute, or at
   once with 现在重试; in the rehearsal it did so after a provider that was gone and after one that hung. If a renewal was
   carried out and its answer got lost, the refresh token is spent: the page says that the sign-in has ended, and the
   person signs in again in a window beside it.

## 7. What the log says, and what to do

`brant-api` writes `request not authenticated` with `reason` and `correlation_id`; the workbench shows the same number under a
refusal. No token and no value of a claim stands there.

| Reason | What is wrong |
|---|---|
| `token type not accepted` | The product writes another `typ`: `-oidc-token-types`. From the workbench alone: it may have sent an ID token |
| `audience mismatch` | The access token is not made for Brant's API: the audience of the client or of the scope |
| `issuer mismatch` | Another realm or tenant, or an address that differs, often by a slash at its end |
| `missing claim …` | The person has no such attribute, the client does not write it into **access** tokens, or `-oidc-claim-…` names another. `brant_company`: the person asked for a company they have no role for |
| `claim … is not a string` | The product writes a list, for instance because the attribute may have several values |
| `claim … is not a valid identifier` | Letters, digits and `. _ : -` only, 64 at most |
| `claim … is not human, ai or system` | A typing mistake in the kind |
| `unknown key ID` | A key that was withdrawn, or somebody trying |
| `token expired`, `token not yet valid`, `token issued in the future` | One of them now and then: a page that was asleep. Many at once: the clocks |
| `signing keys unavailable` | Section 6; also a certificate `brant-api` does not trust or a redirect it does not follow |

To see what a token says, copy it from the browser's developer tools and take it apart **on your own machine**. Never paste
one into a web page: whoever has it is that person for some minutes.

```
read -rs TOKEN; jq -R 'split(".")[:2][] | gsub("-";"+") | gsub("_";"/") | @base64d | fromjson' <<< "$TOKEN"; unset TOKEN
```

## 8. Other products

From their public documentation, read on 2026-12-22. **Nothing here was tried: NOT VERIFIED.**

| | Microsoft Entra ID | Okta | Authing |
|---|---|---|---|
| `typ` | always `JWT` for its v1.0 and v2.0 access tokens: `-oidc-token-types JWT` | not documented; look at a token | not found |
| `aud` | the ID of the API's own app registration. **Register the API apart from the workbench**, otherwise an ID token has the same audience | set at a custom authorization server; needed for claims of one's own as well | not found |
| Person's code | not `sub` (differs for every application). `oid` never changes; `preferred_username` and `name` do, and Microsoft advises against deciding anything by them. A staff number: a directory extension attribute on the API's registration | `uid` is Okta's own ID; a staff number as a claim of the authorization server | a field of the user as a claim of a custom scope; described for ID tokens |
| Refresh token | with the scope `offline_access`. For a page in the browser it ends after 24 hours in all, so people sign in every day; a used one stays valid | with `offline_access`; rotation can be set, with 30 seconds of grace by default | with `offline_access` |
| Life of the access token | 60 to 90 minutes by default, 10 minutes at least by a policy: the first step of section 4 is not optional | 5 minutes at least, by an access policy | not found |
| One company per sign-in | not found | not found | not found |
| Straight to a connection | `domain_hint` | `idp` | not found |

- **DingTalk, WeCom and Feishu** have sign-in flows of their own, near to OAuth 2.0. Their pages describe a code and an
  exchange for the user's data, and none of an access token in JWT form for another party's API. They cannot be
  connected to Brant directly. A broker stands between: Keycloak with an extension for the product, Authing or a
  similar service. The broker issues the token and holds the four claims, and the workbench goes straight to the
  connection with `connection_parameter` (`kc_idp_hint` for Keycloak) and `connections`.
- Where a product cannot write a claim, or cannot offer one company at a time, the same broker is the way: the product
  proves who somebody is, and Keycloak with the realm of section 3 says the rest.

## 9. Before real business: with the customer's own provider

Go through this with the customer's administrator and write down date, version and result. Letters and numbers are the
drill's cases (section 10).

1. A person signs in on the workbench, reads and saves something (A1, A2). Take a token apart (section 7) and compare it with
   section 2, line by line.
2. The page stays open for longer than a token lives and still saves (A3, A8).
3. An ID token sent to the API is refused with 401 (B2), and so is a token of the same provider for another application (B1).
   The access token is answered with 200. This checks that `aud` and `typ` are right:

   ```
   read -rs TOKEN; curl -s -o /dev/null -w '%{http_code}\n' -H @- https://brant.example.test/api/brant/v1/auth/permissions <<< "Authorization: Bearer $TOKEN"; unset TOKEN
   ```
4. A person changes in their own account page whatever they can change; the next token names the same code, company and
   kind (B11).
5. A person of two companies asks for each; a person of one asks for the other and does not get in (A5).
6. The administrator disables a person: measure until when their token works (E1). The operator closes an account with
   `brant-admin revoke`: the next request is refused (E4).
7. The administrator changes the signing key as in section 5 (C1).
8. The provider's address is cut off from `brant-api`: work goes on (D1). Not on a working day.
9. Signing out ends the session at the provider as well: the next sign-in asks for the password.

## 10. What was measured

`make oidc-drill` starts Keycloak from the realm file and the built `brant-api`, signs in on Keycloak's own login page and
writes `report.json` and `summary.md` into `bin/oidc-drill/`. It takes about 16 minutes; `OIDC_DRILL_ARGS=-quick` leaves out what
has to be waited for. It never runs in CI and never pulls the image: there it reports NOT EXECUTED.

The last complete run on 2026-12-22, all 35 cases passed:

| What | Measured |
|---|---|
| A permission is taken away between two commands | refused with the same token, 75 ms after `brant-admin` ended |
| An account is closed | every request refused, 21 ms after `brant-admin` ended |
| A person is disabled at the provider only | their token was taken for another 359.9 s |
| An expired token | refused 60.6 s after its end |
| A new signing key | taken at once; after 9.8 s when somebody had sent an unknown key just before |
| A withdrawn key | refused after 299.9 s; at once after the first token of the new key |
| The provider hangs | 1318 requests in 345 s, all answered; the slowest took 2.0 s |
| The provider is gone, and `brant-api` is started | it ends after 50 ms and says why |

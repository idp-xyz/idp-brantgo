# Release checklist

What is run, seen and signed before a version of Brant goes to a customer. Copy this file for each release and fill it
in. It publishes nothing: no tag, no registry, no upload.

> **Status.** Draft of 2026-12-22. No release has been made with it and nobody has signed one. The commands exist and
> run; where a result needs something that is not here, the table says **NOT EXECUTED**. A step without its result is
> open: it is never written down as passed.

## 1. What is released

| | |
|---|---|
| Version | |
| Commit of `idp-brantgo`, and its CI run (`brant-ci` succeeded) | |
| Commit of `idp-brant-web` | |
| Contract (`BRANT_CONTRACT_SHA256`), the same as in the workbench's footer (its first 12 digits) and `src/api/contract.json` | |
| Migrations (`BRANT_MIGRATIONS`), and those since the last release | |
| SHA-256 of the package | |
| What it is released for: rows of the support matrix (`docs/09_IMPLEMENTATION_PLAN/16_IDP_Brant_R1_Release_Specification_and_G5_Package_V0.1.html`) | |

## 2. The regression

From a clean checkout of the commit, on a host that does nothing else. Every command says its result with its exit
status; keep the whole output, not the last line.

| # | Command | What it proves | What it does not |
|---|---|---|---|
| 1 | `CI=true make check` | Modules unchanged, format, vet, lint, unit tests, package rules | Anything with a database |
| 2 | `make db`, then `CI=true make integration SHARDS=4` | Every migration on an empty database, twice; persistence, tenants kept apart, permissions, repeated and simultaneous commands, on PostgreSQL 16. Nothing is skipped | Load; a real provider of anything |
| 3 | `CI=true make race SHARDS=4` | The same without data races in what the tests reach | |
| 4 | `make spike` | The two consistency decisions of the framework (ADR-BR-004, ADR-BR-011) | |
| 5 | `BRANT_PG_WAL_ARCHIVE=1 make db`, then `make drill` | Backup, restore to a moment and migration of an older database keep every fact | A second host |
| 6 | `make load LOAD_ARGS=-assert` | The targets of the release specification: reads P95 500 ms, commands 800 ms, events 5 s | Production capacity: it measures the host it runs on |
| 7 | `make ai-eval`, `make ai-eval-rehearsal` | The agent's rules with a scripted model; the code of the live suite with a fake service | The quality of a real model: neither asks one |
| 8 | `make ai-eval-live` | The same with the model that will be used. Needs `IDP_BRANT_MODEL_API_KEY`; without it the result is NOT EXECUTED, never a pass | |
| 9 | In `idp-brant-web`: `pnpm run check`; `node scripts/browser-pass.mjs` against a running system | Types, unit tests, build; every page opens in a real browser | |
| 10 | `go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./cmd/...`, with the Go that `go.mod` names (`GOTOOLCHAIN`) | No published vulnerability is in code the processes reach | The images' own packages and the workbench's modules: scan them with a tool of your own (NOT EXECUTED) |
| 11 | `make release VERSION=… WEB=…`, on two different machines | The package is this commit and nothing else: both machines name the same SHA-256 | Two machines: NOT EXECUTED, two builds on one machine are equal |
| 12 | `promtool check config` and `promtool test rules` on `deploy/monitoring/` (the image `prom/prometheus` has it) | The alerts fire when they should, also when nothing is reported at all | That somebody is woken |
| 13 | `BRANT_DR_PACKAGE=… scripts/dr-drill.sh run` | The package installs, runs, is lost and comes back from the store; what is lost and how long it takes; damage in the store is noticed | A second building, DNS, people |
| 14 | `ops/runbook-deploy.md`, section 4, on a restored copy of the customer's database | This upgrade works on this data, how long it takes, and that the way back works | |
| 15 | `make oidc-drill` (needs the Keycloak image on the machine; without it NOT EXECUTED, exit 3) | What Brant accepts from a real Keycloak and what it refuses; how long a withdrawn key, an outage and a closed account take to arrive | The customer's own provider: `ops/runbook-identity-provider.md`, section 9 |

**A result that is not "passed" is one of three things**, and each needs a name and a date beside it: repaired and run
again; accepted, with the reason and until when; or the release waits.

On 2026-12-22 step 10 found 23 published vulnerabilities in reach of the processes, most of them in the standard library
of Go 1.26.5. Go 1.26.12, `golang.org/x/net` v0.64.0, `golang.org/x/text` v0.44.0 and `go.opentelemetry.io/otel` v1.47.0
repaired all of them the same day: the step passes since. New ones are published every month, so it is run for each release.

## 3. Where the results go

- Into the archive (`docs/09_IMPLEMENTATION_PLAN/`), as its rules say: the date, the host and what ran beside, the
  commit, and what was not executed. Of the drill it is `facts.tsv` and the list `after-restore.txt` without names; of a
  live model run `summary.md` and `report.json`, never a trace.
- The package's SHA-256 goes to the customer by another way than the package. The package is not signed.
- Never into a result: a password, a key, a token, a customer's data.

## 4. What people sign

A signature says: I have seen this result, on this date, and stand for the decision. A name typed by a program is none.

| Who | What | What they look at |
|---|---|---|
| Owner | Scope and limits: what this version may be used for, and for whom | Section 1, the support matrix, the open points below |
| Owner | Service levels | `ops/support-and-sla-draft.md` with every proposal decided |
| Lead developer | The regression is complete; each deviation has its name | Section 2 |
| Operator of the installation | It can be installed, upgraded and recovered by the people who will do it | Their own run of `ops/runbook-deploy.md` and `ops/runbook-recovery.md` on their host |
| One person each from sales, purchasing, shipping and customs, finance | Their work can be done with it from beginning to end | Their own run on a copy with their data |
| Person responsible for data protection | What is stored, where, how long, who may see it | The stores of section 1, the backups, the model service if it is used |

## 5. Open before a first release

- The dependencies of section 2, step 10.
- The repository and `idp-platform-go` state no licence; the package says so (`licenses/`).
- The package is not signed. Who holds a key, and how a customer checks it, is not decided.
- The images are built on the customer's host from pinned bases, but pgBackRest's dependencies come from Alpine's
  repository as they are that day: two builds of the database's image may differ.
- Everything `ops/runbook-deploy.md` and `ops/runbook-recovery.md` list as NOT EXECUTED.

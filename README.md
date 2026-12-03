# IDP Brant · Go + DDD + Bento-Go · S1–S6 (S6-06 partial); apparel plugin S7-01 to S7-04 on main, DONE_CI; every human role reads the plugin's state; document numbers formed by the platform library and the backend of the numbering page on main; customer inquiries, sales orders and amendments numbered on a local branch, not on main, with one numbering rule per document type — publish rules for rfq, order and order_amendment before that release (archive V1.21, 2026-12-02); G5 simulated NO-GO

**IDP Brant is one product repository and one Go module. Business code will be organized by DDD bounded context; IDP-Bento-Go stays a separate repository referenced as a Go module version.**

- Product module: `go.idp.xyz/idp-brant` (candidate; the `go.idp.xyz` vanity host serves `idp-bento-go` and `idp-platform-go`, not this module).
- Framework module: `go.idp.xyz/idp-bento-go@v0.1.0-rc.2` (release candidate), resolved from its public repository.
- Platform library: `go.idp.xyz/idp-platform-go@v0.1.0-rc.1` (release candidate), resolved from its public repository. Its `numbering` package forms every document number (owner decision 2026-12-02, unit S7-10); only `internal/contexts/pol/internal/adapters/docnumber` imports it.
- Go `1.26.5` (`toolchain` directive); PostgreSQL 16.
- Repository: `github.com/idp-xyz/idp-brantgo`, public (moved from the personal account `idpxyz` to the `idp-xyz` organization on 2026-11-11; links under the old name redirect).
- The master archive (DDD, contracts, plans, gates, ADRs) lives in `docs/` and is published with the repository. `docs/00_START_HERE/00_INDEX.html` is its entry page.

M0 built the engineering baseline. S1 (master data and inquiry) is done: EVD, PTY with party screening, trading profiles, address roles and service roles, CAT with item-code mappings, INQ, POL (all eighteen configuration kinds and ConfigGuard) and the screening lists of reference data run on PostgreSQL 16 behind an HTTP API that accepts OIDC access tokens. Role templates with separation of duties are generated from the archive, and the candidate OpenAPI document is generated from the transport. `brant-cli foundation-demo` publishes a synthetic foundation. S2 (sourcing and costing) is done too: SUP supply conditions with SupplyConditionGuard v1, and CST costing contexts, measurements, deterministic scenario evaluation, frozen cost snapshots, source denial and AdoptabilityGuard v1; T02's 660.00 USD baseline freezes on PostgreSQL 16. S3 (quotes, acceptance, orders, purchase drafts) is done as well: TRD quotes freeze with the server calculation and a business hash, pass an independent review (with margin exceptions), are formalized with a number, document bytes and commit evidence, and become contracts when a verified acceptance arrives in time under the governing law's rule; sales orders activate after an independent review acknowledges every upstream risk and move through hashed revisions by amendment; PUR prepares purchase drafts from active order lines against a demand allocation. BRC-001 runs end to end over HTTP on PostgreSQL 16 (quote 960.00, order 960.00, purchase draft 600.00). S5 (the B0 pilot extension, run before S4 by the owner's decision) is done: four new contexts, QLT (inspections and quality releases by our own QC), STL (customer credit and CreditGuard, fund records and applications, order accounts and PaymentConditionGuard, settlement statements with business receivables and payables, credit notes, reversals and cross-currency applications, charges and the order operating result, opening balances), CNX (trade compliance and TradeComplianceGuard, export licences, customs declarations, purchase invoices, tax refund cases, certificates, document bundles and external reconciliation, all as manual paths) and FUL (shipments with the order fulfilment root, milestones, export lots, the commercial release, bookings, shipment documents and insurance); PUR purchase commitments, supplier direct deliveries and commitment changes; TRD activation and amendment behind STL's credit and CNX's trade compliance guards, and order ends and amendments on FUL's and PUR's facts; CAT declaration profiles; the Inbox dispatcher (S4-06a) carries order events to STL, CNX, PUR and FUL. BRC-001 runs over HTTP from the active order to shipment, documents, settlement, write-off and China materials (operating result 300.00 USD, 31.25 %). External professional systems are manual paths and credit, compliance, licence and tax data are synthetic; G3 and G4 are NO-GO (simulated review). The connection to a real identity provider is deferred to the B0 pilot gate. S4 (business tasks and AI-native operation) and the S5R revision round that ran inside it are done, with a partial live-model arm: TSK keeps business tasks (thirteen states, AI and manual control, goal verification against TRD's GoalReadiness v1, action executions with reconciliation, and the stop barrier), and `internal/ai` (schema `brant_ai`) holds the capability gateway, delegations, approval grants, budgets, the model-call ledger, the executor and agent runner, restricted file extraction with source locators, the EER adapter and the BIP port. The Q01 evaluation suite passes 70 of 70 scripted trials locally and in GitHub Actions; on the live model only the normal family ran (4 of 4), and 13 families, a real, redacted RFQ with a manual baseline (AN12) and the owner-operated trials did not. G2 is NO-GO by the owner's decision E-9 (simulated; the review was not held). The 47 S5R decisions are implemented by units R1–R13; S5R-11's reference-load target is unmeasured. The follow-up of 2026-11-20 (archive V1.10) is on the integration branch: R14 reads confirmed shipped quantity by commitment line (Context Map R82), and F2 refuses actor kind `ai` on every writing HTTP route. A full live run on 74743b8, `live-20261120T054323Z`, started all 70 trials and passed 15 (normal 5/5, ct14 5/5, the 2 an06 trials and the 3 an11 trials that ran to the end); 40 were not executed in substance because the model service refused or did not answer, and the run is not evidence that the other families passed. ADR-BR-IMP-003 is registered with simulated review SR-86. Unit L1 is merged (e9966e9, merge ad704e3): on the live suite a trial the model service did not let run is NOT EXECUTED, and the scripted-only families reads, feedback and an08 are NOT APPLICABLE, never a pass and never a failure. On 224ffcf the re-run `live-20261120T122849Z` finished: 45 trials, 35 passed, 0 not executed; seven families passed 5/5, and `an01` and `an03` failed 0/5. Together with `normal` 5/5 from `live-20261120T054323Z`, 8 of 10 live-applicable families are 5/5. (Erratum, 2026-12-01: these counts include the family `ct14`, which pauses its task before any model is asked and makes no model call, so its passes say nothing about the model. Setting it aside, `live-20261120T054323Z` passed 10 of 65 trials, not 15 of 70; `live-20261120T122849Z` passed 30 of 40, not 35 of 45, with six families at 5/5, not seven; and 7 of 9 live-applicable families are 5/5. No archived run is edited; the erratum is chapter 14 of the S4 execution report.) `an05` was left out of that finished run after `live-20261120T120042Z` stopped on `maxSteps: 1`. AN12 and the owner-operated trials are still not executed. G2 stays NO-GO (simulated).

The apparel industry plugin `industry.apparel` (WBS S7-01 to S7-04; design and what was built in `docs/05_TACTICAL_DDD/07_IDP_Brant_Apparel_Industry_Plugin_Detailed_Design_V0.1.html`) is built and on `main`; all four items are DONE_CI. S7-01 (the plugin platform `brant_ext`, the immutable `document_profile` of RFQs, quotes, orders and shipments) came with pull request #17, the deliverables of S7-02 (CAT styles with their colour and size matrix, sample approvals and SampleGuard v1; CST versioned cost BOMs with size grades, minimum surcharges, substitutions and CostBOMGuard v1) with #18, and S7-03 (the plugin itself: the cost estimate under a sourcing mode `full_package` or `cut_make_trim`, quote validation with stored findings, delivery tolerance with caps and credit for an over shipment, apparel inspection checks, ratio packing and the container check) and S7-04 (the AI industry contracts, a second execution bundle `q01.agent.apparel` with the plugin's fingerprint, `Q01.industry` as the union of the platform's checks and the plugin's) with #23, merged as `ca71155` on 2026-12-02T03:05:46Z (UTC; 2026-12-01 on the host clock), whose push run on `main`, 46800008013, succeeded. The live suites have not run since S7-04: the apparel evaluation families have never run on a live model. What is not built (three declared agent actions that are not bound, one style per RFQ, and eleven more) is chapter 11 of the design page. Six business parameters (`APP-D01` to `APP-D06`): on 2026-12-02 the owner stated that a business expert with twenty years of experience confirmed them and that the defaults the software has are right. The archive holds that statement only: not the expert's name, not the date of the confirmation, no written record, and no written confirmation by the roles section 10.2 of the design page names (archive V1.18).

## Layout

```
cmd/brant-api/                    HTTP API: S1 command routes and audited reads behind OIDC access tokens
cmd/brant-admin/                  operator-only grants and roles: authority row, permissions, data scope, role definitions and assignments
cmd/brant-cli/                    local operations and demo: foundation-demo publishes synthetic POL configurations in a fresh company
cmd/brant-migrate/                operator-only migrations: Bento schema, framework migration, then each manifest directory in order
cmd/brant-worker/                 Outbox relay: claim, publish to an HTTP sink or (-dispatch) to the contexts' subscriptions
                                  in process, settle; at least once; lag alerts and GET /metrics (S5R-D07)
internal/bootstrap/               composition root: one connection pool, a Bento transaction owner per context and for the relay
internal/contexts/evd/            EVD: text sources (content, origin, import) and business files, immutable; SourceRef lookup
                                  and file extracts; consumer of TRD's formal document events, filing them as business files (R65)
internal/contexts/pty/            PTY: parties with role sets and contacts; confirmed revisions kept; PartyRef lookup;
                                  address roles, service roles, trading profiles; party screening with positive and negative
                                  lists and PartyScreeningGuard v1; TradingProfileGuard v1 and AddressRoleGuard v1 for TRD;
                                  PartyGuard v1 for PUR
internal/contexts/cat/            CAT: SKUs and specification revisions, item-code mappings; SkuRef and ItemCodeMappingRef lookups;
                                  SkuGuard v1 for TRD; styles (items) with their colour and size matrix and measured
                                  parameters, sample approvals and SampleGuard v1 (S7-02); SkuStyleProfile v1 for INQ and
                                  TRD (S7-03)
internal/contexts/inq/            INQ: customer RFQs draft, ready, cancelled, closed; RfqLineRef and RfqRef (with customer and
                                  contact) lookups, RfqGuard v1; an inquiry takes its formal number from POL when its
                                  scope is confirmed (S7-12 batch 1)
internal/contexts/sup/            SUP: supplier RFQs; supplier offers, purchase terms and logistics offers in sealed
                                  revisions (verify/publish independently, supersede, withdraw/retire);
                                  SupplyConditionRef lookup and SupplyConditionGuard v1
internal/contexts/pol/            POL: twenty configuration kinds (S3 adds legal_terms with the tenant's default, S3-17,
                                  and order_document_template, S3-15) with independent publication, ConfigGuard v1, FX,
                                  tax and unit lookups, document numbers (formed by the platform library's numbering
                                  from a number_sequence: a prefix and a width, or a template that resets by year,
                                  quarter, month or day or never, in base 10 or 36, with a check digit; POL keeps the
                                  counters, one number per business reference and exhaustion, and publishes a format
                                  only if it cannot form the numbers of another format of the company; the catalogue
                                  of the 26 document types with their standard rules, the preview of what a stored
                                  rule issues and whether its publication would be refused, and the lists of counters
                                  and issued numbers, which the workbench's 单据编号 page reads, S7-11; the read of a
                                  configuration states its history from the audit trail: who saved, published, retired
                                  or discarded which revision, when and why; a number.issue that names the document
                                  type instead of a sequence is numbered by the company's one sequence in force for
                                  the type and refused when there is none or more than one, S7-12),
                                  foundation snapshots; the sales price list (kind sales_price, one price per
                                  configuration, with its lookup) and the pricing policy's target margin (S4 G4a)
internal/contexts/cst/            CST: costing contexts and measurements in sealed revisions, the calculation rules, cost
                                  scenarios with deterministic evaluations, frozen cost snapshots (once per scenario),
                                  source attestations and denials; CostSnapshotRef lookup and AdoptabilityGuard v1;
                                  versioned cost BOMs with size grades, minimum surcharges and substitutions, and
                                  CostBOMGuard v1 (S7-02); an apparel scenario cites a cost BOM, states its sourcing mode
                                  and is estimated by the profile's cost provider (S7-03)
internal/contexts/trd/            TRD (S3; S5 wiring): QuoteRoot working drafts, the human freeze with the server calculation
                                  (calc), its commercial document and business hash (Python protocol.py, golden vectors),
                                  internal metadata, the root's object control and control epoch fence; review requests,
                                  approvals with revocation and margin exceptions; activation and replacement with the
                                  quote-text/0.1.0 formal document, POL number and commit evidence in one transaction,
                                  withdrawal, cancellation, risk holds, the conversion slot; QuoteRevisionGuard v1;
                                  customer responses, their verification into acceptances that form the contract when
                                  they arrived before expiry, the acceptance effectivity ledger; AcceptanceGuard v1;
                                  the read side: quote_ready, paged quote, approval, document, commit and Outbox
                                  histories, dispatch preflight and target, reconciliation and replays that re-check
                                  the caller's grant, data scope and EVD sources; the price proposal of an RFQ's lines
                                  (S4 G4a: a sales price in force, otherwise unit cost ÷ (1 − target margin); a read);
                                  sales orders: preparation taking the conversion slot, review with risk
                                  acknowledgement, activation re-checking the source and upstream (STL/CNX extension
                                  points not wired), cancellation in draft; ActiveOrderRef v1 and OrderGuard v1 for PUR;
                                  active orders: amendments (prepare, submit, independent decision, apply) that move the
                                  order to its next hashed order revision, so OrderGuard v1 refuses the old binding;
                                  cancellation, short closing and closing (FUL and PUR facts not wired); the S/C and PI
                                  of an order revision (order-text/0.1.0 with the source quote's legal terms, POL
                                  template and number, bytes and commit evidence in one transaction, stale once the
                                  order is amended) and their signed and countersigned copies (EVD files); an order
                                  takes its own formal number from POL when it is activated — the number of its sales
                                  contract, one for the order and its S/C, whichever command runs first; the quote's
                                  number stays beside it — and an amendment takes one when it is applied (S7-12 batch 1)
internal/contexts/pur/            PUR (S3, S5): purchase drafts binding active order lines to chosen supply condition
                                  lines (immutable, hashed, not committed; server calculation of MOQ, multiples, tiers, tax
                                  and delivery; costing comparison), the demand allocation ledger per order line (several
                                  drafts and suppliers, never above the line's quantity), marked overbuys, purchase.draft.void;
                                  purchase commitments (S5-01): request, an independent decision that recomputes the draft and
                                  acknowledges deviations and overbuys, revocation, issue with a POL purchase order number
                                  and evidence, supplier confirmations; DownstreamCommitments v1 for TRD, InspectionSubject v1
                                  for QLT; supplier direct deliveries (S5-15): claims recorded by a human or an AI against
                                  issued commitment lines, verified by an independent human, corrections that supersede,
                                  never above what a line buys; SupplierDeliveryGuard v1 for FUL, PurchaseSettlementSource v1
                                  for STL, PurchaseLineRef v1 for CNX; commitment changes and cancellation (S5-19): the next
                                  revision prepared, decided independently (recomputed, deviations acknowledged) and applied
                                  while its binding holds, increases within the allocation, never below verified deliveries
                                  (short receipt = fulfilled), cancellation keeping what was verified delivered;
                                  S5R-04: dispositions of delivered goods (requested by the purchaser, approved by an
                                  independent order reviewer) that DownstreamCommitments v1 counts as settled, decrease-only
                                  changes without the supply condition's validity, no cancellation over a pending claim
internal/contexts/qlt/            QLT (S5): inspections of purchase commitment lines (external agency reports as evidence,
                                  re-inspection supersedes), dispositions, quality releases by our own QC and their
                                  revocation; QualityReleaseGuard v1 for FUL
internal/contexts/stl/            STL (S5): customer credit limits, reservations, decisions by tier and CreditGuard v1 for
                                  TRD; fund records with unexplained differences, applications, order accounts and
                                  PaymentConditionGuard v1 for FUL; settlement statements, receivables and payables;
                                  credit notes, reversals, cross-currency applications at a settlement rate; charges,
                                  allocations and the order operating result; opening balances; payment plan reviews;
                                  consumers of TRD's order events
internal/contexts/cnx/            CNX (S5): trade compliance checks and TradeComplianceGuard v1 for TRD and FUL; export
                                  licences and ExportLicenseGuard v1; customs declarations with receipts as recorded,
                                  purchase invoices, tax refund cases and opening refund material, certificates,
                                  document bundles and external reconciliation (manual paths, CN-M01); consumer of order
                                  amendments, regulation publications and programme imports
internal/contexts/ful/            FUL (S5): shipments, packing and the order fulfilment root; ShipmentFacts v1 for TRD;
                                  milestones and export lots (ShipmentLineRef v1, ExportLotRef v1); the commercial
                                  release and its payment-condition exception; bookings, shipment documents rendered by
                                  shipment-text/0.1.0 and reconciled before issue; insurance; shipment reviews
internal/contexts/tsk/            TSK (S4): business tasks (thirteen states; AI and manual control; goal verification against
                                  TRD's GoalReadiness v1), action executions with reconciliation and the stop barrier;
                                  consumer of TRD's facts for task progress
internal/plugins/apparel/         industry.apparel 0.1.0 (S7-03, S7-04; trade-extension.v1): pure functions only, no database,
                                  network or clock. cost.estimate.v1 reads a verified cost BOM (consumption by size, width
                                  and weight formulas, minimum surcharges, one-off fees) inside cost_scenario.evaluate: in
                                  cut_make_trim it adds components, in full_package it states usage only; quote.validate.v1
                                  judges an apparel quote at quote.freeze and quote.activate (APP-VAL-01..05), its findings
                                  stored per revision; inspection.validate.v1 judges apparel checks at quality_release.grant;
                                  packing.validate.v1 judges ratio packing, the carton and the container (APP-PACK-01..06);
                                  the AI contracts (semantics, context, task profile, declared actions, outcome checks);
                                  the optional apparel.crm.bridge, loaded only when CRM is composed
internal/ai/                      the AI layer (S4; schema brant_ai): delegations, approval grants, the model-call ledger and
                                  ExecutionBundle; subpackages capability, gateway, policy, approvalgrant, proposal,
                                  execution (executor and agent runner), ingest and locate (restricted file extraction and
                                  source locators), channel, runtime and adapters/{eer,bip,model}
internal/reference/               reference data, not a context: screening lists and country programme lists imported
                                  under control (brant_ref)
internal/transport/httpapi/       HTTP transport: command envelope, ingress limits, category-to-status mapping, OpenAPI
internal/kernel/                  value objects shared by every context; standard library only
                                  Decimal (math/big), Money in minor units, largest-remainder allocation, tax splits,
                                  ExchangeRate, Quantity, Ratio, ValidityInterval, timestamps, Scope, ActorRef,
                                  Rejection (error codes and categories), AuditEntry
internal/foundation/bento/        ScopeTransactor (app.tenant_id and app.company_id per transaction), SystemClock
internal/foundation/database/     PostgreSQL 16 pool with server and application-role checks; pgtest for integration tests
internal/foundation/action/       command ledger: idempotent action results, replay, reconciliation, audit and Outbox in one transaction
internal/foundation/identity/     Principal (actor and scope from a verified token) in the Go context
internal/foundation/identity/oidc/ OIDC access-token verifier (discovery, JWKS, iss, aud, exp, tenant, company, actor kind)
internal/foundation/authorization/ command rules (human-only commands), authority guard, grants, data scope, role templates
                                  and separation of duties in brant_auth
internal/foundation/messaging/    Outbox relay, HTTP webhook publisher, dead letters with alerts and human replay (ADR-BR-015);
                                  Inbox consumer that deduplicates by event ID; subscriptions the contexts declare and
                                  the Dispatcher that delivers to them in process, each in its context's own transaction
internal/foundation/plugin/       the plugin platform (S7-01; schema brant_ext, not a bounded context): manifest and the tested
                                  version combinations, the registry of extension points (one cost provider and one
                                  validator of each kind per document profile), the company's activation with
                                  plugin.enable, plugin.enter_readonly and plugin.disable, PluginGuard v1, and the ports of
                                  the five AI industry contracts (S7-04)
internal/foundation/strictjson/   closed-structure request decoding (C7): 1 MiB, 64 levels, 100,000 values; no duplicate keys, null, floats, unknown fields
migrations/manifest/contexts.txt  order of migration directories
migrations/auth/                  brant_auth: authority guard row per scope, local authorization projection (FORCE RLS)
migrations/msg/                   brant_msg: dead letters of the Outbox relay (FORCE RLS)
migrations/ref/                   brant_ref: screening and country programme list versions and entries, immutable (FORCE RLS)
migrations/{evd,pty,cat,pol,inq,sup,cst,trd,pur,qlt,stl,cnx,ful,tsk}/ brant_<bc>: each context's tables and command ledger (FORCE RLS, immutability triggers)
migrations/ext/                   brant_ext: plugin activations and their history (FORCE RLS); after ref, before the contexts
migrations/ai/                    brant_ai: delegations, model calls, proposals and execution bundles with their plugin
                                  fingerprint (FORCE RLS)
deploy/postgres/                  roles (brant_migrator, brant_app) and application grants
scripts/dev-postgres.sh           development PostgreSQL 16 container brant-pg16 on 127.0.0.1:55471 (optional WAL archiving)
scripts/pg-prepare.sh             one database ready for the tests: roles, migrations (twice: idempotent), grants; CI and make
scripts/test-shards.sh            internal/bootstrap in shards, the other packages beside them; CI jobs and make SHARDS=N
scripts/backup-restore.sh         logical, PITR and upgrade drills with consistency checks (make drill)
tests/load/                       black-box load generator over the HTTP API with a local OIDC issuer (make load); 2 dispatch
                                  workers by default and the S5R-D07 / S5-11 threshold checks (-assert)
tests/ai-evaluation/              Q01 evaluation suite (S4-07, BC-AT28): 17 families since S7-04 (12 applicable on a live
                                  model, 5 scripted-only: an08, ct14, reads, feedback, apparel_ct14; the three apparel families have
                                  run on the scripted model only); the scripted model (make ai-eval, also a
                                  CI job) or a live model service behind a build tag (make ai-eval-live, never under CI=true)
ops/runbook-outbox-relay.md       operations runbook: relay latency targets and alerts (S5R-D07), metrics, lag, dead letters
contracts/openapi/                candidate OpenAPI 3.1 document, generated by tools/openapigen
tools/dependency-check/           package rules; cross-context allowlist generated from the Context Map
tools/rolegen/ tools/openapigen/  generators: role templates from the archive, OpenAPI from the transport
tools/spikes/consistency/         M0-10 spikes for ADR-BR-004 and ADR-BR-011 (integration tests)
tools/testshard/                  splits a package's tests into shards by a hash of their names; proves partition and coverage
.github/workflows/ci.yml          required check brant-ci: static checks, migrations, PG16 tests and race detector in parallel jobs
.github/CODEOWNERS                an owner for the kernel, the foundation and, from S1, every context directory
```

A bounded context lives in `internal/contexts/<bc>/` as `module.go`, `api/` and `internal/{domain,application,adapters,integration}`. Other code reaches it through its `api` package only; the compiler rejects imports of its `internal/`, and `tools/dependency-check` rejects every import the layering and the Context Map do not allow.

## Run locally

```
make check        # module verification, formatting, vet, golangci-lint, unit tests, package rules
make db           # start brant-pg16, create roles, migrate, grant (development passwords only)
make integration  # unit and PostgreSQL 16 integration tests; CI=true forbids skipping database tests
make race         # the same with the race detector
make spike        # consistency spikes; JSON report in bin/spike-consistency.json
make ci           # all of the above, as .github/workflows/ci.yml runs them
make ai-eval      # the Q01 evaluation suite with the scripted model, in its own database; report in bin/ai-eval/
make ai-eval-live # the same with the live model service; refused under CI=true; without IDP_BRANT_MODEL_API_KEY it reports NOT EXECUTED. A trial the model service did not let run is NOT EXECUTED, and a scripted-only family is NOT APPLICABLE, never a pass and never a failure
make eer-live     # live runs against a running EER (decision E-2); refused under CI=true
```

`internal/bootstrap` holds almost all of the suite's time: about 600 top-level tests that run one after another. `SHARDS=N` splits it into N shards and runs them in parallel, each against its own database, with the other packages beside them:

```
make integration PG_PORT=55471 SHARDS=4   # 4 databases brant_shard_1..4 in the container on PG_PORT, prepared like make db
make race PG_PORT=55471 SHARDS=4          # the same with the race detector
```

The container is the one that publishes `PG_PORT` on the host (`make db PG_PORT=...` creates it); the shards' databases stay in it and are reused. The run prints one line per shard and one for the other packages (exit status, wall time, log in `bin/shards/<integration|race>/`), and then proves from the logs that every test of `internal/bootstrap` passed exactly once, in its own shard. It fails if a shard or the other packages fail, or a test is missing. `SHARDS=1`, the default, runs `go test ./...` against `brant` as before.

A test's shard is fixed by its name: of N shards, `1 + ⌊h·N / 2⁶⁴⌋`, where `h` is the first 8 bytes of the SHA-256 of the name, so a new test needs no configuration and no test moves when others are added. `tools/testshard` answers the questions around it:

```
go run ./tools/testshard -shards 4 -check -tags integration ./internal/bootstrap           # every test in exactly one shard
go run ./tools/testshard -shards 4 -shard 2 -names -tags integration ./internal/bootstrap  # the tests of shard 2
go run ./tools/testshard -shards 4 -shard 2 -tags integration ./internal/bootstrap         # its -run expression
scripts/test-shards.sh shard integration 2 4   # shard 2 of 4 against IDP_BRANT_*_DSN, as a CI job runs it
```

CI runs the same commands as parallel jobs, each with its own PostgreSQL 16 (`.github/workflows/ci.yml`): `static` (modules, formatting, vet with both tag sets, golangci-lint, package rules), `bootstrap k/N` and `bootstrap race k/N` (the shards; N is the length of each matrix's shard list), `other packages` (every other package plain and with the race detector, the load smoke test and the consistency spike report), and `brant-ci`, which needs all of them and passes only when every one succeeded. `main` requires `brant-ci`.

Serving the API locally needs an OIDC issuer whose access tokens carry `brant_tenant`, `brant_company`, `brant_actor_kind` (`human`, `ai` or `system`) and `sub`:

```
IDP_BRANT_POSTGRES_DSN=... go run ./cmd/brant-admin grant -tenant t -company c -actor alice -kind human \
    -permissions source.register,evd.read,party.save_draft,party.confirm,pty.read,rfq.save_draft,rfq.confirm_scope,inq.read
IDP_BRANT_POSTGRES_DSN=... go run ./cmd/brant-api -oidc-issuer https://issuer.example -oidc-audience brant-api
```

`-replay-sink https://...` adds `POST /api/brant/v1/msg/dead_letters/<source>/<event_id>/replay` for humans holding `dead_letter.replay`; `-replay-dispatch` replays to the contexts' own consumers instead, for a worker that runs `-dispatch`. Request bodies are limited to 1 MiB, except `file.register` (15 MiB, for a 10 MiB file in Base64).

`scripts/dev-postgres.sh` pulls PostgreSQL 16.12 by the digest CI pins. Set `BRANT_PG_IMAGE` to pull the same digest from another registry and `BRANT_PG_PORT` for another port.

Against another PostgreSQL 16:

1. Run `deploy/postgres/00_roles.sql` once as a superuser (it takes the database name and both passwords as psql variables).
2. `IDP_BRANT_MIGRATOR_DSN=... go run ./cmd/brant-migrate` to inspect the plan; add `-apply` to migrate as `brant_migrator`.
3. Run `deploy/postgres/10_app_grants.sql` as `brant_migrator` after every migration run.
4. `IDP_BRANT_POSTGRES_DSN` (as `brant_app`) and `IDP_BRANT_MIGRATOR_DSN` for the integration tests; `IDP_BRANT_POSTGRES_DSN=... go run ./cmd/brant-worker -sink https://...` to relay events, or `-dispatch` to deliver them in process to the subscriptions of the contexts (each consumer's system actor `system:inbox.<consumer>` needs `go run ./cmd/brant-admin inbox -tenant t -company c` once per company). Run at least two `-dispatch` workers; `-metrics-listen 127.0.0.1:9464` serves their relay metrics, and `ops/runbook-outbox-relay.md` covers lag and dead letters.

## Status of evidence

S7 apparel plugin (archive V1.16, 2026-12-01; times in UTC): S7-01 to S7-04 are DONE_CI. S7-01: pull request #17, merge `d536161`, push run 45388078660. S7-02: its deliverables with pull request #18, merge `f209800`, push run 45808514661; the estimate and the dye-lot allocation its acceptance names, which are S7-03's, with #23. S7-03 and S7-04: pull request #23 (head `fefcb94`, 32 of 32 checks successful), merged 2026-12-02T03:05:46Z as `ca71155`; the push run of that commit on `main`, 46800008013, concluded success with 16 of 16 jobs (static checks, six integration shards, six race shards, the scripted evaluation, the other packages, `brant-ci`). Archive V1.15 recorded them as DONE_LOCAL, which was so when it was built: local gates on `4e0926b`, in `docs/09_IMPLEMENTATION_PLAN/17_S7_EVIDENCE/`. The record of #23 is in `docs/09_IMPLEMENTATION_PLAN/18_S7_MAIN_EVIDENCE/`. Not executed: `make ai-eval-live`, `make eer-live`; no live-model run of the families `apparel`, `apparel_sample` and `apparel_ct14` exists. S7-06 (the web workbench) is in progress in another repository; this repository holds only the list reads and read schemas made for it (pull requests #18 to #22, and #25 for the costing, cost BOM, style and sample pages), and the archive holds no evidence of the workbench.

Archive V1.17 (2026-12-02; times in UTC). Pull request #25 (head `56141d7`, 32 of 32 checks successful) was merged on 2026-12-02T05:47:38Z as `84139d1`; its push run 46819716312 on `main` concluded success, 16 of 16 jobs. Its six list reads (`GET /cst/costing_contexts`, `/cst/cost_scenarios`, `/cst/cost_snapshots`, `/cst/cost_boms`, `/cat/items`, `/cat/sample_approvals`) are registered in the Context Map's read catalogue (152 reads). One rule decides who reads a cost, the check of `cost_snapshot.get` and `cost_evaluation.get`: the snapshot list, a scenario's evaluation summaries and the agent's read `cost_snapshot.list` give a caller that check would refuse an entry with `restricted: true` and what identifies it, no amount. Sales may see cost and margin (owner decision 2026-12-01): the price proposal and a quote's costing are unchanged. Owner decision 2026-12-02: every role template a person holds has `ext.read` and so reads the industry plugin's state (`GET /ext/plugins`); before, only `administrator` did. `ai_q01_agent` is unchanged, and `plugin.enable`, `plugin.enter_readonly`, `plugin.disable` and `ext.audit` stay the administrator's alone. **Upgrading a tenant:** a template's permissions are resolved when roles are assigned and stored in the actor's grant, so an actor assigned before this release does not get `ext.read` by itself. Run `brant-admin assign` again for each such actor with the roles it already has, or `brant-admin role` again for a tenant role (it re-derives every holder of that role). Also recorded in V1.17 (owner decision 2026-12-02): design 5.1 of the apparel plugin listed `cost_bom.save_draft` and others among the commands that check the plugin is active; in the code the transaction chain checks it (inquiry save, scenario evaluation, quote save, revise, freeze, activation and replacement, order activation and amendment, new AI task) and styles, sample approvals and cost BOMs do not, so they can be prepared before the plugin is switched on. No gate is added; the design page's 5.5 lists every command. V1.16's own commits reached `main` with pull request #24 (merge `606b1c5`, push run 46808657203, success). V1.17's commits were not pushed when it was written; they reached `main` with pull request #26 (head `bda55a4`, 32 of 32 checks successful, merged 2026-12-02T07:25:07Z as `fb0a540`, push run 46832480478, success). The record is in `docs/09_IMPLEMENTATION_PLAN/19_S7_READS_AND_ROLES_EVIDENCE/`.

Archive V1.18 (2026-12-02, documents only). It records the owner's statement on `APP-D01` to `APP-D06` described in the overview above, in the owner's words "已经确认过了，没有问题，是对的", confirmed by "20年经验的业务专家", relayed in conversation, and what is not on file. Whether that statement meets the written confirmation by role that the design asks for before a real apparel customer's pilot (G0 / G3) is the owner's to decide. No default, code, test, migration or contract changed; the item stays in the design page's list of what is not built as `NB-11`, reworded. The version has no evidence folder: a recorded statement is not a run. Its commits reached `main` with pull request #27 (merged 2026-12-02T08:38:07Z as `3361089`).

Archive V1.19 (2026-12-02). Owner decisions of that day: every business document is numbered with the platform library's numbering (`go.idp.xyz/idp-platform-go`), the documents not numbered today included, and the numbering rules are defined and maintained by users in the UI. The first reverses the closing of `IG-09` by owner decision E-9 ("the platform numbering service is not adopted"). The design is `docs/05_TACTICAL_DDD/08_IDP_Brant_Document_Numbering_Design_V0.1.html`: the default prefix, reset period and numbering command of 26 documents (defaults a company changes in the UI; drawn up by the lead at the owner's request), the mechanism, what a user may change and what the system guarantees regardless, what each unit has to build, and the order. **Built:** the mechanism only (unit S7-10: POL forms every number through the library's public API and keeps the counters, the one number per business reference and the issued record; numbers already issued do not change). Two rules whose numbers could be the same are not published (`BUSINESS_KEY_CONFLICT` at publication), and an issue that meets a number already taken takes the next free one. It is on the local branch `s7/10-platform-numbering` at `31dd7b3`, not pushed, not on `main`, with no remote run; it was reviewed by an independent agent (read-only, not a person) and the findings were addressed in one round; its local gates on `31dd7b3` (check, integration 900 + 222, scripted evaluation 85 of 85) are the code unit's runs, recorded in `docs/09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE/`. **Decided, not built:** numbers for the other 21 documents, the permission to issue for five more roles, a standard numbering scheme, a preview that names a collision before publication, and the workbench's numbering page with the reads it needs (WBS S7-11, S7-12). **Not offered:** fiscal-year reset (the library repeats numbers there) and the scrambled sequence (no safe way to hold its secret). **Upgrading across migration `pol/000010`:** it renames a column in place (`year` becomes `period`), the first rename in the repository. `brant-api` and every `brant-worker` are stopped while it is applied; the binary before it and the binary with it are not interchangeable and are deployed together; after it, going back to the old binary needs a database restore. V1.19 and the mechanism reached `main` with pull request #28 (head `a1f4c35`, 32 of 32 checks successful, merged 2026-12-02T10:52:18Z as `d5d9eec`; push run 46865538217, success, 16 of 16 jobs): S7-10 is DONE_CI.

Archive V1.20 (2026-12-02). The backend the workbench's numbering page needs is built on the local branch `s7/11-numbering-config` at `c5198f8` (two rounds, the second after the page's first real use), **not pushed and not on `main`**: four reads under `pol.read`, of the caller's company, audited, none of which issues a number — `GET /pol/document_types` (the catalogue of the 26 document types with every sequence of the company and its state, for a sequence in force its rule, counter and next number, which commands take a number today, and a ready draft of the standard rule where a type has none), `GET /pol/number_sequences/{id}/revisions/{revision}/preview` (the next number and of which instant it is, the period's last, the next period's first, and whether the revision can issue, has numbers left or would be refused at publication for any reason that does not depend on the publisher, judged by the functions `number.issue` and `config.publish` call), `GET /pol/number_counters` and `GET /pol/issued_numbers`. `GET /pol/configs/{kind}/{id}` now also states a configuration's history (who saved, published, retired or discarded it, when, and the reason given). Adopting the standard scheme is no new command: the catalogue states the arguments of `config.save_draft`. All 26 type codes are registered; registered is not numbered: the other 21 documents take their numbers with S7-12, not started. The page itself is built on a local branch of the frontend repository, was walked on a real tenant by its developer and is being adapted to the second round; it is not evidence here, so S7-11 is PARTIAL. **Upgrading:** five role templates gained `number.issue` (`merchandiser`, `order_reviewer`, `quality_inspector`, `treasury`, `credit_manager`); as with V1.17, an actor assigned before gets it when its roles are assigned again (`brant-admin assign`, or `brant-admin role` for a tenant role). **For whoever decides access:** the issued-numbers list shows the business references of the whole company to any holder of `pol.read`, whatever their data scope; that was POL's stance already, the list makes it visible. And the reasons people give when they publish, retire or discard a configuration, readable until now only under `pol.audit`, are shown with the configuration to every holder of `pol.read`. **Correction:** the design page's chapter 05 said, in V1.19 and in the first cut of V1.20, that a changed prefix starts a new counter; it does not. A counter belongs to a document type and a period: a changed prefix or width continues it, a changed reset uses the other period's counter. The code unit's local gates on `c5198f8` (check, integration 912 + 222, scripted evaluation 85 of 85) are recorded in `docs/09_IMPLEMENTATION_PLAN/21_S7_NUMBERING_READS_EVIDENCE/`. V1.20's commits are not pushed.

Archive V1.21 (2026-12-02). **Before the release of S7-12 batch 1, every company publishes numbering rules for customer inquiries (`rfq`), sales orders (`order`) and contract amendments (`order_amendment`), or inquiries cannot be confirmed, orders activated, amendments applied** (`CONFIG_NOT_ACTIVE`); the operator's steps are in the next paragraph (services stopped while `trd/000017` is applied, no binary rollback without a restore, the locks it holds, the grants run again). S7-12 batch 1 of 4 is built on the local branch `s7/12a-sales-numbers` at `197324f` (five commits on `main` `fecde75`), **not pushed and not on `main`**: a customer inquiry takes its formal number when its scope is confirmed, a sales order its own number (`order_number`, the number of its sales contract) when it is activated or its sales contract generated, whichever is first, and a contract amendment when it is applied. The member `number` and the event members keep meaning the quote's number; `quote_number` names it truthfully. Documents from before keep no number, except that an order whose sales contract existed got that contract's number copied by the migration (no number issued). Owner decision of 2026-12-02, in the owner's words "用哪条编号规则是确定的，不能回退" (which numbering rule is used is determinate; no falling back): one numbering rule in force per document type and company (`config.publish` refuses a second, `BUSINESS_KEY_CONFLICT` at `/args/data/document_type`; the preview and the catalogue say so beforehand with `rule_of_type`); the three commands take no `sequence_ref`; no rule in force means refused, nothing taken, nothing standing in; a document keeps the number it took whatever happens to the rule afterwards. The five commands numbered before keep their `sequence_ref` (open: making it optional moves the Q01 pin for quotes). New: POL's in-process read `pol.number.check` (`pol.read`, audited; 157 reads in the catalogue), `OrderCheck.reason`, the list filters `?number=` and `?order_number=`, the catalogue's `sequences[].draft`, the preview's `rule_of_type` and `numbers_at_local`. It was reviewed by an independent agent (read-only, not a person); its nine findings were addressed in one round. The lead's gates on `197324f`: check 0, integration 937 + 222 exit 0, scripted evaluation 85 of 85; recorded in `docs/09_IMPLEMENTATION_PLAN/22_S7_SALES_NUMBERS_EVIDENCE/`. Archive V1.20 and the backend of the numbering page reached `main` with pull request #29 (head `0bb8b0c`, 32 of 32 checks successful, merged 2026-12-02T13:16:24Z as `fecde75`; push run 46889731588, success, 16 of 16 jobs); S7-11 stays PARTIAL (the page is in the frontend repository), S7-12 is PARTIAL. V1.21's commit is not pushed.

**Upgrading across migrations `inq/000008` and `trd/000017`** (S7-12 batch 1: the customer inquiry, the sales order and the contract amendment take formal numbers; on the branch `s7/12a-sales-numbers`, not on `main` when this was written). (1) Before the release, every company publishes a numbering rule for customer inquiries (`rfq`), sales orders (`order`) and contract amendments (`order_amendment`) in 设置 › 单据编号: the commands number from the type's rule in force and from nothing else (owner decision 2026-12-02, no fallback), so without it `rfq.confirm_scope`, `order.activate` and `order.amendment.apply` are refused `CONFIG_NOT_ACTIVE`; a company with two sequences of one of these types in force is refused `BUSINESS_KEY_CONFLICT` until all but one are retired. (2) `brant-api` and every `brant-worker` are stopped while `trd/000017` is applied; the binary before it and the binary with it are not interchangeable and are deployed together (the earlier binary is refused by the new guards at `order.activate`, at the generation of a sales contract and at `order.amendment.apply`); after it, going back to the earlier binary needs a database restore. (3) The file holds ACCESS EXCLUSIVE on `sales_order`, `sales_order_amendment` and `sales_order_document` through the copy of the contract numbers and two index builds. (4) `deploy/postgres/10_app_grants.sql` is run again after `brant-migrate`: every update of an amendment and every activation needs the new column grants. (5) The file stops without applying anything if an order's sales contract documents carry different numbers. (6) A command in flight across the release is safe to send again with its key. The same steps are in the header of `migrations/trd/000017_trd_order_numbers.sql`.

Erratum on the evaluation family `ct14` (archive V1.16, owner decision 2026-12-01): `ct14` pauses its task before any model is asked, so on the live suite it could only pass, whatever the model, also with the model service down. It was listed as applicable, and four archived live runs count its five trials as passed. It is scripted-only now (`tests/ai-evaluation/families.go`): on the live suite NOT APPLICABLE, never a pass and never a failure; of the 17 families 12 run on a live model. The archived `summary.md` and `report.json` files are not edited. Without `ct14` the four runs read 0 of 60 (reported 5 of 65), 10 of 65 (15 of 70), 30 of 40 (35 of 45) and 24 of 25 (29 of 30). No gate and no status depended on those trials. Chapter 14 of the S4 execution report has every figure and how to check it. The change is on this version's branch, not pushed; the scripted suite passes with it (85 of 85); the live suite has not run since.

S6, 2026-11-23 (archive V1.11, branch `s6/business`, tip `9e2502a`, pushed): S6-07, S6-01, S6-02, S6-03, S6-04 and S6-05 are DONE_LOCAL. S6-06 is PARTIAL. The local tip gate on PostgreSQL 16 container `brant-pg16`, port 55471, is db 0 (106 migrations already recorded) and integration 0 (795 tests, SHARDS=4, 208+193+184+210, wall 8m04s) for the regression at `95e011a` merged as `9e2502a`. G5 is a simulated NO-GO: no real customer, no human sign-off, no release metric, and no live Single Window or Golden Tax. A GitHub Actions conclusion for `9e2502a` is not in this archive, so none of S6 is DONE_CI. `make race`, `make ai-eval-live` and `make eer-live` were not run for this version. The report and evidence are `docs/09_IMPLEMENTATION_PLAN/14_IDP_Brant_S6_Execution_Report_V0.1.html` and `15_S6_EVIDENCE/`. This version does not change product behaviour.

S4 with the S5R round, 2026-11-13 to 11-19 (archived after S5, by the owner's decision E-9): every unit passed `make check` and `make integration` (CI=true) on its own PostgreSQL 16 container; after each merge into `s4/tasks-ai` the lead ran `make check`, and per merge batch the migrations, `make integration` and `make race` in six shards (767 tests on the final commit 1aa0290); from 2026-11-17 the lead also ran the scripted evaluation against a server with CI's 100 connections (70 of 70 trials). GitHub Actions ran 28 times on that branch: 11 runs from 2026-11-13 to 11-17 failed in the same two bootstrap shard jobs (the lead's notes put it down to CI's 100-connection database running out of connection slots, fixed in d89b2c1), and every run since passed, including 1aa0290 (run 44506427352). The live model arm is one local OpenAI-compatible service: the normal family ran on 1aa0290 (4 of 4); at the V1.9 close, 13 families, the owner-operated trials and the real-RFQ baseline were not executed, and no review was held, so G2 is NO-GO (simulated, E-9). Archive V1.10 chapter 13 records the later re-run on 224ffcf: `live-20261120T122849Z` passed 35 of 45 with 0 not executed, `an01` and `an03` were 0/5, and `an05` was not in that finished run. The S4 report and its evidence are in `docs/09_IMPLEMENTATION_PLAN/` (10 and 11).

S5, 2026-11-12 to 11-13 (before S4, by the owner's decision): every unit passed `make check` and `make integration` (CI=true) on its own PostgreSQL 16 container; after each merge into `s5/business` the lead ran `make check`, and per merge batch the migrations, `make integration` and `make race`; GitHub Actions ran on every pushed batch. The BRC-001 chain from order to settlement ran twice with identical results after normalising IDs, hashes and instants. Load, backup, PITR and upgrade drills ran on one WSL2 host only (frozen targets: reads P95 500 ms, commands P95 800 ms at ≤ 32 concurrent command users per API instance, RPO 15 min with continuous WAL archiving, RTO 4 h by PITR). The S5 report and its evidence are in `docs/09_IMPLEMENTATION_PLAN/` (12 and 13).

S1, 2026-11-10: GitHub Actions runs the workflow on this repository (then the private `idpxyz/idp-brantgo`, public as `idp-xyz/idp-brantgo` since 2026-11-11); every branch passes it (formatting, vet, lint, package rules, migrations on an empty PostgreSQL 16.12, unit and integration tests without skips, race detector, spikes). `main` is a protected branch since 2026-11-11 (owner decision, once the repository was public): a change reaches it only through a pull request whose `brant-ci` check passed, for administrators too; force pushes and deletion are refused. Reviews and signed provenance are not required (G1 control C09 stays partial by that decision). The S1 report and its evidence are in `docs/09_IMPLEMENTATION_PLAN/`.

- The command ledger orders a command as the Python service does (contract, permission, stored result, CAS and state, references) and commits the change, the action result, the audit entry and the Outbox events together; replays re-check the current permission and visibility.
- 53 Python V0.50 tests of T01 and the shared foundation are ported (08 stage mapping); the front of BRC-001 (four lines, 120 PCS, ready) replays on PostgreSQL 16 directly and over HTTP with OIDC access tokens.
- `go.sum` adds one module for S1: `github.com/go-jose/go-jose/v4` (JWS verification of access tokens).

M0, local runs on 2026-11-07 against the dedicated container (PostgreSQL 16.12, Go 1.26.8 with the 1.26.5 toolchain floor): `make ci` passed. There is no remote repository yet, so the GitHub Actions workflow has not run and branch protection is not configured; both wait for the owner to create the repository.

- `go.sum` is the complete graph from `go mod tidy` and identical to IDP-Cargo's; the Bento `h1:` sum matches the recorded one and `go mod verify` passes.
- Kernel arithmetic reproduces the Python V0.50 vectors (BRC-001 960.00 / 660.00 / 300.00 / 31.25 % / 288.00 + 672.00 / 600.00; per-line rounding 1 + 1 = 2 minor units; 960.00 inclusive of 13 % = 849.56 + 110.44; 100 USD at 7.123456 = 712.35 CNY; payment tail 2 / 1 / 2; tiers 700.00 vs 600.00; margin floor at 880.00 vs 879.99). Two fuzz targets ran 30 s each against independent digit oracles.
- AC4: a context calling another context's transaction owner inside its own transaction gets `ErrTransactionConflict`.
- Migrations: an empty database migrates as the non-superuser `brant_migrator`, a second run applies nothing, an edited applied migration stops the run, a failed migration is not recorded.
- Authorization: AI and system actors never pass a human-only rule; a revocation that commits first denies the command; a command holding the guard row commits first and the revocation waits; FORCE RLS isolates tenants and companies (SQLSTATE 42501 on a foreign row).
- Relay: retry with backoff, abandonment after the failure budget without blocking the partition, SIGKILL crash drill with re-delivery after the lease and graceful SIGTERM.
- Spikes: see `docs/10_M0_ENGINEERING_BASELINE/` for the report. Option A of ADR-BR-004 leaves a commit window; option B (guard function in the downstream transaction) decides every commit order. Without a root lock, replace and convert both win in 200 of 200 races; with the root row locked `FOR UPDATE` first, exactly one wins in every race.

## Important boundaries

- Actor, tenant and company come from a verified OIDC access token, never from a request body. The verifier requires an explicit actor kind claim; a missing kind is never taken as human. No real identity provider has been connected yet; the tests use a local issuer.
- FORCE RLS on `app.tenant_id` and `app.company_id` protects against a missing or wrong scope in a query. SQL injection that can run `set_config` is outside its boundary.
- Each context has its own Bento transaction owner. A context reads another context before it opens its transaction, or re-checks a qualification through a guard function the upstream context publishes, called with its own executor (ADR-BR-004 option B, accepted in the simulated review). INQ reads PTY, CAT and EVD before its transaction (no guard lock on R01–R03).
- Lock order (ADR-BR-011, accepted in the simulated review): a command locks its own aggregate root `FOR UPDATE` first, then upstream guard rows `FOR SHARE`; upstream contexts never lock downstream rows.
- The relay delivers at least once; consumers deduplicate by event ID (`Idempotency-Key`). Leases compare wall-clock readings, so worker hosts need clocks that are slewed, not stepped: a WSL2 development host stepped its wall clock during one drill and re-delivered 1.45 s into a 3 s lease.
- A context subscribes only to the events of its upstreams in the Context Map (rule D1; a unit test checks every subscription against the generated allowlist). With `brant-worker -dispatch` each event reaches every subscribed consumer through the Inbox in the consumer context's own transaction, as `system:inbox.<consumer>`; the relay's partitions keep the events of one aggregate in order, a consumer's rejection dead-letters the event, and an event nobody subscribes to is settled as delivered.
- A delivery the relay gives up on is abandoned and stored as a dead letter in `brant_msg` in one transaction, then alerted; revocation, repudiation and risk event types alert as critical. A human holding `dead_letter.replay` replays it by event ID with the same event ID, so consumers deduplicate the replay like any redelivery.
- Applied migrations are never edited; every change is a new numbered file.
- An AI actor acts under a human-issued delegation that is re-checked at every step, and a command that needs a person's approval takes an approval grant bound to one call (command, request hash, object and version, expiry, single use); human-only commands stay human-only for AI actors. An AI actor's commands go through the AI gateway in process; every writing HTTP route refuses actor kind ai at the transport (PERMISSION_DENIED) before the body is read, so a token cannot call even a command that needs no approval grant (`rfq.save_draft` is one). The model service key is an environment variable only, kept if in a file in the git-ignored `.env`, never in a report, a log or the archive.

## Dependency lock qualification

`go.sum` is the complete module graph from `go mod tidy`; S1 added `github.com/go-jose/go-jose/v4`, so it is no longer identical to IDP-Cargo's. S4 added `github.com/digitorus/pdf` v0.3.0 (BSD-3-Clause, no dependencies of its own) for the PDF object layer of the restricted file extraction; only `internal/ai/ingest/pdftext` imports it (decision E-8, reviewed in the S4 A6 report). CI resolves it with `GOPROXY=direct` and runs `go mod verify` and `go mod tidy -diff`. S7-10 added `go.idp.xyz/idp-platform-go` v0.1.0-rc.1, the company's platform library (it depends on the Bento version Brant already pins and adds no other module to the graph); CI pins its version and its `h1:` sum as it pins Bento's. Promotion to an approved supply-chain baseline still needs review.

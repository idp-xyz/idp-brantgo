# Runbook: install, upgrade and look after an installation

For the person who operates Brant for one customer on one Linux host. What to do when the host is lost is
`ops/runbook-recovery.md`; when events lag, `ops/runbook-outbox-relay.md`.

> **Status.** Every command below was carried out on 2026-12-22 on one development host (Docker Engine 29.8.1, Compose
> 5.5.1), with a test identity provider, a test certificate and a store in a container. **NOT EXECUTED:** a customer's
> host, a public certificate, a real identity provider, a real store, a restart of the whole host, more than one host.
> Sizes marked *proposal* were not measured.

## 1. The release package

`idp-brant-<version>-linux-amd64.tar.gz` holds everything but the installation's own values:

| In the package | What it is for |
|---|---|
| `VERSION` | Version, commit and its time, Go, number of migrations, SHA-256 of the contract and of the workbench |
| `SHA256SUMS` | Of every other file: `sha256sum --quiet -c SHA256SUMS` |
| `bin/` | `brant-api`, `brant-worker`, `brant-migrate`, `brant-admin`; each answers `-version` |
| `web/`, `web.csp` | The workbench's files, and the hashes of its inline scripts for the content security policy |
| `migrations/`, `deploy/postgres/` | The database's schema, roles and grants |
| `deploy/container/`, `deploy/compose/`, `deploy/nginx/` | The images (nothing is compiled in them) and how they run together |
| `deploy/backup/`, `deploy/monitoring/` | Archive, backups and restore; Prometheus with the alert rules |
| `contracts/` | The API's contract and the list of refusal reasons |
| `ops/`, `README.md` | The runbooks; the README's paragraphs "Upgrading …" say what a migration asks for besides being applied |
| `sbom.cdx.json`, `licenses/` | The Go modules built in, with versions and licences |

`make release VERSION=1.0.0 WEB=<the workbench's dist/>` makes it from a clean commit, twice, and fails unless both have
the same bytes. Compare the package's SHA-256 with the one its maker names before unpacking it.

## 2. What an installation needs

- **A host**: Linux on x86-64 with Docker Engine 25 or later and Compose, started at boot; its clock synchronized; its
  disk encrypted, because the database's volume is not. *Proposal* for up to 30 people: 4 processors, 16 GB of memory,
  200 GB of SSD. Measured under light work: 576 MiB for the database with `shared_buffers` 512 MB, 26 to 32 MiB for each
  API process, 19 MiB for each relay, 51 MiB for Prometheus; three images of together 680 MB; about 12 kB of database for
  each command of the synthetic work.
- **A name and a certificate** for it. Ports 443 and 80 are reached by the people, nothing else.
- **An identity provider** over https that the people's browsers and this host reach. Its access tokens carry `iss`, `aud`,
  `sub` (the person's ID in Brant), `brant_tenant`, `brant_company` and `brant_actor_kind`, or claims of other names
  (section 8, `BRANT_API_FLAGS`). `ops/runbook-identity-provider.md` says what else it must deliver, and sets up Keycloak
  step by step.
- **A store for the backups** that speaks S3, in another building: a bucket of its own, and a key that may list, read,
  write and delete in this bucket and do nothing else. An idle installation writes a few kB a minute, a busy one about
  3 MB for each 16 MB of log; five full backups are kept.
- **A place for the copy of the secrets** that is neither the host nor the store: a password safe two people can open.
- **Outgoing connections** to the identity provider, the store and, if used, the mail server and the model service. While
  the images are built, also to `public.ecr.aws` and `cdn.alpinelinux.org`, and to Docker Hub for Prometheus. A host
  without them takes the images from another one (`docker save`, `docker load`) or from a registry of your own
  (`BRANT_IMAGES`): NOT EXECUTED.

## 3. First installation

Every version stays in a directory of its own; do not make a link that is moved from one to the next.

1. Unpack and check the package:

   ```
   tar -xzf idp-brant-1.0.0-linux-amd64.tar.gz -C /opt
   cd /opt/idp-brant-1.0.0-linux-amd64 && sha256sum --quiet -c SHA256SUMS
   ```

2. Make the installation's directory. It gets random passwords and the passphrase of the backups:

   ```
   deploy/compose/new-site.sh /etc/idp-brant
   ```

3. Fill it in. `site.env` explains every value.

   | File | What |
   |---|---|
   | `site.env` | Address, identity provider, store, hour of the backups, optional parts |
   | `secrets/backup_repository.conf` | The store's key: `repo1-s3-key`, `repo1-s3-key-secret` |
   | `tls/cert.pem`, `tls/key.pem` | The certificate with its chain, and its key |
   | `ca/ca.pem` | Only for a private authority of the identity provider, the mail server or the store |
   | `web/brant-config.json` | Names the provider to the workbench, which does not start without it (`ops/runbook-identity-provider.md`, section 3, step 6). An older workbench does not read it: its provider is built in (`VITE_OIDC_AUTHORITY`, `VITE_OIDC_CLIENT_ID`) |
   | `alertmanagers/*.yml` | Where Prometheus sends its alerts, as `[{targets: ["alerts.example.com:9093"]}]`; without one nobody is woken |

4. **Take the copy of the directory to its safe place now.** Without `secrets/backup_repository.conf` no backup can be
   read.
5. Build and start:

   ```
   site() { /opt/idp-brant-1.0.0-linux-amd64/deploy/compose/site.sh /etc/idp-brant "$@"; }
   site build
   site up -d --wait
   ```

   `up` starts the database, gives it its roles, migrates it, sets the grants and then starts two API processes, two
   relays (`-lanes=8`: eight events at a time), the backup agent and nginx. It ends when all are healthy; measured 25 s
   with the base images on the host. The first full backup follows within a minute.
6. Let the first company and its first person in (`brant-admin` without arguments lists its commands; its roles are those
   of the archive):

   ```
   site run --rm admin inbox -tenant t -company c
   site run --rm admin role -tenant t -company c -role company.admin -name 系统管理员 -templates administrator
   site run --rm admin assign -tenant t -company c -actor <sub of the person> -kind human -roles company.admin -data-scope company
   ```

7. Look: `https://<name>/readyz` answers `{"ok":true}`, the person can sign in, `site ps` shows every service healthy,
   `site exec backup pgbackrest info` shows a full backup, and Prometheus (port 9090 of the host's loopback, through an ssh
   tunnel) shows no alert.
8. Rehearse the recovery (`ops/runbook-recovery.md`, section 7) before the first real data.

## 4. Upgrade

A migration cannot be undone by going back to the old program: the way back is the database of before. So the order is
stop, back up, note the time, start.

1. Read what the versions between bring: `BRANT_MIGRATIONS` in both `VERSION` files, and the paragraphs "Upgrading …" of
   `README.md` for every migration in between. Some ask for something before the migration.
2. Rehearse it on a restored copy (`ops/runbook-recovery.md`, section 4): the new package's `site.sh` with the copy's
   directory, `up -d --wait`. The time `migrate` takes there is the time it will take.
3. Unpack the new version beside the old one, check it, compare its `site.env.example` with yours, and build its images
   while people work:

   ```
   new() { /opt/idp-brant-1.1.0-linux-amd64/deploy/compose/site.sh /etc/idp-brant "$@"; }
   new build
   ```

4. In the maintenance window:

   ```
   site stop web api relay mail agent tasks
   site exec backup /opt/brant/backup/agent.sh incr
   date -u '+%F %T+00'                       # note it: the way back leads here
   new up -d --wait
   ```

   Name only the parts that run. The migration refuses to begin while a process of the old version is connected, from
   another host too.
5. Look as in section 3, step 7; `new exec api wget -qO- http://127.0.0.1:9463/metrics | grep brant_build_info` names the
   version that runs.
6. For every company: `new run --rm admin inbox …`, and `agent`, `mail`, `channel` or `tasks` where they are used. If the
   release changes role templates, `role` again for each role of the company. Each may be repeated.

Measured: images built beside the running system in 18 s; from the stop to the first ready answer 15 s, with one
migration that creates indexes, on a database of 60 MB.

**A later PostgreSQL 16** comes with a release of Brant (`deploy/container/postgres.Dockerfile`) and is taken by the
same steps: stop, new image, the same volume. No dump, no restore, and no stanza upgrade in pgBackRest. Rehearsed from
16.12 to 16.16 (pgBackRest 2.57.0 to 2.60.1) on a database of 60 MB: 24 and 31 s from the stop to the first ready
answer, the backup before it included; all 345 tables equal; `pgbackrest check` passes; the next incremental backup
builds on the full one made before. The way back is the old package on the same volume, as long as nothing was migrated:
rehearsed too, 24 s, all 345 tables equal, and the older pgBackRest goes on with the newer one's backups. Read the
release notes of every version in between for what they ask to do by hand, a `REINDEX` for example. From 16.13 to 16.16
nothing concerns Brant, whose indexes are all B-trees and which has no column of type `character(n)` and no extension
but `plpgsql`.

**PostgreSQL 17 is not taken this way:** it cannot read the volume, and pgBackRest then does need a stanza upgrade. NOT
EXECUTED.

**The way back.** If nothing was migrated (`new logs migrate` says `0 applied`), `site up -d --wait` with the old package
is enough. Otherwise everything done since the noted time is lost:

```
new down
docker volume rm idp-brant_pgdata           # <COMPOSE_PROJECT_NAME>_pgdata
site run --rm restore '2027-01-16 20:05:11+00'
site up -d --wait
```

Rehearsed: 42 s, and all 345 tables equal to those before the upgrade. If people have worked with the new version, go
through the list of `ops/runbook-recovery.md`, section 5, first.

## 5. Start, stop, look

| To | Command |
|---|---|
| Stop everything | `site stop`. The API finishes its answers (10 s), a relay its events, the mail worker the mail in hand (up to 5 min) |
| Start again | `site up -d --wait` |
| See the state | `site ps`; `https://<name>/readyz` for a monitor outside (200, or 503 and 502 while no API process can work) |
| Read the logs | `site logs --since 30m api`. Each container keeps 10 files of 20 MB; nothing carries them off the host |
| See the alerts | Prometheus, `http://127.0.0.1:9090/alerts` |
| Remove the containers, keep the data | `site down` |

**`site down -v` deletes the database.** Never run it on an installation people work in.

After a restart of the host everything starts by itself, in any order: the processes try again until the database
answers. (Rehearsed by starting the containers in the wrong order.)

## 6. Passwords, keys, certificates

Change the file in the installation's directory, then:

| What | Then | Measured |
|---|---|---|
| A password of the database (`secrets/db_…_password`), a mail password, the model service's key | `site up -d --wait --force-recreate` | 15 s without service |
| The store's key (`secrets/backup_repository.conf`) | `site up -d --wait --force-recreate db backup`, then disable the old key | the database restarts |
| The passphrase of the backups | It cannot be changed for backups that exist. Name a new, empty bucket and a new passphrase, then `site up -d --wait --force-recreate`: the agent makes a full backup at once. Keep the old bucket and its passphrase until nobody needs its backups | new backup after 69 s |
| The certificate (`tls/`) | `site exec web nginx -s reload` | no interruption |

**Nothing warns before the certificate expires.** Put the day into a calendar, or have the renewal run the reload.
Renew the copy in the safe place after every change.

## 7. What has to be done, and how often

| When | What |
|---|---|
| Daily | Look at the alerts, if nobody is woken by them. `BrantArchiveBehind…`, `BrantBackup…` and `BrantDatabaseDisk…` come first: they decide what a lost host costs |
| Weekly | `site exec backup pgbackrest info`: a full backup of the last week, one of every day since. The agent reads the store back after each full backup; `BrantBackupDamaged` says when that failed, and its log names the files |
| Monthly | Updates of the host and of Docker; a new release brings those of the images |
| Quarterly | The four things of a recovery, and a restored copy (`ops/runbook-recovery.md`, sections 1 and 7) |
| When somebody joins, changes or leaves | `ops/runbook-identity-provider.md`, section 4. Its commands run here as `site run --rm admin …`; `revoke` closes an account at once |

## 8. Optional parts

They are off until `site.env` names them in `COMPOSE_PROFILES`; each has its section there.

| Profile | What runs | Before it starts |
|---|---|---|
| `monitoring` | Prometheus with the alert rules, on the host's loopback | nothing |
| `mail` | `brant-worker -mail`: one mail account of one company | `admin mail -tenant t -company c`; four files in `secrets/` |
| `agent` | `brant-worker -agent`: the AI agents of the companies named | `admin agent …`, budgets and delegations; `secrets/model_api_key` |
| `tasks` | `brant-worker -tasks`: starts, verifies and stops the tasks people work on | **Only a release whose `brant-worker -h` lists `-tasks`.** `admin tasks -tenant t -company c` |

`BRANT_API_FLAGS` passes further flags to `brant-api`: `-disable-crm` leaves leads and opportunities out. `-oidc-claim-actor`,
`-oidc-claim-tenant`, `-oidc-claim-company` and `-oidc-claim-actor-kind` name the claims of the identity provider. With the
Keycloak realm of `deploy/keycloak/`, `-oidc-claim-actor=brant_actor` is always needed; a provider that puts the person's ID
into `sub` needs none.

What a site needs beyond that, a second mail account for example, goes into `compose.override.yaml` in its directory.

## 9. What this does not do

- **More than one host.** The API processes and relays hold no state and may run anywhere they reach the database; a load
  balancer asks `/readyz`. The database is one server without a standby: when its host is lost, `ops/runbook-recovery.md`
  applies. NOT EXECUTED.
- Carry logs off the host, watch the certificate's end, or wake anybody without an Alertmanager.
- Remove or hand over the data of one tenant.

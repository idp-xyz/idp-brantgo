# Runbook: an installation is lost, or has to go back in time

What to do when the host of an installation (`ops/runbook-deploy.md`) is gone, or when its data has to go back to an
earlier moment. The steps were carried out by `scripts/dr-drill.sh`; the times are in section 6.

> **Status.** Rehearsed on one development host on 2026-12-22, with the store of the backups in a container of its own.
> **NOT EXECUTED:** a second building, a real store of an operator, a load balancer or a change of DNS, real
> certificates, people who are called at night. Who decides what (section 2) and the objectives are proposals for the
> owner.

## 1. What a recovery needs

The database is the only thing that cannot be made again. While an installation runs, its database

- sends every finished piece of its write-ahead log to the store; the backup agent finishes one every minute, at night
  too;
- is backed up every day at `BRANT_BACKUP_HOUR`, in full once a week; five full backups are kept, and the log since the
  oldest of them. So any moment of about the last five weeks can be restored;
- is encrypted before it leaves the host. The store sees no content.

A recovery starts from four things. Check once a quarter that each is where it should be and can be reached without
the lost host:

| What | Where it must be | Without it |
|---|---|---|
| The release package of the version that ran | with the operator, and with whoever delivers Brant | another package of the same version |
| A copy of the installation's directory: `site.env`, `secrets/`, `tls/`, `ca/`, `web/` | **neither on the host nor in the store of the backups**: a password safe that two people can open | `secrets/backup_repository.conf` holds the passphrase of the backups. **Without it every backup is worthless.** The rest can be made again |
| The store, and somebody who can lock out a key and issue a new one there | another building, another account | no recovery |
| A host with Docker, and the right to point the address of the installation to it | prepared or ordered within the recovery time | the time does not hold |

## 2. Who decides

| Role | Decides |
|---|---|
| Recovery lead (one person, named in advance, with a deputy) | that the site is given up; the moment to restore to; when the doors open |
| Operator | carries out section 3 and writes down the time of every step |
| One person per department (sales, purchasing, shipping, customs, finance) | works through that department's part of the list (section 5) and tells customers, suppliers and authorities |

Give the site up when it will not be back within an hour, or as soon as it is known that its disk is lost. Restoring
costs the last minute or two of everybody's work; waiting for a repair costs nothing but time. **Never let both run**:
two sites that take orders are two truths.

## 3. The steps

`site` stands for `deploy/compose/site.sh /etc/idp-brant` of the unpacked package.

1. **Lock the lost site out.** Disable its key at the store, so that it can never write into the archive again, even if
   it comes back. Turn the host off if it can be reached, and take its address away from it.
2. **Prepare the new host.** Unpack the package, check it (`sha256sum -c SHA256SUMS`), put the copy of the
   installation's directory at `/etc/idp-brant`. Issue a new key at the store and write it into
   `secrets/backup_repository.conf`. In `site.env`, take `mail` and `agent` out of `COMPOSE_PROFILES`: nothing may leave
   the house before section 5 is done.
3. **Build the images:** `site build`.
4. **Restore the database** into its empty volume: `site run --rm restore`. That takes the last backup and, when the
   database starts, everything the archive holds after it. To stop at a moment, name it, with its time zone:
   `site run --rm restore '2026-12-22 19:05:00+08'`.
5. **Start the database alone:** `site up -d --wait db`. It answers when it has replayed the log and takes writes.
6. **Make the list** of what the outside may know and this database does not:

   ```
   site exec -T db psql -U postgres -d brant -f /opt/brant/postgres/after-restore.sql > after-restore.txt
   ```

   `-v hours=8` looks further back than the usual four hours, `site exec -T -e PGTZ=Asia/Shanghai db …` writes local
   times. The list holds names, addresses and business data: treat it as such.
7. **Do what cannot wait** (section 5, questions 2 and 3): take rights away again that were taken away in the lost time,
   and move the number counters on:

   ```
   site run --rm admin counter -tenant t -company c -type quote -to 1040 -reason "site lost 2026-12-22 19:05, numbers up to 1012 seen"
   ```

   It says what would happen; with `-apply` it happens. The counter never goes back, the numbers that were passed over
   are never issued, and POL's audit trail keeps who (`system:pol.counter`), when and the reason.

   **Erase again every tenant that had left:** for each record in the folder of erased tenants whose `erased_at` is later
   than the restored moment, `ops/runbook-tenant-exit.md`, section 5. Nobody is let in, and no relay starts, before.
8. **Open the doors:** point the address to the new host, `site up -d --wait`, open `https://…/readyz` and sign in.
   Tell everybody what is missing: "everything after 19:03; your own last step was …" (question 11).
9. **Work through the rest of the list** (section 5). When questions 4 and 5 are answered, put `mail` and `agent` back
   into `COMPOSE_PROFILES` and run `site up -d --wait` again.
10. **Back up the new site in full:** `site exec backup /opt/brant/backup/agent.sh full`. It also reads the store back.
11. **Watch** that no alert stays (`ops/runbook-outbox-relay.md`, `deploy/monitoring/rules/`), and write down what was
    lost, how long each step took, and what was missing.

If a step fails, nothing before it has to be repeated. The restore refuses a volume that is not empty: remove the
volume with `docker volume rm <project>_pgdata` after making sure that it is not the one people work in.

## 4. Back to a moment, without a loss of the host

**To look something up**, or to fetch back what somebody deleted by mistake, restore a copy beside the running
installation. Give the copy a directory of its own with

- another `COMPOSE_PROJECT_NAME`, and other ports;
- `BRANT_DB_ARCHIVE_MODE=off`. **This one matters:** a copy that archives starts a new timeline in the archive of the
  installation people work in, and the next restore would follow the copy;
- a key for the store that may only read, if the store can do that.

Then run steps 4 and 5 and read what is needed with `site exec db psql -U postgres -d brant`. Start nothing else. Remove
the copy with `site down -v`.

**To take the installation itself back**, because something wrong was written over hours: stop it (`site stop`), make a
note of the moment, rename nothing and remove nothing but the database's volume, and go on with step 4. Everything after
the moment is lost, for everybody, and section 5 holds for all of that time. Talk it over with the owner first: it is
rarely better than correcting what was wrong.

## 5. What the outside knows and the restored database does not

Everything Brant does by itself is safe in the database, but part of what it does leaves the house. The lost objects
cannot be named: the restored database never heard of them. The list names what was under way before, and the last
thing known of every counter and account.

| Question in the list | What went out in the lost time | What to compare it with | What to do in Brant |
|---|---|---|---|
| 2 Rights | People were locked out, or got rights | the operator's notes of `brant-admin` | Repeat the commands, first those that took rights away |
| 3 Document numbers | Numbers were issued and printed | what customers and suppliers received; what people remember | `admin counter` (step 7), rather too far than too near. A gap in a number series is explained by the audit trail; two documents with one number are not |
| 4 Mails that leave when the worker starts | The mail left already, and would leave again | the message ID in the account's mailbox of sent mails | `mail.cancel` with the reason "left at … before the restore" |
| 5 Mail accounts | Mails of which nothing is known here | the mailbox of sent mails, from the time given | Tell the person who sent it. Received mails come in again by themselves |
| 6 Under way | A quotation, order, amendment, purchase order, supplier confirmation, booking, shipping document or claim went one step further | the person who did it; the mail or paper that went out | Do the step again. It gets a new number; send the new document and say that it replaces the old one |
| 7 Authorities | A declaration or a tax refund was submitted, or a receipt came in | the authority's own system, by the operation reference | Record what is there: `declaration_case.record_submission`, `.record_receipt`, `tax_refund_case.record_result`. Submit nothing again that is there |
| 8 Money | Payments were made or received and recorded | the bank's statement from the day given | `fund.record` for what is missing, with the bank's reference. **Pay nothing before the statement was read** |
| 9 General ledger | A batch was exported, and perhaps posted | the accounting system's vouchers | Compare before a batch is prepared again; if the voucher is there, `gl_export.record_posted` |
| 10 Model calls | Calls were made and charged by the model service | the service's own usage from the last call on | Nothing by hand: a call that was under way is settled as unknown and charged. Lower the budget's rest by the difference if it matters |
| 11 Every person's last step | Everything else: drafts, checks, approvals, blocks | the person | Done again by the person, first what restrained something |

Events between the parts of Brant need nothing: they are in the database and are delivered when the relay starts. If a
system outside takes Brant's events (`brant-worker -sink`), it has seen events of the lost time that will come again
under other identities: tell its owner.

## 6. Times and losses

Measured by `scripts/dr-drill.sh` on 2026-12-22 on one development host (20 processors, other work running beside it:
load 8 to 30), the base images and the package already there, four people writing without a pause until the site was lost:

| | Run 1 | Run 2 | Run 3 |
|---|---|---|---|
| PostgreSQL, pgBackRest | 16.12, 2.57.0 | 16.12, 2.57.0 | 16.16, 2.60.1 |
| Database at the loss | 150 MB | 81 MB | 57 MB |
| **Lost**: acknowledged commands, and the time they span | 477 of 8981, 5.8 s | 83 of 2883, 1.3 s | 282 of 989, 8.2 s |
| Numbers given out in the lost time; numbers that name two documents afterwards | 54; none | 8; none | 29; none |
| **From the loss to the first command of the same people** | **41 s** | **50 s** | **108 s** |
| of it: unpack and build | 11 s | 11 s | 19 s |
| restore the last backup | 10 s | 14 s | 24 s |
| replay the archive | 4 s | 6 s | 21 s |
| make the list, move the counters on | 7 s | 7 s | 9 s |
| start | 7 s | 10 s | 10 s |
| the first command, and before all this the removal of site A, which shares the host here | 2 s | 2 s | 26 s |
| A copy restored to a moment before the loss | 23 s, equal in 345 tables | 25 s, equal in 345 tables | not repeated |

Every stored hash still fits its row and no event was given up. In run 2 and run 3 a changed file and a missing segment in
the store were noticed. Run 3 restored from a full backup made by the older versions and an incremental one made by the
newer. It was slow because of the host, not because of the versions: right after it, both restored the same store in turn,
twice each, in 23 to 25 s, and started in 8 to 10 s.

People who write without a pause fill the log quickly, so little of it is open when the host is lost. **When less is
written, up to a minute is lost:** on an idle installation the last archived piece was never older than 60 s (90 samples in
5 minutes, a restart of the database included).

The objectives of the release specification are a loss of at most 15 minutes and a recovery within 4 hours. The
alert `BrantArchiveBehind` says when the store is more than 5 minutes behind.

What these times do not hold: noticing the loss and deciding; getting a host and the base images; changing DNS; a
database of real size (the restore reads it over the network, so its time grows with it: section 7 measures it); the hours
in which people work through section 5.

## 7. Practice

- **Every quarter** the four things of section 1 are looked up, and a copy is restored to a moment of the day before
  (section 4). Write down its time: it is the honest figure for this installation.
- **Every year, and before the first real use,** the whole of section 3 on another host, with the people of section 2.
- **Before every release** `scripts/dr-drill.sh run` (`ops/release-checklist.md`).

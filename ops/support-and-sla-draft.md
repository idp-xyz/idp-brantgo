# Support and service levels: a draft for the owner to decide

> **Status.** Draft of 2026-12-22, for internal use. **Every number marked P is a proposal that the owner has to decide;
> none has been offered to a customer.** What was measured says where. There is nobody on duty, no telephone number, no
> ticket system and no customer: whatever needs people is NOT EXECUTED.

## 1. What can be promised, because it is measured

A promise nobody can measure is a dispute. Each of these has a number the installation keeps itself, in Prometheus,
for 90 days (`deploy/monitoring/`).

| Promise | Proposal | Measured so far | Where the number comes from |
|---|---|---|---|
| Available in the service hours | P 99.5 % a month | nothing: no installation has run for a month | share of minutes with an API process that answers (query A) |
| Requests the system does not fail | P 99.9 % a month | nothing for a month | query B |
| Reads answered | P 95 % within 500 ms | 87 ms (P95) in the drill | query C; alert `BrantAPIReadLatencyP95` |
| Commands answered | P 95 % within 800 ms, up to 32 people at a time for each API process | 207 ms (P95) in the drill, 4 people | query C; alert `BrantAPICommandLatencyP95` |
| Work lost with the host (RPO) | P 15 minutes | 1 to 8 s in three drills with people writing; about a minute at most when little is written | alert `BrantArchiveBehind…`, `scripts/dr-drill.sh` |
| Back at work after the loss of the host (RTO) | P 4 hours in the service hours | 41 to 108 s in three drills, on a prepared host with a small database | `scripts/dr-drill.sh`; the customer's own rehearsal |

```
A  avg_over_time((sum(up{job="brant-api"}) > bool 0)[30d:1m])
B  1 - (sum(increase(brant_http_requests_total{route=~"/api/.*",status="5xx"}[30d])) or vector(0))
     / sum(increase(brant_http_requests_total{route=~"/api/.*"}[30d]))
C  histogram_quantile(0.95, sum by (le) (increase(brant_http_request_duration_seconds_bucket{route=~".*/commands/.*"}[30d])))
```

A is asked from inside the installation: it does not see that the customer's network or the certificate failed. A probe
from outside on `/readyz` would; nobody runs one yet.

**What the numbers forbid.** An installation is one host with one database and no standby. A month has 730 hours: 99.5 %
allows 3 h 39 min without service, 99.9 % allows 44 min. One lost host with a recovery of 4 hours breaks both in that
month. So either the promise is 99.5 % with the loss of a host counted by its own objective (RTO), as proposed, or a
standby database has to be built and rehearsed first. **Do not offer 99.9 % for the whole system today.**

## 2. Service hours

| | Proposal |
|---|---|
| Service hours | P working days 9:00 to 18:00, UTC+8 |
| Outside them | P only severity 1, by an on-call duty (section 6, option B) |
| Language | P Chinese and English |
| Ways in | P one address for tickets, one telephone number for severity 1. Neither exists |

## 3. Severities

The customer names the severity first; it is changed only by agreement.

| | What it means in Brant | First answer | Next word | Aim |
|---|---|---|---|---|
| **1** | Nobody can work, or data is wrong, lost or seen by the wrong company | P 30 min | P every hour | P working again within 4 h |
| **2** | A step of the business cannot be done and there is no way round it: no quotation, no order, no shipping document, no declaration record | P 2 h | P every 4 h | P a way round within 1 working day |
| **3** | A step is slow or awkward, or there is a way round | P 1 working day | P every week | P in a planned version |
| **4** | A question, a wish | P 2 working days | when there is news | — |

The times count in the service hours, for severity 1 at any hour if option B or C of section 6 is taken. They are times
to answer and aims, not promises of a repair: a cause outside Brant (section 5) is found with the customer, not removed.

A suspicion that one company sees another's data is always severity 1. The first step is to stop the API, not to look
for the cause.

## 4. Maintenance

| | Proposal | Basis |
|---|---|---|
| Regular window | P one evening a month, 20:00 to 22:00 UTC+8, announced 5 working days before | An upgrade took 15 s without service in the rehearsal, and the way back 42 s, on a database of 60 MB. The window is for the check afterwards and for databases of real size |
| Urgent repair of a security fault | P within 2 working days after a repaired version exists, announced 4 hours before | 23 published vulnerabilities are open today (`ops/release-checklist.md`, section 2): that promise starts with their repair |
| Versions supported | P the current one and the one before it | Migrations go forward only |

Announced maintenance does not count against the availability.

## 5. What the customer provides

- The host, its operating system, network, power and clock; the address, the certificate and its renewal.
- The identity provider, and who may sign in. Somebody who leaves is reported to the operator at once, who closes the
  account in Brant; the customer closes it at the provider on the same day.
- The store for the backups, in another building, and the bill for it.
- The safe place for the copy of the secrets, and **two people who can open it at night**. Without the passphrase nobody
  can restore anything, whatever is agreed here.
- One person who may decide that a site is given up, with a deputy; one person per department who goes through the list
  after a restore (`ops/runbook-recovery.md`, sections 2 and 5).
- A window for upgrades, and people who look at their work after each one.
- A way for support to reach the host, which the customer opens and which is logged; no standing access.

**Not covered:** the systems of customs, tax authorities, banks, carriers and insurers; mail providers; the model service
and what it answers; changes somebody made in the database by hand; what the support matrix calls not supported; a
passphrase that was lost.

## 6. What 7×24 takes in people

A week has 168 hours. One seat that is always staffed takes 168 / 40 = 4.2 people without a day of holiday or illness,
and between 5 and 6 with them (P: a quarter of the time away). A second seat, so that nobody decides alone at night,
doubles it.

| Option | What the customer gets | People it takes | What has to exist first |
|---|---|---|---|
| **A** Service hours only | Section 3 in the service hours | P 2, who stand in for each other | A ticket address; the runbooks |
| **B** Service hours, and on call for severity 1 | Somebody answers a severity 1 within 30 minutes at any hour | P 6 who take turns, each one week in six, with a second person behind | A telephone number that wakes people; an Alertmanager connected to it; a rota; pay for the duty; each has done the recovery drill once |
| **C** Always staffed | Somebody awake at any hour | P 10 to 12 for two seats | All of B, and shifts |

**Proposal: A for the first customers, B before anybody pays for "7×24", C only for a contract that pays for it.** Until
B exists, "7×24" may not stand in an offer.

An on-call person can do the technical part of a recovery alone (`ops/runbook-recovery.md`, section 3). They cannot
decide to give up a site, open the safe or work through the list of section 5: those are the customer's people, and they
have to be reachable too.

## 7. What the customer hears, and when

- After every severity 1: what happened, what was lost, what is changed, within P 5 working days.
- Every month: the numbers of section 1, the backups made and read back, open tickets.
- Every quarter: the time of the customer's own rehearsal of a restore. It is the only honest basis for the RTO.

## 8. What the owner has to decide

1. The numbers marked P in sections 1 to 6, or that a promise is dropped.
2. Option A, B or C, and from when.
3. What a missed promise costs: nothing is proposed here.
4. Whether a standby database is built before a promise above 99.5 %.
5. Who answers for data protection when support looks into an installation.
6. Who signs (`ops/release-checklist.md`, section 4).

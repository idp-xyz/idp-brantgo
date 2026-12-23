# Runbook: A tenant leaves

What to do when a customer ends its use of IDP Brant: the tenant is closed, takes all its data with it, the export is
checked, and after a waiting time the tenant is erased. No other tenant of the installation is touched (WBS S8-04).

> **Status.** Rehearsed on 2026-12-22 with synthetic tenants on one development machine and PostgreSQL 16.16: by the
> integration tests, and once with a tenant of 1.86 million rows (section 7). **NOT EXECUTED with a real tenant.** The
> rules of section 9 are public and were read by nobody with a legal training: have a lawyer look at them before the
> first exit.

## 1. The way

```
          close              events published            erase, 30 days later
open ──────────────▶ closing ──────────────▶ closed ──────────────▶ erasing ──────────────▶ erased
  ◀──────────────────── reopen ────────────────┘                    (goes on after a break)
```

| Day | Step | Who |
|---|---|---|
| 0 | The tenant asks in writing (section 2) | the person the contract names |
| 0 | Close, export, compare (section 3) | two operators |
| 1–5 | Hand over; the tenant checks and signs form A (section 10) | operator, the tenant |
| 30 | Both sides agree in writing that nothing is missing; erase (section 4) | the contract's owner, a third operator |
| about 65 | The last backup that knows the tenant has expired; form B is signed (section 5) | database administrator |

Closing deletes nothing, and until the erasure begins it can be taken back (section 6). The erasure cannot.

## 2. Before anything is typed

- **A written request** of the person the contract names for it, with the tenant's ID and all its companies. An e-mail
  from somebody's account is not enough: ring the number in the contract.
- **An approval** of whoever answers for the contract on our side.
- **What is open.** Closing stops everything at once: tasks, agents, mails somebody has released and the worker has not
  sent. Ask the tenant to finish or cancel these first. What is left open is counted in the record (`left_open`).
- **Three people for the commands**, or two at least: whoever compares did not make the export, whoever erases did not
  compare it. `-operator` puts each into the record. The tool believes what is typed: that the right people sat there is
  proven by the shell's own log.
- **Room for the export** on an encrypted disk that only the operators read. 1.86 million rows and 20,011 documents
  took 755 MB.
- `IDP_BRANT_MIGRATOR_DSN`, the login of the schemas' owner. The commands refuse every other role, the application's and
  a superuser's as well. In an installation of `ops/runbook-deploy.md`, `site run --rm -v /secure/T:/export tenant …` stands
  for `brant-admin tenant …` and has that login; the directory of the export is `/export` there, and belongs to the user the
  processes run as: `install -d -m 0700 -o 10001 -g 10001 /secure/T`.

Do not write a person's name into `-reason`: the record outlives the erasure. Name the contract or the request.

## 3. Closing and export

1. **Close.**

   ```
   brant-admin tenant close -tenant T -operator zhang.san -reason "contract 2026-018 ended, request of 2026-12-20"
   ```

   From this moment every token of the tenant is refused, whoever holds it. The tenant's consumers work on until its
   last event is published; then their grants end too, and the record says `"state": "closed"` and, in `erasable_from`,
   the first moment of the erasure: 30 days later, or `-days` for more.

   *"… events are still in the outbox"*: people are out, the tenant stays in `closing`. See that the relay runs
   (`ops/runbook-outbox-relay.md`), then give the same command again.

2. **Stop what serves only this tenant:** its mail worker, and its scopes in `-agent-scope` and `-task-scope`. Those of
   other tenants go on; a worker that starts again leaves out a tenant that has left and says so. At the identity
   provider, disable the accounts of the tenant's people.

3. **Export.**

   ```
   brant-admin tenant export -tenant T -out /secure/T
   ```

   The directory must be new or empty. It gets one CSV file for every table, every document in its original bytes with an
   index, the meaning of the columns, and a `README.txt` in Chinese for the receiver. An export that breaks off has no
   `manifest.json`: delete it and start again. (`-company C` exports one company. That is for other occasions: it allows
   no erasure.)

4. **Compare**, by a second person.

   ```
   brant-admin tenant verify-export /secure/T -compare -operator li.si
   ```

   It checks every file by itself, then reads the tenant from the database once more and compares every table and every
   document. `RECORDED` means: this export, named by the SHA-256 of its `manifest.json`, may be named in the erasure.

5. **Keep the record** with the contract, outside the installation: `brant-admin tenant status -tenant T > T-closed.json`.

6. **Hand over.** Encrypt the directory with something the receiver can open (7-Zip with AES-256 and encrypted names, or
   `gpg --symmetric`), and send the password another way. It holds personal data and business secrets. The receiver

   - checks the files as section 五 of its `README.txt` says and compares the SHA-256 of `manifest.json` with form A;
   - opens the tables of its own daily work and compares: how many orders, shipments and invoices, the last of each, a
     few documents;
   - signs form A.

   If something is missing, nothing is lost: the tenant is closed, not erased. Export again, or reopen.

## 4. The erasure

Not before the tenant has signed form A and the contract's owner has approved. **At night:** tables are locked for
writing while their rows go (section 7).

1. **Look first.** Without `-confirm` the command says what it would erase, table by table, and changes nothing.

   ```
   brant-admin tenant erase -tenant T -operator wang.wu -manifest-sha256 <the SHA-256 of form A>
   ```

2. **Erase**, and keep the record it prints.

   ```
   brant-admin tenant erase -tenant T -operator wang.wu -manifest-sha256 <…> -confirm T > T-erased.json
   ```

   It refuses a tenant that is not closed, an export that was not compared or is another one, rows that are not in the
   export, and a day before `erasable_from`. Only `-early-reason "…"` allows an earlier day, and the record keeps it:
   use it when the tenant asks for it in writing.

   It works through one schema after the other, each in a transaction of its own, and at the end looks into every table
   of the database for a row of the tenant. If it breaks off, for whatever reason, no guard is left open and no other
   tenant has lost anything: give the same command again.

3. **Put `T-erased.json` with the contract and into the folder of all erased tenants**, outside the installation. After a
   restore it is the only thing that can erase the tenant again (section 5).

4. **The database administrator** removes what is left in PostgreSQL's own books. Where a table is empty now, the
   planner keeps samples of its last values; only a superuser can delete them, and it harms nothing:

   ```sql
   DELETE FROM pg_statistic s USING pg_class c WHERE c.oid = s.starelid AND c.relkind = 'r' AND c.reltuples = 0;
   ```

5. Delete the operators' own copies of the export, unless the contract says that we keep one.

**The last tenant of an installation** is not erased with this command. Delete the installation: its volumes, its
backups, its logs.

## 5. What the erasure does not reach

| What | How long, and who sees to it |
|---|---|
| **Backups and the archived log.** With the deployment kit five weekly full backups are kept, and the log since the oldest. | At most five weeks after the erasure. The database administrator looks (`pgbackrest --stanza=brant info`): when the oldest backup is younger than `erased_at`, none can bring the tenant back. Only then form B is signed. |
| **A restore from such a backup brings the tenant back**, open or closed as it was then. | Before anybody is let in and before the relay starts, for every record in the folder of erased tenants whose `erased_at` is later than the restored moment: `brant-admin tenant erase -tenant T -operator wang.wu -record T-erased.json -confirm T`. The record stands in for the export and the waiting time. It is refused when something happened in the tenant after the closing it names. |
| **Exports that were handed over**, and documents and mails the tenant has sent | They are the tenant's and its partners'. |
| **What other systems were given**: events at a sink (`brant-worker -sink`), texts sent to the service of the AI model, files for the bookkeeping | Whoever runs these systems, by their contracts. |
| **Logs of our programs.** They name tenants, companies, tasks and records by their IDs and hold no names of people and no business text. | They go when the container is made anew or the files rotate. The Cybersecurity Law (网络安全法) asks for network logs to be kept for at least six months. |
| **The log of PostgreSQL.** When a constraint refuses a row it writes the whole row, whatever it holds. | The same. `log_error_verbosity = terse` keeps rows out of it; the deployment kit sets it. |
| **Freed space.** Deleted rows are gone for every query, but their bytes stay on the disk until something else is written there. | An encrypted disk is the answer. If a contract demands more: `VACUUM (FULL, ANALYZE)` of the tables in `erased_rows`, in a window: it locks each table completely. |
| **Accounts at the identity provider** | Its administrator deletes them. |
| **Records of other tenants that name this one**, as their customer for example | They are the other tenants' data. |
| **The record of the exit** (`brant_auth.tenant_exit`): the tenant's ID, times, the operators' codes, reasons, the hash of the export, rows per table | It stays: it proves the erasure and allows its repeat. |

The tenant's ID is free again after the erasure. Somebody who gets it starts empty, and the record of the erasure cannot
erase them. Better not to use it twice.

## 6. Taking a closing back

```
brant-admin tenant reopen -tenant T -operator zhang.san -reason "contract prolonged on 2026-12-28"
```

Exactly the accounts come back that the closing ended; people sign in again. **First look at the mails** that were
released before the closing: the mail worker sends them as soon as it starts. Then start what step 2 of section 3
stopped. What an agent had been handed is handed to it again by a person.

An export that was compared before counts no longer: the next closing needs its own.

## 7. What was measured

Development machine with 20 processors, other work running beside; PostgreSQL 16.16 in a container. The large tenant was
made from one finished order chain, multiplied 2,000 times: 160 tables with rows.

| | Two companies, one deal: 1,200 rows | One company: 1.86 million rows, 20,011 documents |
|---|---|---|
| Close | 1–2 s after the last event | 1 s |
| Export | 2.6 s | 9–19 s, 755 MB |
| Check without a database | 0.01 s | 3.5 s |
| Compare | 2.3 s | 10–15 s |
| Erase | 3 s | 59–74 s |
| Longest lock for writing (one schema) | 0.05 s | 7.5–8.8 s (`brant_evd`: 262,000 rows) |
| Most memory | — | 50 MB |

A second tenant that worked during the small erasure waited 0.1 s at the most. During the large one another tenant wrote
into `brant_evd` and read from it all the time: its longest write took 8.8 s, as long as the longest lock, 999 of 1,000
writes took at most 12 ms; its longest read took 8 ms. Reading is stopped only for the milliseconds in which the tool asks
each table for the tenant's companies. A lock is asked for in tries of 0.3 to 0.8 s, so that nobody queues behind it; if a
table stays in use for ten minutes the command gives up, and is given again.

## 8. When it is refused

| It says | Do |
|---|---|
| `another brant-admin tenant command is at work on T` | Wait for it. Nobody there: a session was lost; it ends when PostgreSQL notices. |
| `N events of T are still in the outbox` | Section 3, step 1. |
| `the export in … is not what was exported` | The list below it names each file. Copy it again from the original; if that is the one, export again. |
| `the database differs from the export` | Something changed since. In a closed tenant that must not happen: find out what (`brant_*.audit_event`) before exporting again. |
| `the database holds rows of T that are not in the export` | The same. |
| `role … is not the owner of a migrated Brant database` | `IDP_BRANT_MIGRATOR_DSN` names another role. |
| `… was in use for 10m0s, nothing of it was changed` | A transaction holds the table: a report, a backup with `pg_dump`. Give the command again when it is done. |
| `this is not the tenant that was erased` | `-record` after a restore: somebody worked in this tenant after the closing. Ask before anything else. |

## 9. What the tenant has to keep

After the erasure the tenant can only prove its business from the export. Say so when it is handed over. These periods
are the tenant's duty, not ours; looked up on 2026-12-22, **not reviewed by a lawyer**:

| What | How long | Rule |
|---|---|---|
| Accounting vouchers and books | 30 years; monthly and quarterly statements, bank statements and tax returns 10 years; annual statements for good. Counted from the day after the year's end. | [会计档案管理办法](https://www.gov.cn/zhengce/2015-12/11/content_5717189.htm) (财政部、国家档案局令第79号), articles 14 and 15. The table with the periods is not on that page; it was read [here](https://zh.wikisource.org/wiki/会计档案管理办法_(2015年)). |
| Books, vouchers, invoices, export documents and all that concerns taxes | 10 years | [税收征收管理法实施细则](https://fgk.chinatax.gov.cn/zcfgk/c100010/c5195082/content.html), article 29 |
| The documents filed for an export tax refund: contracts, transport documents, customs agency | 10 years, since 2026 | 出口业务增值税和消费税退（免）税管理办法, article 20, as the tax administration [explains it](https://fgk.chinatax.gov.cn/zcfgk/c100015/c5247421/content.html) |
| Business records of a Hong Kong company | at least 7 years | Inland Revenue Ordinance, section 51C ([IRD](https://www.ird.gov.hk/chs/tax/bus_rke.htm)) |

An export of CSV files is not by itself an electronic accounting archive in the sense of articles 8 and 9 of the first
rule. The tenant's accountants decide what they print or file.

**Personal data.** We process them for the tenant. When the contract ends, article 21 of the
[Personal Information Protection Law](https://www.cac.gov.cn/2021-08/20/c_1631050028355286.htm) (个人信息保护法) asks us to
give them back or delete them and to keep none; article 47 lets us store them, and do nothing else with them, while a law
asks for it. The waiting time and the backups need a sentence in the contract.

## 10. The forms

Two copies each, one for either side. Where the tenant prefers English, translate; the hash is what counts.

### 表 A　数据交接确认单

| 项目 | 内容 |
|---|---|
| 租户编号及全部公司 | |
| 租户申请（日期、申请人、文号） | |
| 关闭时间（记录中的 closed_at） | |
| 导出时间（manifest.json 的 exported_at） | |
| manifest.json 的 SHA-256 | |
| 表数、总行数、原件数（verify-export 的输出） | |
| 关闭时未办结的事项（记录中的 left_open） | |
| 交接方式、加密方式、密码送达方式 | |
| 最早清除日期（记录中的 erasable_from） | |

租户确认：

- [ ] 已收到上述导出，并按其中 README.txt 第五节核对，manifest.json 的 SHA-256 与本单一致。
- [ ] 已打开文件，抽查了订单、出运、结算和单据原件，内容完整、可以读取。
- [ ] 已知悉：清除后系统中不再有本租户的数据，无法恢复；会计、税务、报关等资料的保存义务由租户承担。
- [ ] 已知悉：备份中的数据最迟在清除后五周到期；本公司保留一份不含业务内容的清除记录。
- [ ] 同意自最早清除日期起清除。　　□ 要求提前清除，理由：＿＿＿＿＿＿＿＿

| | 租户 | 本公司 |
|---|---|---|
| 姓名、职务 | | |
| 签字、盖章 | | |
| 日期 | | |

### 表 B　数据清除确认单

| 项目 | 内容 |
|---|---|
| 租户编号 | |
| 清除开始、完成时间（记录中的 erasing_at、erased_at） | |
| 清除总行数（记录中 erased_rows 之和） | |
| 所依据导出的 SHA-256（与表 A 一致） | |
| 导出、比对、清除的执行人（三人或至少两人） | |
| 最后一份含本租户数据的备份到期时间，核对人 | |
| 数据库统计信息清理时间，执行人 | |
| 身份提供方账号删除时间，执行人 | |
| 本公司所存导出副本的处理 | □ 已删除　□ 按合同保留至＿＿＿＿ |

| | 执行人 | 合同负责人 |
|---|---|---|
| 姓名、职务 | | |
| 签字、盖章 | | |
| 日期 | | |

# 在 `1373ea6` 上的本机门禁（分支 s7/12c-fulfilment-numbers，S7-12 第 3 批）

以下命令由**代码单元**在 2026-12-09 执行，在 `1373ea6`（第 3 批的最后一个提交，评审轮之后）、干净的工作树上；环境是这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链（go.mod 的 toolchain 指令是 go1.26.5）、PostgreSQL 16 容器 `brant-pg16-s712c`（端口 56820，门禁之前重新建立，事后连同数据卷删除）。**档案单元没有重跑其中任何一项**；结果取自代码单元的报告，并核对了它日志的结尾（提交号、各门禁的退出、集成的测试数、评测的合计）。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `BRANT_PG_CONTAINER=brant-pg16-s712c BRANT_PG_PORT=56820 scripts/dev-postgres.sh` | 0 | “150 applied, 0 already recorded”，再执行一次 “0 applied, 150 already recorded” |
| `CI=true make check` | 0 | lint `0 issues.`；单元测试通过（AI 工具清单与执行包的钉住值在其中）；dependency-check 无违规。**主导者在 `1373ea6` 上另跑了一次，退出 0** |
| `CI=true make integration PG_PORT=56820 SHARDS=4` | 0 | `internal/bootstrap` “all 1009 tests passed, each exactly once, in its own shard (257 + 252 + 235 + 265)”；其余 222 个包退出 0；墙钟 602 秒 |
| `CI=true make ai-eval PG_PORT=56820`（脚本化） | 0 | 运行 `20261209T094036Z`：17 族 × 5 次，85／85 通过（`an06` 5／5）；执行包 `q01.agent` 的哈希是钉住的 `145cf2ae…251c21`。`summary.md` 与 `report.json` 原样在 `05_scripted_eval-20261209T094036Z/`。这是脚本化运行，不是真实模型评测 |

**评审轮之前的树。** `50799ae` 上同样的门禁也都退出 0（集成 1007 个测试；脚本化评测 85／85）；评审轮加了两个测试（QLT 的循环测试与证明 `waiters()` 只数测试自己会话的测试），所以是 1009。

**重新准备的循环被证明在起作用。** 把 QLT、CNX、STK 的重试次数临时设为 0（事后用 `git checkout` 复原），三个测试失败：`TestARecordingPreparedBeforeTheReinspectionThatMakesRoom`、`TestADeclarationRevisedAndConfirmedAtOnce`、`TestAnIssuePreparedBeforeTheStockArrives`，各答 `VERSION_CONFLICT`（在 `/args/inspection_id`、`/args/declaration_id`、`/args/movement_id`）。FUL 与 CLM 的事务不会重新判定准备阶段拒绝过、之后又能通过的东西，循环留着作为防护。

**两个方向的二进制（实际运行，代码单元）。** `main` `d3ab79f` 用 `git archive` 取出，在单元的容器里另建一个数据库，由 `main` 的 `pg-prepare.sh` 准备（145 个迁移）：

| 运行 | 结果 |
|---|---|
| `main` 的 6 个测试在 `main` 的结构上 | 退出 0，6 个通过，留下旧二进制写的行 |
| 本分支的测试在 `main` 的结构上 | 退出 1：五个在第一次读写改过的表时失败（`column "number" does not exist`，42703）；对照测试通过 |
| 本分支的 `pg-prepare.sh` | 退出 0：“5 applied, 145 already recorded”，再执行一次 “0 applied, 150 already recorded”；旧二进制写的行（9 份检验、5 份出运、2 份报关案、8 条库存流水、2 份索赔）没有号 |
| `main` 的测试在迁移后的结构上 | 退出 1，各自停在碰到的第一条取号命令：四条链停在检验（“brant_qlt: an inspection is recorded with its number”，23000），STK 的测试停在入库（“brant_stk: a goods receipt, goods issue or stock adjustment is recorded with its number”）；对照测试通过。出运、报关案、索赔的守卫 `main` 的链碰不到（它们要先有检验），由单独的语句测试证明 |
| 本分支的测试在迁移后的数据库上 | 退出 0，11 个通过，旧行都在 |

**在演示数据上的一次运行（不是测试）。** 主导者用 `scripts/pg-prepare.sh`（先 `brant-migrate`，再执行一次应当什么都不应用的 `brant-migrate`，再执行授权文件）把 `qlt/000005`、`ful/000015`、`cnx/000011`、`stk/000002`、`clm/000002` 应用到负责人演示数据库的一份副本上：第一次 5 个已应用，第二次 0 个。

## CI 修正 `27fc6b6` 与它的运行（100 个连接）

拉取请求 #32 在 GitHub 上第 6 片（普通与竞态）失败（`03_github_actions.md`）。`27fc6b6`（在 `1373ea6` 上，只改测试）让每个测试只开一个迁移角色连接池，在它第一次用到时开、测试结束时关；让锁等待的会话保留它们自己的连接池。这个测试单独运行时连接数从 92 个（然后被拒）降到峰值 5 个。同一提交把 `TestAnInspectionsNumberAcrossARollbackAndARace` 的竞态挪到它自己的受检对象上：在原来已用掉 50 的受检对象上，排在后面的那份重复记录被判 `INSPECTION_QUANTITY_EXCEEDED`（单独重复 40 次失败 4 次）；挪开之后 40 次全过。QLT 的行为没有改（见设计文件 6.7 的未决项）。

以下由**代码单元**在 2026-12-09 执行，容器 `brant-pg16-s712c` 以 `BRANT_PG_MAX_CONNECTIONS=100` 新建（`SHOW max_connections` = 100），事后连同数据卷删除；**档案单元没有重跑**，结果取自代码单元报告的 “CI fix” 一节：

| 命令 | 树 | 退出 | 见到的 |
|---|---|---|---|
| `CI=true scripts/test-shards.sh shard integration 6 6` | `1373ea6` | 1 | `TestWaitersCountsOnlyTheTestsOwnSessions` 在第 155 行，与 CI 同样的错误；其余 182 个通过 |
| 同上 | `27fc6b6` | 0 | 第 6 片 183 个测试全部通过 |
| `CI=true scripts/test-shards.sh shard race 6 6` | `27fc6b6` | 0 | 183 个全部通过 |
| `CI=true make integration PG_PORT=56820 SHARDS=4` | `27fc6b6` | 0 | 1009 个测试（257＋252＋235＋265）全部通过，每个恰好一次；其余 222 个包退出 0；墙钟 1163 秒 |
| `CI=true make check` | `27fc6b6` | 0 | `0 issues.`；dependency-check 无违规。**主导者在合并后的 `df95321` 上另跑了一次，退出 0** |

修正之前的一个中间提交在同一容器上跑完整的集成时，失败的是上面那个 QLT 竞态测试（不是连接错误）；修正时每秒采样一次，整台服务器的峰值是 38 个客户端连接。脚本化评测没有在 `27fc6b6` 上重跑（只改了测试）。

**本机测试容器的连接数，由负责人定（未决）。** CI 每个作业一台 PostgreSQL（100 个连接，97 个可用）；本机 `make integration SHARDS=4` 让四片与其余的包共用一台服务器。本机整台设 100 比 CI 略严（五个运行同时到峰值时本机可能失败而 CI 不会），对单个测试则一样严；完全照 CI 的做法是服务器保持 300，每片的数据库设 `CONNECTION LIMIT 97`，其余的包用单独的数据库（现在它们与第 1 片共用）。现在没有改。

## 这些门禁里证明了什么（测试在 `internal/bootstrap` 的 `qlt_number_`、`ful_number_`、`cnx_number_`、`stk_number_`、`clm_number_`、`fulfilment_number_migration_` 各文件）

- 七种单据各在设计的命令上取一次号：被拒的命令不占号（包括读者看不见的单据）；第一次成功取 `<前缀>-<年>-00001`；同一命令再发被重放，另一个键下的同一请求得到回答（不取第二个号），同一 ID 下的另一个请求被拒；读取、列表与事件带它；POL 的发号记录；目录。复检取自己的号，被取代的保留它的；出运取消与确认之后号还在；海关的报关单号与我方的号并列；出运的出库与交接的流水没有号；索赔退货之后号还在。
- 回滚之后用同一个键再发得到同一个号；两条命令为一份新单据同时到达（两个键）只有一份单据、一个号。
- TRD 的订单行被占着时，出运的号照样发出，准备阶段随后在事务里的 OrderGuard 处等（设计文件 3.8）。
- 重新准备：报关案的修订与确认同时到达、出库在货到之前准备、复检腾出余量之前准备的检验——都没有内部错误，最后带号完成。
- 没有规则、两条规则、规则的号用完、执行人缺 `number.issue`：七种单据都在单据的成员上答 POL 的代码，理由写明该怎么做，什么都没写下；换一条更宽的规则后命令通过。
- 改动之前的检验、出运、报关案、库存余额与索赔，用今天的命令继续办理，都不取号。
- 经 HTTP：七条命令带 `sequence_ref` 时被拒（`SCHEMA_INVALID`）；出运、订单履约与报关案的读取与列表带 `number`；没有规则的立案是 422 `CONFIG_NOT_ACTIVE`，在 `/args/claim_id`，带 POL 的理由。
- 五个迁移按 `brant-migrate` 的方式应用到由各上下文命令写出、两个租户的旧数据上：都能应用，行都保留，没有一行被编号；旧二进制不带号的写入被各自的守卫拒绝，它的其余写入通过；改号被拒；交接流水带号被拒；草稿报关案只有确认才能带号。
- 测试共用的 `waiters()` 只数在等测试自己持有的那一行的会话（`TestWaitersCountsOnlyTheTestsOwnSessions`；换回旧的查询时它失败），第 1、2 批用它的测试都已重跑通过。

## 没有执行

GitHub Actions：第一稿随 #32 推送过（`03_github_actions.md`），修正之后的树没有远程运行；脚本化评测在 `27fc6b6` 上；`make race`、`make ai-eval-live`、`make eer-live`；负载套件；在租户自己的数据库上发布 S7-12 第 3 批；STK、CLM、MFG 的 HTTP 读取（没有，已定以后一起做）。进程日志与 `trace/` 不进本目录。

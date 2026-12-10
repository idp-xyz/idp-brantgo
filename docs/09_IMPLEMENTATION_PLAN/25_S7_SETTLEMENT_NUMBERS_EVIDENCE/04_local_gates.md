# 在 `bbeba5e` 上的本机门禁（分支 s7/12d-settlement-numbers，S7-12 第 4 批）

以下命令由**代码单元**在 2026-12-09 执行，在 `bbeba5e`（第 4 批的最后一个提交，评审轮之后；`main` `d0be7dd` 已由主导者合并进分支，合并提交 `8008bbc`）、干净的工作树上；环境是这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链（go.mod 的 toolchain 指令是 go1.26.5）、PostgreSQL 16 容器 `brant-pg16-s712d`（端口 56830）。**这一批起容器以 `BRANT_PG_MAX_CONNECTIONS=100` 新建（`show max_connections` 为 100，与 CI 相同）**，门禁之前重新建立，事后连同数据卷删除。**档案单元没有重跑其中任何一项**；结果取自代码单元的报告，并核对了它日志的结尾（提交号、连接数、各门禁的退出、集成的测试数、评测的合计）。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `BRANT_PG_MAX_CONNECTIONS=100 BRANT_PG_CONTAINER=brant-pg16-s712d BRANT_PG_PORT=56830 scripts/dev-postgres.sh` | 0 | “151 applied, 0 already recorded”，再执行一次 “0 applied, 151 already recorded” |
| `CI=true make check` | 0 | lint `0 issues.`；单元测试通过（AI 工具清单与执行包的钉住值在其中）；dependency-check 无违规。**主导者在 `bbeba5e` 上另跑了一次，退出 0** |
| `CI=true make integration PG_PORT=56830 SHARDS=4` | 0 | `internal/bootstrap` “all 1028 tests passed, each exactly once, in its own shard (262 + 254 + 244 + 268)”；其余 222 个包退出 0；墙钟 628 秒 |
| `CI=true make ai-eval PG_PORT=56830`（脚本化） | 0 | 运行 `20261209T125047Z`：17 族 × 5 次，85／85 通过（`an06` 5／5）；执行包 `q01.agent` 的哈希是钉住的 `145cf2ae…251c21`。`summary.md` 与 `report.json` 原样在 `05_scripted_eval-20261209T125047Z/`。这是脚本化运行，不是真实模型评测 |

**评审轮之前的树。** 代码单元在 `f019c20` 上跑过两次同样的门禁：`make check` 与脚本化评测都通过，集成两次都只有一个失败，`TestAnInspectionsNumberAcrossARollbackAndARace`（QLT，第 3 批的测试；单独重复 30 次，在基础树 `4ae5dc6` 上失败 11 次，在 `f019c20` 上失败 7 次）。范围之外的修正 `f4a90fc` 之后（`f4a90fc` 上 1027 个测试全部通过，30 次重复 0 次失败），评审轮又把这个竞态测试做成确定的。评审轮加了一个测试，所以是 1028。

**评审轮的修正被证明在起作用。** 拿掉各自的修正（事后复原）时，三个测试失败：为已结清的补救退款（“refunds of a settled remedy took numbers: 4 payment vouchers, want 1”）、检验的竞态（`INSPECTION_QUANTITY_EXCEEDED`）、改动之前的单据继续办理时 POL 被问的次数（“POL was asked for 3 numbers … want 2”）。

**重新准备的循环与“准备阶段不锁上游”。** 把重试上限设为 1（事后复原），五个循环测试都失败（`VERSION_CONFLICT` 在 `/args/credit_note_id`、`/args/adjustment_id`、`/args/charge_id`、`/args/statement_id`、`/args/fund_record_id`）；把 POL 的 ConfigGuard 放进准备阶段（事后复原），“银行账户的修订被占着时收款单的号照样发出”的测试失败（“0 numbers of fund_receipt, 1 sessions waiting”）。

**两个方向的二进制（实际运行，代码单元）。** 基础树 `4ae5dc6` 用 `git archive` 取出，在单元的容器里另建一个数据库：

| 运行 | 结果 |
|---|---|
| 基础树的 6 个测试在基础树的结构上 | 退出 0，6 个通过 |
| 本分支的测试在基础树的结构上 | 退出 1：九个 STL 测试在第一次读写改过的表时失败（`column "number" does not exist`，42703）；对照测试通过 |
| 本分支的 `pg-prepare.sh` | 退出 0：“1 applied, 150 already recorded”，再执行一次 “0 applied, 151 already recorded”；旧二进制写的行（9 份对账单、11 条资金记录、2 份贷项、2 份调整、1 份费用）没有号 |
| 基础树的测试在迁移后的结构上 | 退出 1，各自停在碰到的第一条取号的写入（“brant_stl: a statement is confirmed with its number” 两个，“brant_stl: a fund record is recorded with its number” 三个，23000；其中一个在它的期初条目通过之后）；对照测试通过 |
| 本分支的测试在迁移后的数据库上 | 退出 0，10 个通过，旧行都在 |

**在演示数据上的一次运行（不是测试）。** 主导者用 `scripts/pg-prepare.sh` 把 `stl/000012` 应用到负责人演示数据库的一份副本上：第一次 1 个已应用，第二次 0 个；那里的单据类型目录报告 26 种单据都有命令取号。

## 这些门禁里证明了什么（测试在 `internal/bootstrap` 的 `stl_number_`、`stl_number_loop_`、`stl_number_review_`、`stl_number_http_`、`settlement_number_migration_` 各文件与 `settlement_number_refs_test.go`）

- 七种单据各在设计的命令上取一次号：被拒的命令（包括读者看不见的单据）不占号；销售与采购对账单分开计数；六种资金记录的七条（退回的汇款两个方向各一条）按方向取收款单或付款单的号；号随冲销、差额处理、核销保留；冲销释放的行再结一次取新号；读取、列表与事件带它。
- 单据决定类型：POL 的发号记录里，一份对账单 ID 只有它种类的号，一条资金记录 ID 只有它方向的号；缺了付款单的规则，收款照样登记、退款被拒；缺了供应商对账单的规则，销售对账单照样确认、采购对账单被拒。
- 期初余额不取号，POL 一个号都没发；之后的资金记录取 RV-1、PV-1。
- 回滚之后用同一个键再发得到同一个号；两条命令同时到达只有一个成功、一个号。
- 没有规则、两条规则、规则的号用完、执行人缺 `number.issue`：七种单据都在单据的成员上答 POL 的代码，理由写明该怎么做，什么都没写下；换一条更宽的规则后命令通过。
- 改动之前的单据继续办理（贷项确认与核销、资金记录的处理与冲销、费用分摊、调整确认、对账单冲销）都不取号，POL 只为新的贷项与调整发了两个号。
- 经 HTTP：五条命令带 `sequence_ref` 时被拒（`SCHEMA_INVALID`）；十个读取与列表带 `number`；没有收款单规则的登记是 422 `CONFIG_NOT_ACTIVE`，在 `/args/fund_record_id`，带 POL 的理由。
- `stl/000012` 按 `brant-migrate` 的方式应用到由 STL 的命令写出、两个租户的旧数据上：能应用，行都保留，没有一行被编号；旧二进制不带号的写入被守卫拒绝，它的期初、驳回与开票通过；改号、去号、给期初条目编号、驳回带号都被拒。
- 业务引用就是单据的标识：命令拒绝一个标识，当且仅当 POL 也拒绝它作为业务引用。

## 没有执行

GitHub Actions（这条分支没有推送）；`make race`、`make ai-eval-live`、`make eer-live`；负载套件；在租户自己的数据库上发布 S7-12 第 4 批。进程日志与 `trace/` 不进本目录。

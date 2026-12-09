# 在 `c1b38ea` 上的本机门禁（分支 s7/12b-purchase-numbers，S7-12 第 2 批）

以下命令由**代码单元**在 2026-12-09 执行，在 `c1b38ea`（第 2 批的最后一个提交，两轮评审之后）、干净的工作树上；环境是这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链（go.mod 的 toolchain 指令是 go1.26.5）、PostgreSQL 16 容器 `brant-pg16-s712b`（端口 56810，门禁之前重新建立，事后连同数据卷删除）。**档案单元没有重跑其中任何一项**；结果取自代码单元的报告，并核对了它日志的结尾（提交号、`make check` 与集成的退出、集成的测试数、评测的合计）。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `BRANT_PG_CONTAINER=brant-pg16-s712b BRANT_PG_PORT=56810 scripts/dev-postgres.sh` | 0 | 应用全部迁移，再执行一次什么都不应用 |
| `CI=true make check` | 0 | lint `0 issues.`；单元测试通过（AI 工具清单与执行包的钉住值在其中）；dependency-check 无违规。**主导者在 `c1b38ea` 上另跑了一次，退出 0** |
| `CI=true make integration PG_PORT=56810 SHARDS=4` | 0 | `internal/bootstrap` “all 973 tests passed, each exactly once, in its own shard (251 + 233 + 228 + 261)”；其余 222 个包退出 0；墙钟 10 分 13 秒 |
| `CI=true make ai-eval PG_PORT=56810`（脚本化） | 0 | 第一次运行 `20261209T062200Z`：17 族 × 5 次，85／85 通过（`an06` 5／5）；执行包 `q01.agent` 的哈希是钉住的 `145cf2ae…251c21`。`summary.md` 与 `report.json` 原样在 `05_scripted_eval-20261209T062200Z/`。这是脚本化运行，不是真实模型评测 |

## 目录修正 `a01629d` 的门禁（定向）

`a01629d`（在 `c1b38ea` 上）只改单据类型目录的数据与测试：`supplier_rfq` 的 `numbered_by` 加上 `supplier_rfq.record_issued`；`TestEveryCommandThatAsksForANumberIsInItsTypesNumberedBy`（单元测试，在 `make check` 里）代替按类型对照的旧测试，它读代码里每一个取号请求（13 个：8 个按类型、5 个指定序列），在 `c1b38ea` 的目录上只在 `supplier_rfq.record_issued` 一处失败。它的门禁由代码单元执行，是定向的；**完整的集成与脚本化评测没有在它上面重跑**。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `scripts/dev-postgres.sh`（`brant-pg16-s712b`，56810） | 0 | 应用全部迁移，再执行一次什么都不应用 |
| `CI=true make check` | 0 | lint `0 issues.`；单元测试通过（新测试在其中）；dependency-check 无违规。**主导者在合并后的文档分支 `a46d1a1` 上另跑了一次，退出 0** |
| `go test -tags integration`，目录与供应商询价，两次定向运行 | 0、0 | 19 个测试通过：第一次 16 个（目录的测试、按类型发号、标准方案、草稿的发布判定、`sup_number_` 的测试、供应商询价的迁移与旧二进制、`TestTheSupplierRfqNeedsNumberIssue`、`TestSupplierRfqIssueAndAnsweringOffer` 等），第二次 3 个（`TestNumberingReadsAnswerWhatTheirSchemasSay`、`TestTheJobsThatRunNumberedCommandsTakeANumber`、`TestASaveAndAnIssueOfAnOldDraftAtOnceEndWithItsNumber`） |

**评测族 `an06` 在更早的树上。** 第一轮评审之后的树 `acdfd5c` 上，同样的评测前两次各是 84／85：每次都是一个 `an06` 试次的 `brant-api` 绑不上端口（“address already in use”），第三次 85／85。代码单元的分析（评测框架先要一个临时端口再交给 `brant-api`，绑定之前端口可能被别的连接占去）见设计文件 6.6；框架没有改。

**两个方向的二进制（实际运行，代码单元）。** `main` `17ec313` 用 `git archive` 取出，在单元的容器里另建一个数据库，由 `main` 的 `pg-prepare.sh` 准备（142 个迁移）：

| 运行 | 结果 |
|---|---|
| `main` 的 5 个测试在 `main` 的结构上 | 退出 0，5 个通过，留下旧二进制写的行 |
| 本分支的测试在 `main` 的结构上 | 退出 1：四个在第一次读改过的表时失败（`column "number" does not exist`，42703）；对照测试通过 |
| 本分支的 `pg-prepare.sh` | 退出 0：“3 applied, 142 already recorded”，再执行一次 0 个；旧二进制写的行（1 份供应商询价、1 份变更、2 份交付、5 份委外单）没有号 |
| `main` 的测试在迁移后的结构上 | 退出 1，各自停在取号的那条命令（“a supplier RFQ is saved with its number”“change change.1 (approved) changes only along SM-PUR-COMMITMENT-CHANGE”“delivery delivery.1 is verified only with its number”“a subcontract is issued with its number”，23000）；之前的步骤都跑了；对照测试通过 |
| 本分支的测试在迁移后的数据库上 | 退出 0，9 个通过 |

**在演示数据上的一次运行（不是测试）。** 主导者用 `scripts/pg-prepare.sh`（先 `brant-migrate`，再执行一次应当什么都不应用的 `brant-migrate`，再执行授权文件）把 `sup/000004`、`pur/000008`、`mfg/000002` 应用到负责人演示数据库的一份副本上：第一次 3 个已应用，第二次 0 个。

## 这些门禁里证明了什么（测试在 `internal/bootstrap` 的 `sup_number_`、`pur_number_`、`mfg_number_`、`number_permission_`、`purchase_number_migration_`、`purchase_before_release_` 各文件与 `purchase_number_refs_test.go`）

- 四种单据各在设计的命令上取一次号：被拒的请求不占号；之后的保存、发出、关闭、更正的核实都保留它；POL 只发一个；读取、列表、按号过滤、事件、目录都带它；取消的变更没有号。
- 回滚之后用同一个键再发得到同一个号；两条命令同时到达只有一个号；决定与应用同时到达，应用要么带号完成、要么得到登记过的拒绝，从不是内部错误。
- 没有规则、两条规则、规则的号用完：POL 的代码在单据的成员上，什么都没应用、核实、发出或取号；已有号的交付在没有规则时仍能核实更正。
- 执行人没有 `number.issue`：九条命令（第 2 批五条、第 1 批三条与 `order.document.generate`）都在单据的成员上答 `PERMISSION_DENIED`，理由写明 `number.issue`。
- 改动之前的供应商询价草稿在下一次保存或发出时取号（保存与发出同时到达，两种先后都只得到 POL 持有的那一个号）；已发出的旧询价不取号。改动之前核实、发布之后更正并核实的交付取号；公司没有规则时批准、之后在新发布的规则下应用的变更取号；改动之前下达的委外单不取号。
- 别的上下文的一行被另一个事务占着时，变更的应用、合同变更的应用与订单生效的号都照样发出，命令随后在自己的事务里等；被上游守卫拒绝的生效把号留给下一次生效。这三个测试在评审轮之前的代码上都失败。
- 三个迁移按 `brant-migrate` 的方式应用到由各上下文命令写出、两个租户的旧数据上：都能应用，行都保留，没有一行被编号；旧二进制以应用角色的写入被拒。
- 经 HTTP：四条命令带 `sequence_ref` 时被拒（未知成员）；读取满足 OpenAPI 的 schema；没有规则时 422 在 `/args/id`，带 POL 的理由。
- 业务引用就是单据的标识，命令接受的每一个标识都是 POL 原样接受的业务引用。

## 没有执行

GitHub Actions（这条分支没有推送）；`make race`、`make ai-eval-live`、`make eer-live`；负载套件（它的循环不包含这四条命令）；在 `a01629d` 上的完整集成与脚本化评测；在租户自己的数据库上发布 S7-12 第 2 批。进程日志与 `trace/` 不进本目录。

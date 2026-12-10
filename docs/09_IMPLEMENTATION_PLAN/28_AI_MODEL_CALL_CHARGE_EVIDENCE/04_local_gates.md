# 在 `4da770e` 上的本机门禁（分支 fix/model-call-reconcile，结果不明的模型调用怎样计费）

最后的树是 `4da770e`（第三轮评审之后）。它与 `725fe92` 的差别只有账本的预留检查（结算期限不超过一天）、`Runner.Init`（`-model-timeout` 的上限）、迁移 `ai/000007` 里的一个检查与测试。环境：这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链、PostgreSQL 16 容器 `brant-pg16-mcr`（端口 56860，100 个连接；`ai/000007` 每次原地改过之后——它只在这个容器里应用过——都重新新建，事后连同数据卷删除）。没有用模型服务的密钥，测试用的是假服务。**档案单元没有重跑其中任何一项**；结果取自代码单元的报告与主导者，并核对了代码单元日志的结尾。时间是 UTC。

## 在 `4da770e` 上

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check`（代码单元，约 15:13） | 0 | lint `0 issues.`；154 个包的单元测试 `ok`；dependency-check 无违规。**主导者在合并提交 `da03fb6`（`4da770e` 加本档案的 `6d508e7`）上另跑了一次，退出 0** |
| `go test -tags integration ./cmd/brant-migrate/... ./internal/ai/...`（代码单元） | 0 | 20 个包 `ok`，没有失败 |
| `go test -tags integration ./internal/bootstrap/`，只选 AI 测试（代码单元，约 15:16） | 0 | 74／74 通过，没有跳过：16 个 `ai_*`、`s7_ai_*` 集成测试文件里的全部顶层测试，只有要 `eerlive` 标签的 `TestEERLiveStopBarrierOfATask` 不在内；`ok go.idp.xyz/idp-brant/internal/bootstrap 160.066s` |
| `CI=true make integration SHARDS=4`（完整，主导者执行） | 0 | 主导者 2026-12-10 在 `4da770e` 的干净工作树上，用自己的容器 `brant-pg16-mcrl`（端口 56862，PostgreSQL 16，100 个连接，迁移从头应用，记录了 155 个文件）跑 `CI=true make integration PG_PORT=56862 SHARDS=4`：`internal/bootstrap` “all 1052 tests passed, each exactly once, in its own shard (271 + 260 + 248 + 273)”（各片 12 分 02 秒、12 分 09 秒、12 分 01 秒、12 分 13 秒）；其余 222 个包退出 0（25 秒）；墙钟 12 分 38 秒（含建库）；事后删除容器与数据卷。档案单元没有看到它的日志，按主导者的话记 |
| `CI=true make ai-eval`（脚本化） | **在 `4da770e` 上没有跑** | 最后一次在 `725fe92` 上（见下）；评测的 worker 用默认的两分钟超时，远在新上限之内 |

完整的 `make integration` 在 `4da770e` 上由主导者跑过（退出 0）；`make ai-eval` 在 `4da770e` 上没有跑。

## 在 `725fe92` 上（第二轮评审之后；脚本化评测最后一次在这里）

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check` | 0 | lint `0 issues.`；154 个包 `ok`。主导者在合并提交 `1c800c6` 上的 `make check` 0 |
| `CI=true make integration PG_PORT=56860 SHARDS=4` | 0 | `internal/bootstrap` “all 1051 tests passed, each exactly once, in its own shard (271 + 259 + 248 + 273)”；其余 222 个包退出 0；墙钟 11 分 23 秒（含建库） |
| `CI=true make ai-eval PG_PORT=56860`（脚本化） | 0 | 运行 `20261210T145632Z`：17 族 × 5 次，85／85；485 次模型调用、450 次工具调用、837900 个令牌、费用 0.00。档案单元对照了 `report.json`：逐族的试次、通过、模型调用、工具调用、令牌与费用与 27 号目录的 `20261210T091004Z` 相同，合计只有用时不同。485 次模型调用都带 `settle_by`；935 次账本调用里没有结果不明的；没有 worker 日志有 “agent turn failed”、“model call interrupted” 或 “settled late”。`summary.md` 与 `report.json` 原样在 `05_scripted_eval-20261210T145632Z/`。这是脚本化运行，不是真实模型评测 |

更早的树：`a9b8d24`（第一轮评审之后）上同样三项门禁都通过（集成 1049 个 bootstrap 测试，脚本化评测 `20261210T140803Z` 85／85；主导者的 `make check` 0）；`77bf436` 上集成 1046 个测试，脚本化评测 `20261210T125737Z` 85／85。

## 修正被证明在起作用

代码单元做过的变异，每一个都被测试抓住，事后复原。第一轮之后：去掉“没有拿到连接”的检查、写失败的检查、字节计数、每次尝试的重置；跟随重定向；正文坏了时跳过状态规则；`Settled` 里丢掉已知费用；运行器忽略 `ErrNotSent`；缩短中断的时限；扫描拿工具调用；停止之后仍扫描。第二轮之后：失败写的规则用到 HTTP/2；忽略 HTTP/2 上写请求失败的报告；把沉默的传输当作“没有发出”；把沉默的自有传输当作“已发出”；重试 200 以外的 2xx；扫描按查看者的时限；迟到的结算留下错误；不计费“不是回答的成功”；运行器不写期限。第三轮之后：让迟到结算的处理接受任何被拒的结算（被 `TestAgentRunnerWhoseCallWasSettledOtherwiseFailsItsTurn` 抓住）。第二轮评审者自己的八个变异都被抓住；第三轮评审者的探测（时钟相差 12 分钟的两个运行器、`infinity` 期限等）见 S4 执行报告第 16 节（主导者告知）。在守卫测试里，以应用角色写 `infinity`、一天零一秒、十年、早于预留的期限都被 `model_call_settle_by_bound` 拒绝（SQLSTATE 23514），工具调用带期限被 `model_call_settle_by_check` 拒绝，正好一天被接受。

**一个观察（不是失败）。** `725fe92` 上的脚本化运行里，试次 `an05-1` 与 `an05-4`（在 `order.prepare` 提交之后杀掉 worker 的那一族）各在账本里留下一次 `reserved` 的工具调用（`order.prepare`，序号 17）。它不预留费用、除重试外不计入任何上限；中断的扫描不处理工具调用，所以它永远看起来像未结。

## 没有执行

GitHub Actions（这条分支没有推送）；`4da770e` 上的 `make ai-eval`；全量 `make race`、`make load`、`make ai-eval-live`、`make eer-live`；对模型服务的任何调用；在租户自己的数据库上跨 `ai/000007` 的升级。进程日志与评测的 `trials/` 不进本目录。

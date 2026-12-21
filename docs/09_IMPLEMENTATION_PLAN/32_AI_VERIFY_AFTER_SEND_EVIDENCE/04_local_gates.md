# 发送之后的对账：主导者在 `3738a8c` 与 `c7d7304` 上的门禁

以下命令由**主导者**在 2026-12-21 执行（这一版没有代码单元与档案单元之分）。环境：这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链、PostgreSQL 16.12。没有用模型服务的密钥，测试与评测用的是假服务。时间是 UTC。

两个容器：

- `brant-pg16-vas`（端口 56881）：为这一版由 `scripts/dev-postgres.sh` 新建，`max_connections` 100（CI 的值，负责人 2026-12-09 的决定），迁移从头应用。**本目录的门禁以它为准。**
- `brant-pg16`（端口 55471）：本机原有的开发容器，`max_connections` 300——它建于 100 成为默认值之前，`make db` 沿用了它。在它上面跑的只作补充，写明在下面。

## 在 `3738a8c` 上（评审之后的尖端）

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check`（08:11:40—08:11:54） | 0 | lint `0 issues.`；155 个包的单元测试 `ok`（`internal/ai/execution` 在内，Q01 工具清单与执行包的钉住值没有动）；dependency-check 无违规 |
| `CI=true make integration PG_PORT=56881 SHARDS=4`（08:11:58—08:22:56） | 0 | `internal/bootstrap` “all 1074 tests passed, each exactly once, in its own shard (275 + 265 + 257 + 277)”——V1.30 的 1072 个加这一版的两个 PostgreSQL 测试；其余 222 个包退出 0；墙钟 10 分 58 秒（含建库）。各片在 `brant-pg16-vas` 上建自己的库 `brant_shard_1`—`brant_shard_4` |
| `CI=true make ai-eval PG_PORT=56881`（脚本化；运行 `20261221T082323Z`，08:23:23—08:25:35） | 0 | 17 族 × 5 次，85／85 通过；485 次模型调用、448 次工具调用、837900 个令牌、费用 0.00；执行包 `q01.agent` 的哈希是钉住的 `145cf2ae…251c21`。与此前归档的运行（450 次工具调用）的差别全在 an05：第 3、5 次在 “order-crash” 阶段记下 2 次工具调用而不是 3 次，这一族因此记为不一致（仍 5／5 通过），见下一节。`summary.md` 与 `report.json` 原样在 `05_scripted_eval-20261221T082323Z/`。运行自己写明没有执行的：AN12、AN02、负责人操作的试次、真实模型套件。这是脚本化运行，不是真实模型评测 |

## an05 的工具调用数

an05 的 “order-crash” 阶段在订单已建、模型的第二轮已记下之后用 SIGKILL 结束 worker（评测框架每 100 毫秒看一次，`tests/ai-evaluation/families.go` 的 `runAN05`）。这个阶段的第三次工具调用是模型第二轮重复的 `order.prepare`，它在第二轮之后才预留；杀进程落在两者之间时只记下两次。这一版没有改这两者之间的任何东西（第二轮的重复调用走 `Settled`，动作已是 `committed`，不对账）。运行时这台主机的负载约 11—12（20 个 CPU；刚跑完全量集成，另一个项目的测试也在跑）。

诊断（不是门禁）：负载降到约 5.6 之后，`CI=true make ai-eval PG_PORT=56881 AI_EVAL_ARGS="-families an05 -trials 20"` 在 `3738a8c` 上（运行 `20261221T082705Z`）与在 `main` `5530564` 上（一个临时工作树里自己构建，运行 `20261221T082808Z`，事后删除）都是 20／20 通过、每次 11 次工具调用（阶段里 3 次），这一族一致。2026-11-20 的一次本机运行（`20261120T105017Z`，S4 合并之前，不在档案里）也有一次是 10 次（阶段里 2 次）。这两次诊断运行不进本目录。

## 修正被证明在起作用

- 写修正之前，先写了 `TestASendReconciledInFlightByAnotherRunnerIsVerified`，在修正之前的代码上跑：失败，回执 `Stage:COMMITTED … Stored:<nil>`，与 CI 相同（`brant-pg16`）。修正之后通过。
- 把修正之前的 `executor.go` 换回去（`git stash` 只收起这一个文件，事后复原），`TestASendIsVerifiedByItsOwnReconciliation` 与 `TestAnActionSettledMeanwhileAnswersItsReconciliation` 失败（前者回执 `COMMITTED`；后者 `recover [] rejected INVALID_STATE at /args/action_id`）。
- `TestASendSettledByAnotherRunnerBeforeItsOwnReconciliationIsVerified`：在 `3738a8c` 上通过；让对已结清动作的作答失效（`ask` 对 `INVALID_STATE` 也直接返回拒绝），它失败，回执 `COMMITTED`（`brant-pg16-vas`，事后复原）。在一个临时工作树里把 `executor.go` 换成修正之前的版本（`brant-pg16`），它通过、`TestASendReconciledInFlightByAnotherRunnerIsVerified` 失败——与 S4 执行报告 17.3 的表一致；工作树事后删除。
- 评审者在它自己的副本里把修正之前的 `executor.go` 放回去跑过：两个单元测试与第一个 PostgreSQL 测试失败，结论同上。

## 在 `c7d7304` 上（评审之前；与 `3738a8c` 的差别是 `verify` 的注释与一个新测试）

| 命令 | 退出 | 见到的 |
|---|---|---|
| `make check` | 0 | 第一次 lint 报一处 `errorlint`（新单元测试里的 `%v`），改成 `%w` 之后通过，那时还没有提交 |
| `CI=true make integration SHARDS=4`（`brant-pg16`，300 个连接；约 07:56—08:06） | 0 | `internal/bootstrap` “all 1073 tests passed, each exactly once, in its own shard (275 + 265 + 256 + 277)”；其余 222 个包退出 0；墙钟 10 分 47 秒（含建库）。**不满足 100 个连接的规定**，所以在 `brant-pg16-vas` 上重跑（上表） |
| `go test -tags integration -race -count=40 -run 'TestTwoRunnersResumingAtOnceSendOnce$' ./internal/bootstrap/`（`brant-pg16`） | 0 | 40／40 通过，每次都是一个运行器发送、另一个跳过（“another runner is sending the approved request”），两个运行器都没有错误。这些次数不证明什么：40 次都走了同一种先后顺序；证明是上面的确定测试 |

评审者另在它的副本上跑了 `make check`（0）与 `TestTwoRunnersResumingAtOnceSendOnce` 的 `-race` 6 次（都通过）。

## 没有执行

GitHub Actions（这条分支写本目录时没有推送）；全量 `make race`、`make load`、`make ai-eval-live`、`make eer-live`；对模型服务的任何调用。进程日志、各片的日志与评测的 `trials/` 不进本目录。

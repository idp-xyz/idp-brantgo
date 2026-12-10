# 在 `300857a` 上的本机门禁（分支 fix/agent-trace-flake，AI 运行器的停止）

以下命令由**代码单元**在 2026-12-10（UTC，约 08:40—09:14）执行，在 `300857a`（评审轮之后的最后一个提交）上。环境：这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链、PostgreSQL 16 容器 `brant-pg16-flake`（端口 56850，100 个连接；为评审轮重新新建，事后连同数据卷删除）。没有用模型服务的密钥，测试用的是假服务。**档案单元没有重跑其中任何一项**；结果取自代码单元的报告，并核对了它日志的结尾（`make check exit=0`、lint、集成的测试数与墙钟、评测的合计）与它的运行计数（`runs/summary.txt`）。日志里不写提交号，提交号按代码单元的报告。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check` | 0 | lint `0 issues.`；`cmd/brant-worker` 与 `internal/ai/execution` 的测试通过；`TestQ01ToolListIsPinned` 与执行包哈希的测试通过（钉住值没有动）；dependency-check 无违规。**主导者在 `300857a` 上另跑了一次，退出 0** |
| `CI=true make integration PG_PORT=56850 SHARDS=4` | 0 | `internal/bootstrap` “all 1042 tests passed, each exactly once, in its own shard (267 + 257 + 246 + 272)”；其余 222 个包退出 0；墙钟 17 分 09 秒（含建库） |
| `CI=true make ai-eval PG_PORT=56850`（脚本化） | 0 | 运行 `20261210T091004Z`：17 族 × 5 次，85／85 通过；485 次模型调用、450 次工具调用，与 2026-12-09、2026-12-10 两次归档的运行相同；执行包 `q01.agent` 的哈希是钉住的 `145cf2ae…251c21`；没有一个试次的 worker 日志有 “agent turn failed” 或停止。`summary.md` 与 `report.json` 原样在 `05_scripted_eval-20261210T091004Z/`。运行自己写明没有执行的：AN12、AN02、负责人操作的试次、真实模型套件。这是脚本化运行，不是真实模型评测 |

## 偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential` 的运行

每一次是 `go test -tags integration -v -count=N` 跑一次这个测试，`CI=true`，在 `brant-pg16-flake` 上；计数取自 `--- PASS`／`--- FAIL` 行。

| 树 | 方式 | 条件 | 次数 | 失败 |
|---|---|---|---|---|
| 修正之前 `1dfac74` | 普通 | `GOMAXPROCS=2`，与下一行同时跑 | 60 | **1**（与 CI 相同的结束记录） |
| 修正之前 `1dfac74` | 竞态 | `GOMAXPROCS=2` | 30 | 0 |
| 修正之前 `1dfac74` | 普通 | 在 `goal.verify` 与它之后的读取之间强制等 1 秒 | 5（另手动 1 次） | **5（另 1 次）** |
| 第一轮 `e987eca` 及之后 | 普通与竞态 | 不强制，`GOMAXPROCS=2`、CPU 压力、与第 6 片同时跑等 | 281（普通 160、竞态 121） | 0 |
| 第一轮 `e987eca` | 普通 | 强制等 1 秒／5 秒 | 5／3 | 0／0 |
| 最后 `300857a` | 普通 | `GOMAXPROCS=2` | 100 | 0 |
| 最后 `300857a` | 竞态 | `GOMAXPROCS=2`，与上一行同时跑 | 50 | 0 |
| 最后 `300857a` | 普通 | 强制等 1 秒（在一份草稿副本上） | 5 | 0 |

自然失败率 1／60 对 0／281 是证据而不是证明；证明是强制的窗口：修正之前 6／6 失败，修正之后全部通过。主导者另外告知：评审者在第一轮的尖端 `e987eca` 上跑了普通 100 次、竞态 40 次，全部通过（不是本目录里的日志）。

## 修正被证明在起作用（代码单元把旧文件换回去跑，事后复原）

- `TestAgentRunnerStoppedAfterACommandRecordsWhereTheTurnLeftTheTask`（停在 `goal.verify` 之后）与 `TestAgentRunnerStoppedDuringAModelCallCutsItAndEndsTheTurn`（停在模型调用之中）在修正之前的 `runner.go` 上失败，前者正是 CI 的症状（`Lifecycle:verifying Verified:true`、`context canceled`，而且同一次扫描接着处理了下一个任务）。
- 评审轮加的七个停止点测试（工具调用、工具调用之后的模型调用、草稿之后的绑定、核验、暂停、已批准请求的发送的三个子测试、停止屏障）在第一轮的 `runner.go` 与 `approved.go` 上全部失败；去掉模型调用前的停止点，`TestAgentRunnerStoppedAfterAToolCallAsksTheModelNothingMore` 失败（`ModelCalls:2`）。
- `TestAgentRunnerKeepsTheClassOfAModelFailureAfterTheStop`（停止之后的 400 是 `failed`、503 是 `unavailable`）与 `TestAStoppedRunnerSendsNoModelCall` 在第一轮的代码上失败。
- `TestASecondSignalEndsTheWorkerAtOnce` 在 `signal.NotifyContext` 上失败（“the second SIGTERM did not end the worker”，10 秒后）。

## 没有执行

GitHub Actions（这条分支没有推送）；全量 `make race`、`make load`、`make ai-eval-live`、`make eer-live`；对模型服务的任何调用。进程日志与评测的 `trials/` 不进本目录。

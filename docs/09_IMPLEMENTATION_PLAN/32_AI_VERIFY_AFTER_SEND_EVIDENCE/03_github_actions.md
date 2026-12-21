# STL 读取的后续进入 main：拉取请求 #39 的运行与合并提交的推送运行；那次失败

时间都是 UTC。主导者用 `gh pr view 39`、`gh run view`（含 `--attempt 1` 与 `--log-failed`）、`gh run list --limit 100` 在 2026-12-21 07:55—08:14 UTC 查得。作业日志不复制进本目录，下面只引用失败测试的几行。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#39](https://github.com/idp-xyz/idp-brantgo/pull/39) “Follow-ups on the settlement reads; archive V1.30”，分支 `fix/stl-read-followups-docs`，状态 MERGED |
| 拉取请求的头提交 | `2ae5cc3573190ad293a2f9e1da2791f273a307f4`（档案 V1.30 的提交，其下是代码分支 `fix/stl-read-followups` 的尖端 `39cdbdd`）；其上 32 项检查全部 SUCCESS（拉取请求运行重跑之后） |
| 分支的推送运行 | [49801663057](https://github.com/idp-xyz/idp-brantgo/actions/runs/49801663057)（2026-12-16T12:55:53Z 创建，13:05:22Z 结束）：第一次尝试即 success，16 项作业全部成功 |
| 拉取请求运行，第一次尝试 | [49801673983](https://github.com/idp-xyz/idp-brantgo/actions/runs/49801673983)（12:55:57Z 创建，13:09:02Z 结束）：**failure**。16 项作业里 “bootstrap race 6/6”（13:00:03Z—13:08:57Z）失败，汇总作业 “brant-ci” 随之失败，其余 14 项成功 |
| 拉取请求运行，第二次尝试 | 同一运行的重跑（13:10:03Z 开始，13:16:42Z 结束）：**success**，16 项作业全部成功；“bootstrap race 6/6” 13:10:06Z—13:16:36Z 成功 |
| 合并 | 2026-12-16T13:17:26Z，合并提交 `5530564d250aa4bc6009ed17be6e2e969271a29d` |
| `main` 上的推送运行 | [49805745894](https://github.com/idp-xyz/idp-brantgo/actions/runs/49805745894)，事件 push，头提交 `5530564`；2026-12-16T13:17:28Z 创建，13:26:32Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：STL 读取的后续（应付调整的按 ID 读取、期初余额分页、订单结算位置只答订单账户的读者并扣下看不见的合计、对账单列表的 `commitment_id`、九条列表的枚举）与档案 V1.30。`5530564` 与 `39cdbdd` 的源码（02 号文件的规则）相同：两者之间只有 `README.md`、`tools/dependency-check/allowlist.txt` 与 `docs/` 不同。

## 第一次尝试里失败的测试

“bootstrap race 6/6” 的日志里只有一个测试失败：`TestTwoRunnersResumingAtOnceSendOnce`（`internal/bootstrap/ai_proposal_integration_test.go`），1.77 秒。它在失败前记下的（摘录，时间是日志的）：

- 13:02:43.4657862Z，第 468 行：两个运行器都没有错误。一个的结果是 `Lifecycle:running ModelCalls:0 ToolCalls:0 … Skipped:another runner is sending the approved request; the next turn reads what came of it`；另一个是 `Lifecycle:waiting_input ModelCalls:1 ToolCalls:1`，回执 `Stage:COMMITTED … Target:{Context:trd Command:order.prepare …} Result:<非空> Stored:<nil>`，`Verified:true`。
- 13:02:43.4801222Z，第 479 行：任务的动作只有一条，`State:not_committed Version:2 Attempts:1 Result:<nil>`，日志两行：版本 1 `action.record_attempt` submitted（`ai:agent.q01`，13:02:43.331676），版本 2 `action.reconcile` not_committed（`ai:agent.q01`，13:02:43.354481）。
- 断言 `actions[0].State == committed` 失败。

原因与修正见 S4 执行报告第 17 节。同一个日志里第 1184—1187 行的 `stl_opening_integration_test.go:407` 是那个测试有意记下的数据库拒绝（它断言这些语句被拒），不是失败。

## 这个测试在别的运行里

`gh run list --limit 100`（到 2026-12-21）里重跑过或失败过的运行有九次；按 `--log-failed` 逐个看第一次尝试失败的测试：49801673983 是 `TestTwoRunnersResumingAtOnceSendOnce`；45833306207 与 48294589642 是 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential`（档案 V1.26 已查明并修正）；48277621367 与 48277608052 是 `TestWaitersCountsOnlyTheTestsOwnSessions`；45358033169 与 45357963637 是 `TestApparelQuoteOrderAndShipmentProfiles`；48249276736 与 48249266413 的失败日志里没有失败的测试。所以在这 100 次运行里，`TestTwoRunnersResumingAtOnceSendOnce` 只失败过这一次。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的执行器修正（分支 `fix/ai-verify-after-send`）与档案 V1.31 截至归档没有推送，没有远程运行。**

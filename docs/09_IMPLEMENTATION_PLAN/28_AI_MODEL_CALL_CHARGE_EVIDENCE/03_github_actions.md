# AI 运行器的停止进入 main：拉取请求 #35 的运行与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 35`、`gh run list --branch fix/agent-trace-flake-docs`、`gh run list --branch main --event push`、`gh run view` 在 2026-12-10 14:12 UTC 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#35](https://github.com/idp-xyz/idp-brantgo/pull/35) “AI runner: a stop finishes the write in flight and starts no new one; archive V1.26 (S7-12 done)”，分支 `fix/agent-trace-flake-docs`，状态 MERGED |
| 拉取请求的头提交 | `3cadc258a81139e787239bb396866292d808cc39`（档案 V1.26 的提交，其下是代码分支 `fix/agent-trace-flake` 的尖端 `300857a`）；其上 32 项检查全部 SUCCESS |
| 分支的运行 | 推送运行 [48515395789](https://github.com/idp-xyz/idp-brantgo/actions/runs/48515395789)（2026-12-10T09:31:22Z 创建，09:41:23Z 结束）与拉取请求运行 [48515407365](https://github.com/idp-xyz/idp-brantgo/actions/runs/48515407365)（09:31:26Z 创建，09:45:54Z 结束）：**都是第一次尝试即 success**，各 16 项作业全部成功 |
| 合并 | 2026-12-10T09:46:13Z，合并提交 `6084795cc1a9195154497859d9772602eda582c4` |
| `main` 上的推送运行 | [48517990997](https://github.com/idp-xyz/idp-brantgo/actions/runs/48517990997)，事件 push，头提交 `6084795`；2026-12-10T09:46:16Z 创建，09:55:25Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：AI 运行器在停止时做完进行中的写入、不再开始新的，第二个信号立即结束 `brant-worker`（偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential` 的原因与修正，分支 `fix/agent-trace-flake` 的五个提交），以及档案 V1.26（`S7-12` 为 `DONE_CI`）。它的说明见 27 号目录与 S4 执行报告第 15 节。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的结果不明的模型调用怎样计费（分支 `fix/model-call-reconcile`）与档案 V1.27 截至归档没有推送，没有远程运行。**

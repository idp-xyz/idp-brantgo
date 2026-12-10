# S7-12 第 3 批进入 main：拉取请求 #32 修正之后的运行与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 32`、`gh run list --branch s7/12c-docs`、`gh run list --branch main --event push`、`gh run view`（含 `--attempt 1`、`--attempt 2` 与 `--log-failed`）在 2026-12-09 12:56—13:00 UTC 查得；拉取请求 #22 的那次运行也是这样查的。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#32](https://github.com/idp-xyz/idp-brantgo/pull/32) “Inspection, shipment, export declaration, stock and claim documents take formal numbers; archive V1.23”，分支 `s7/12c-docs` |
| 拉取请求的头提交 | `91ebc9034ad6e168a675b4578adf9c91f3b8fb6f`（档案 V1.23 修正之后的树）；其上 32 项检查全部 SUCCESS（见下：竞态第 6 片是第二次尝试的结果） |
| 第一稿 `4ae5dc6` 的运行 | 推送运行 48277608052 与拉取请求运行 48277621367 都失败（第 6 片把 CI 的 100 个连接用尽，静态检查遇到外部 502）；见 24 号目录的 `03_github_actions.md` |
| 修正之后的分支运行 | 推送运行 [48294576071](https://github.com/idp-xyz/idp-brantgo/actions/runs/48294576071)：第一次尝试即 success，16 项作业全部成功。拉取请求运行 [48294589642](https://github.com/idp-xyz/idp-brantgo/actions/runs/48294589642)：**第一次尝试失败**，作业 “bootstrap race 6/6” 失败（汇总作业 `brant-ci` 随之失败）：`TestWorkerAgentTraceIsOptInAndHoldsNoCredential` 在 `ai_file_source_integration_test.go:610` 报结束记录 `error_class: INTERNAL`、`lifecycle: verifying`；**第二次尝试**（重跑）16 项作业全部成功 |
| 合并 | 2026-12-09T12:06:52Z，合并提交 `d0be7ddc33c584d97c5a31cb54bba18a23b05700` |
| `main` 上的推送运行 | [48298253742](https://github.com/idp-xyz/idp-brantgo/actions/runs/48298253742)，事件 push，头提交 `d0be7dd`；2026-12-09T12:06:55Z 创建，12:14:56Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

**那个失败的测试早已存在，与 `S7-12` 无关。** 拉取请求 #22（分支 `s7/06e-config-lists`，2026-11-26 合并为 `6d3e9a2`）的拉取请求运行 [45833306207](https://github.com/idp-xyz/idp-brantgo/actions/runs/45833306207) 第一次尝试的 “bootstrap 6/6”（普通，不是竞态）是同一个测试、同样的结束记录，第二次尝试成功。所以它见过两次，两次都是重跑后成功；原因没有查明，列为未决。

这次合并带进 `main` 的：`S7-12` 第 3 批（分支 `s7/12c-fulfilment-numbers` 的十个提交，尖端 `27fc6b6`：验货报告、出运单、报关资料、入库单、出库单、库存调整单、索赔取正式编号；迁移 `qlt/000005`、`ful/000015`、`cnx/000011`、`stk/000002`、`clm/000002`；CI 修正 `27fc6b6`）与档案 V1.23。它的运维须知见 24 号目录与设计文件 6.6。

此前一次合并：档案 V1.22 与 `S7-12` 第 2 批是拉取请求 #31，合并提交 `d3ab79f`，推送运行 48251467305 结论 success。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的 `S7-12` 第 4 批（分支 `s7/12d-settlement-numbers`）与档案 V1.24 截至归档没有推送，没有远程运行。**

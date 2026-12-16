# 采购、质检、出运的列表读取进入 main：拉取请求 #37 的运行与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 37`、`gh run list --branch ui/ui-reads-a-docs`、`gh run list --branch main --event push`、`gh run view` 在 2026-12-16 08:43—08:56 UTC 查得（网络代理不稳定，失败的查询重试过；`main` 上的推送运行第一次查时还在进行，08:56 再查已结束）。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#37](https://github.com/idp-xyz/idp-brantgo/pull/37) “List reads for purchasing, quality and shipping; archive V1.28”，分支 `ui/ui-reads-a-docs`，状态 MERGED（负责人 2026-12-16：“同意，推送并合并”） |
| 拉取请求的头提交 | `42cddbf1553f0594149f63134ac39154e7af4881`（档案 V1.28 的提交，其下是代码分支 `ui/ui-reads-a` 的尖端 `b03ab10`）；其上 32 项检查全部 SUCCESS |
| 分支的运行 | 推送运行 [49753659698](https://github.com/idp-xyz/idp-brantgo/actions/runs/49753659698)（2026-12-16T08:28:49Z 创建，08:38:41Z 结束）与拉取请求运行 [49753670503](https://github.com/idp-xyz/idp-brantgo/actions/runs/49753670503)（08:28:53Z 创建，08:42:54Z 结束）：**都是第一次尝试即 success**，各 16 项作业全部成功 |
| 合并 | 2026-12-16T08:43:13Z，合并提交 `2723c8ad7730520a87bfe2a090863fb9b904d9d3` |
| `main` 上的推送运行 | [49756121069](https://github.com/idp-xyz/idp-brantgo/actions/runs/49756121069)，事件 push，头提交 `2723c8a`；2026-12-16T08:43:16Z 创建，08:53:04Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：PUR、QLT、FUL 的六条列表读取与 18 条按 ID 读取的 200 响应 schema（分支 `ui/ui-reads-a` 的 27 个提交，迁移 `pur/000009`、`qlt/000006`、`ful/000016`）与档案 V1.28。它的运维须知见 29 号目录与工程契约 7.1。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的结算与报关的列表读取（分支 `ui/ui-reads-b`，与 V1.28 合并为 `ae77c46`）与档案 V1.29 截至归档没有推送，没有远程运行。**

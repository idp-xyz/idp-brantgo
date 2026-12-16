# 结果不明的模型调用的规则进入 main：拉取请求 #36 的运行与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 36`、`gh run list --branch fix/model-call-reconcile-docs`、`gh run list --branch main --event push`、`gh run view` 在 2026-12-16 08:13 UTC 查得（网络代理不稳定，失败的查询重试过）。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#36](https://github.com/idp-xyz/idp-brantgo/pull/36) “AI ledger: a model call of unknown outcome is charged by rule; archive V1.27”，分支 `fix/model-call-reconcile-docs`，状态 MERGED |
| 拉取请求的头提交 | `970005d0c4bca114bf489d65191d89c075b1d6a5`（档案 V1.27 的最后一个提交，其下是代码 `4da770e` 与主导者给 `AGENTS.md` 加一行的 `6bcd7d2`）；其上 32 项检查全部 SUCCESS |
| 分支的运行 | 推送运行 [48687547455](https://github.com/idp-xyz/idp-brantgo/actions/runs/48687547455)（2026-12-11T01:07:40Z 创建，01:16:58Z 结束）与拉取请求运行 [48687555857](https://github.com/idp-xyz/idp-brantgo/actions/runs/48687555857)（01:07:43Z 创建，01:20:25Z 结束）：**都是第一次尝试即 success**，各 16 项作业全部成功 |
| 合并 | 2026-12-11T01:20:39Z，合并提交 `7ad13a6867db577854c17b16685f5b43494d4524` |
| `main` 上的推送运行 | [48689354551](https://github.com/idp-xyz/idp-brantgo/actions/runs/48689354551)，事件 push，头提交 `7ad13a6`；2026-12-11T01:20:42Z 创建，01:30:24Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：结果不明的模型调用的规则 `ai.unknown_call_charge.v1`（分支 `fix/model-call-reconcile` 的十个提交，迁移 `ai/000007`）、`AGENTS.md` 的一行（`6bcd7d2`）与档案 V1.27。它的运维须知见 28 号目录与 S4 执行报告第 16 节。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的采购、质检、出运的列表读取（分支 `ui/ui-reads-a`）与档案 V1.28 截至归档没有推送，没有远程运行。**

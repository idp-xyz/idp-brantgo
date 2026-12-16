# 结算与报关的列表读取进入 main：拉取请求 #38 的运行与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 38`、`gh run list --branch ui/ui-reads-b-docs`、`gh run list --branch main --event push`、`gh run view` 在 2026-12-16 12:21 UTC 查得（网络代理不稳定，失败的查询重试过）。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#38](https://github.com/idp-xyz/idp-brantgo/pull/38) “List reads for settlement and customs; archive V1.29”，分支 `ui/ui-reads-b-docs`，状态 MERGED |
| 拉取请求的头提交 | `b5421ab2fd968c412b6c27cad20a0d9c4da82a49`：档案 V1.29 的提交 `2c1c11b` 加主导者把 `main`（#37 的合并）合并进来的提交，内容没有变；其上 32 项检查全部 SUCCESS |
| 分支的运行 | 推送运行 [49762491282](https://github.com/idp-xyz/idp-brantgo/actions/runs/49762491282)（2026-12-16T09:19:11Z 创建，09:28:02Z 结束）与拉取请求运行 [49762504052](https://github.com/idp-xyz/idp-brantgo/actions/runs/49762504052)（09:19:15Z 创建，09:31:51Z 结束）：**都是第一次尝试即 success**，各 16 项作业全部成功 |
| 合并 | 2026-12-16T09:32:34Z，合并提交 `30c52bebcc18922cf6783ad1037916d97d61c7c3` |
| `main` 上的推送运行 | [49764959905](https://github.com/idp-xyz/idp-brantgo/actions/runs/49764959905)，事件 push，头提交 `30c52be`；2026-12-16T09:32:37Z 创建，10:14:50Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：STL 的六条列表读取、CNX 三条列表改为分页与 18 条 200 响应 schema（分支 `ui/ui-reads-b`，迁移 `stl/000013`、`cnx/000012`）与档案 V1.29。它的运维须知见 30 号目录与工程契约 7.2。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的 STL 读取的后续（分支 `fix/stl-read-followups`）与档案 V1.30 截至归档没有推送，没有远程运行。**

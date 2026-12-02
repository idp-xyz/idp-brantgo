# 六条列表读取进入 main：拉取请求 #25 与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 25`、`gh pr view 24`、`gh run list --branch main`、`gh run view` 在 2026-12-02 06:09—06:10 UTC 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#25](https://github.com/idp-xyz/idp-brantgo/pull/25) “List reads for costing, cost BOMs and styles; response schemas; one rule for who reads a cost”，分支 `s7/06f-costing-lists` |
| 拉取请求的头提交 | `56141d7a3213105c11ac58940a6cfdea38fe8c31`；其上 32 项检查全部 SUCCESS |
| 合并 | 2026-12-02T05:47:38Z，合并提交 `84139d1c8a4f4c3e5e763a53bef9d6ae0d6b6e36` |
| `main` 上的推送运行 | [46819716312](https://github.com/idp-xyz/idp-brantgo/actions/runs/46819716312)，工作流 Brant M0 / PG16 / Bento RC2，事件 push，头提交 `84139d1`；2026-12-02T05:47:42Z 创建，05:54:38Z 结束；状态 completed，**结论 success** |
| 该运行的作业（16 项，全部 success） | static (modules, formatting, vet, lint, package rules)；bootstrap 1/6 至 6/6；bootstrap race 1/6 至 6/6；AI evaluation (scripted Q01 suite)；other packages (load smoke, consistency spikes)；brant-ci |

这次合并带进 `main` 的：六条分页列表读取（`GET /cst/costing_contexts`、`/cst/cost_scenarios`、`/cst/cost_snapshots`、`/cst/cost_boms`、`/cat/items`、`/cat/sample_approvals`）、九条按 ID 读取的响应 schema、迁移 `cst/000008` 与 `cat/000010`（只有索引），以及谁能读到成本的一条规则（快照列表、场景的评估摘要与代理的读取 `cost_snapshot.list` 的 `restricted` 条目）。它没有改 `docs/`：六条读取在这次运行时还没有登记进读取目录，登记是本版做的。

此前一次合并：档案 V1.16 与评测族 `ct14` 的改动是拉取请求 [#24](https://github.com/idp-xyz/idp-brantgo/pull/24)（头提交 `b3febee`，32 项检查全部 SUCCESS），2026-12-02T04:16:18Z 合并，合并提交 `606b1c5`；推送运行 [46808657203](https://github.com/idp-xyz/idp-brantgo/actions/runs/46808657203) 结论 success，16 项作业全部成功。V1.16 里“本版自己的提交没有推送”写的是它归档时的情况。

这两次推送运行里的 “AI evaluation (scripted Q01 suite)” 都是脚本化评测，不是真实模型评测。**本版自己的提交（岗位模板、测试、`brant-admin` 的注释与档案 V1.17）截至归档没有推送，没有远程运行。**

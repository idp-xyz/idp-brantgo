# 编号机制进入 main：拉取请求 #28 与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 28`、`gh run list --branch main`、`gh run view 46865538217` 在 2026-12-02 11:32 UTC 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#28](https://github.com/idp-xyz/idp-brantgo/pull/28) “Document numbers are formed by the platform library's numbering; archive V1.19 with the numbering design” |
| 拉取请求的头提交 | `a1f4c3517d05bf8f30c5afe61c001ed4531f0df4`；其上 32 项检查全部 SUCCESS |
| 合并 | 2026-12-02T10:52:18Z，合并提交 `d5d9eec6fb945c128c0d4406916ac66b18c58e6f` |
| `main` 上的推送运行 | [46865538217](https://github.com/idp-xyz/idp-brantgo/actions/runs/46865538217)，事件 push，头提交 `d5d9eec`；2026-12-02T10:52:21Z 创建，10:59:29Z 结束；状态 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：POL 经平台库 `go.idp.xyz/idp-platform-go` v0.1.0-rc.1 形成全部单据编号；`number_sequence` 的模板写法；会形成同样号码的两份规则不予发布；迁移 `pol/000010`（列 `year` 原地改名为 `period`，升级须知见 V1.19 的变更记录）；档案 V1.19 与《单据编号设计 V0.1》。它是 WBS `S7-10` 的全部交付物，`S7-10` 因此是 DONE_CI。工作流里钉住平台库版本与校验和的那一步随这些运行第一次在 GitHub Actions 上执行。

此前一次合并：档案 V1.18 是拉取请求 #27，合并提交 `3361089`，推送运行 46843111538 结论 success。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的编号页面后端（分支 `s7/11-numbering-config`）与档案 V1.20 截至归档没有推送，没有远程运行。**

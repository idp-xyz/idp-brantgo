# S7-12 第 4 批进入 main：拉取请求 #33 的运行与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 33`、`gh run list --branch s7/12d-docs`、`gh run list --branch main --event push`、`gh run view` 在 2026-12-10 04:59 UTC 与 05:11 UTC 两次查得，两次一致。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#33](https://github.com/idp-xyz/idp-brantgo/pull/33) “Settlement documents take formal numbers (all 26 types numbered); a QLT race fixed; archive V1.24”，分支 `s7/12d-docs`，状态 MERGED |
| 拉取请求的头提交 | `8d07c4b78b9d8d9e83cfacf6eed85eb404fd9c90`（档案 V1.24 的提交，其下是代码分支 `s7/12d-settlement-numbers` 的尖端 `bbeba5e`）；其上 32 项检查全部 SUCCESS |
| 分支的运行 | 推送运行 [48457062344](https://github.com/idp-xyz/idp-brantgo/actions/runs/48457062344)（2026-12-10T02:30:51Z 创建，02:39:49Z 结束）与拉取请求运行 [48457081602](https://github.com/idp-xyz/idp-brantgo/actions/runs/48457081602)（02:30:58Z 创建，02:44:17Z 结束）：**都是第一次尝试即 success**，各 16 项作业全部成功 |
| 合并 | 2026-12-10T02:54:04Z，合并提交 `9f5984ac9a35fc9fc0aeb3950b74123571f2eaac` |
| `main` 上的推送运行 | [48460184507](https://github.com/idp-xyz/idp-brantgo/actions/runs/48460184507)，事件 push，头提交 `9f5984a`；2026-12-10T02:54:07Z 创建，03:02:48Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：`S7-12` 第 4 批（分支 `s7/12d-settlement-numbers` 的尖端 `bbeba5e`：客户与供应商对账单、贷项通知、收款单、付款单、费用单、应付调整取正式编号；迁移 `stl/000012`；范围之外的 QLT 修正 `f4a90fc`）与档案 V1.24。它的运维须知见 25 号目录与设计文件 6.7。有了它，`S7-12` 的四批都在 `main`。

此前一次合并：档案 V1.23 与 `S7-12` 第 3 批是拉取请求 #32，合并提交 `d0be7dd`，推送运行 48298253742 结论 success。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的 MFG、STK、CLM 的读取（分支 `s7/12e-reads`）与档案 V1.25 截至归档没有推送，没有远程运行。**

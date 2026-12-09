# S7-12 第 1 批进入 main：拉取请求 #30 与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 30`、`gh run list --branch main --event push`、`gh run view 47039801178` 在 2026-12-09 06:30 UTC 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#30](https://github.com/idp-xyz/idp-brantgo/pull/30) “The customer inquiry, the sales order and the contract amendment take formal numbers; one rule per document type; archive V1.21”，分支 `s7/12a-docs` |
| 拉取请求的头提交 | `9ee12b8184096bf5b5dd9e4f4c8f737491330771`；其上 32 项检查全部 SUCCESS |
| 合并 | 2026-12-03T05:03:40Z，合并提交 `17ec3135e5cc6fa323474bbd1e254d2df72264db` |
| `main` 上的推送运行 | [47039801178](https://github.com/idp-xyz/idp-brantgo/actions/runs/47039801178)，事件 push，头提交 `17ec313`；2026-12-03T05:03:44Z 创建，05:10:38Z 结束；状态 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：`S7-12` 第 1 批（分支 `s7/12a-sales-numbers` 的五个提交，尖端 `197324f`：客户询价、销售订单、合同变更取正式编号；一种单据类型一条在用的编号规则；迁移 `inq/000008`、`trd/000017`）与档案 V1.21。它的运维须知见 22 号目录与设计文件 6.4。

此前一次合并：档案 V1.20 与编号页面的后端是拉取请求 #29，合并提交 `fecde75`，推送运行 46889731588 结论 success。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的 `S7-12` 第 2 批（分支 `s7/12b-purchase-numbers`）与档案 V1.22 截至归档没有推送，没有远程运行。**

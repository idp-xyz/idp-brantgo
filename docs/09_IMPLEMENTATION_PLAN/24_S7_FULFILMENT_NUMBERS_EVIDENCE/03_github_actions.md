# S7-12 第 2 批进入 main：拉取请求 #31、分支上的运行与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 31`、`gh run list`、`gh run view`（含 `--attempt 1`、`--attempt 2` 与 `--log-failed`）在 2026-12-09 09:48—09:52 UTC 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#31](https://github.com/idp-xyz/idp-brantgo/pull/31) “Purchasing and production documents take formal numbers; no upstream locks in the preparations; archive V1.22”，分支 `s7/12b-docs` |
| 拉取请求的头提交 | `f1e0e0762dc93b295f70c4c7e6737572b13f409f`；其上 32 项检查全部 SUCCESS（见下：其中静态检查是第二次尝试的结果） |
| 分支上的运行 | 推送运行 [48249266413](https://github.com/idp-xyz/idp-brantgo/actions/runs/48249266413) 与拉取请求运行 [48249276736](https://github.com/idp-xyz/idp-brantgo/actions/runs/48249276736)，都在 2026-12-09T07:07 创建。**第一次尝试都失败**：作业 “static (modules, formatting, vet, lint, package rules)” 失败，汇总作业 `brant-ci` 随之失败；失败作业的日志写的是 GitHub 的运行器从 `gopkg.in` 取 Go 模块时得到 `The requested URL returned error: 502`（推送运行里是 `gopkg.in/yaml.v3`，拉取请求运行里是 `yaml.v3` 要的 `gopkg.in/check.v1`）。这是外部服务的故障，不是代码的问题。**第二次尝试**（重跑）两次运行都是 16 项作业全部 success |
| 合并 | 2026-12-09T07:22:32Z，合并提交 `d3ab79f338826f1090470e1b121728416051f21f` |
| `main` 上的推送运行 | [48251467305](https://github.com/idp-xyz/idp-brantgo/actions/runs/48251467305)，事件 push，头提交 `d3ab79f`；2026-12-09T07:22:34Z 创建，07:31:24Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：`S7-12` 第 2 批（分支 `s7/12b-purchase-numbers` 的十三个提交，尖端 `a01629d`：供应商询价、采购订单变更、供应商交货单、委外加工单取正式编号；取号前的准备只判断本上下文；迁移 `sup/000004`、`pur/000008`、`mfg/000002`）与档案 V1.22。它的运维须知见 23 号目录与设计文件 6.5。

此前一次合并：档案 V1.21 与 `S7-12` 第 1 批是拉取请求 #30，合并提交 `17ec313`，推送运行 47039801178 结论 success。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的 `S7-12` 第 3 批（分支 `s7/12c-fulfilment-numbers`）与档案 V1.23 截至归档没有推送，没有远程运行。**

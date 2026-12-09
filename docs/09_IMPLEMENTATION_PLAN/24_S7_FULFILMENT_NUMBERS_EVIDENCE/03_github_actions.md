# S7-12 第 2 批进入 main（拉取请求 #31），与本版第一稿的拉取请求 #32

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

## 拉取请求 #32：本版第一稿的运行

档案 V1.23 的第一稿（`4ae5dc6`，在第 3 批的 `1373ea6` 上）推送为拉取请求 [#32](https://github.com/idp-xyz/idp-brantgo/pull/32) “Inspection, shipment, export declaration, stock and claim documents take formal numbers; archive V1.23”。档案单元在 2026-12-09 11:40—11:45 UTC 用 `gh pr view 32`、`gh run list --branch s7/12c-docs`、`gh run view`（含 `--log-failed`）查得；读的时候拉取请求还开着。

| 运行 | 结论 | 失败的作业与原因（取自失败作业的日志） |
|---|---|---|
| 推送运行 [48277608052](https://github.com/idp-xyz/idp-brantgo/actions/runs/48277608052)，头提交 `4ae5dc6`，2026-12-09T10:06:05Z 创建 | failure | “bootstrap 6/6” 与 “bootstrap race 6/6”：`TestWaitersCountsOnlyTheTestsOwnSessions` 在 `fulfilment_numbers_helpers_integration_test.go:155` 连不上数据库，“remaining connection slots are reserved for roles with the SUPERUSER attribute”。“static”：从 `gopkg.in` 取 `gopkg.in/yaml.v3` 时 `The requested URL returned error: 502`。`brant-ci` 是汇总 |
| 拉取请求运行 [48277621367](https://github.com/idp-xyz/idp-brantgo/actions/runs/48277621367)，同一头提交，10:06:10Z 创建 | failure | 同样的两片、同样的测试与错误；“static”：读 `https://gopkg.in/yaml.v3?go-get=1` 得到 `502 Proxy Error`；`brant-ci` 是汇总 |

第 6 片的失败是测试的辅助函数造成的：`waiters()` 每次轮询都新开一个迁移角色连接池、到测试结束才关，这个测试有意轮询 5 秒，把 CI 的 PostgreSQL 服务（默认 100 个连接，3 个留给超级用户）用尽。本机测试容器给了 300 个连接，所以代码单元的本机门禁通过了。静态检查的失败是外部服务的故障，与代码无关。修正是 `27fc6b6`（每个测试只开一个迁移角色连接池），主导者把它合并进本档案分支，合并提交 `df95321`；它的运行见 `04_local_gates.md`，**写本目录时它还没有远程运行**。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的 `S7-12` 第 3 批（分支 `s7/12c-fulfilment-numbers`，尖端 `27fc6b6`）在本机分支上，不在 `main`；它与档案 V1.23 的第一稿随 #32 推送过，运行如上；修正之后的树（`df95321`）截至归档没有远程运行。**

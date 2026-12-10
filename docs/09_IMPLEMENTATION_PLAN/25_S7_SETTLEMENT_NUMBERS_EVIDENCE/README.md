# 25 · S7-12 第 4 批：客户与供应商对账单、贷项通知、收款单、付款单、费用单、应付调整取正式编号——26 种单据都有命令取号（档案 V1.24，2026-12-09）

> **运维须知（发布 S7-12 第 4 批）。**
> 1. **发布之前，每家公司都要为客户对账单（`sales_statement`）、供应商对账单（`purchase_statement`）、贷项通知（`credit_note`）、收款单（`fund_receipt`）、付款单（`fund_payment`）、费用单（`charge`）、应付调整（`payable_adjustment`）发布编号规则**（设置 › 单据编号）。否则 `settlement.confirm`、`fund.record`、`credit.confirm`（确认；驳回不需要规则）、`charge.confirm`、`payable_adjustment.confirm`（确认）在单据的成员上被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪一种规则（销售对账单要 `sales_statement`，采购对账单要 `purchase_statement`，钱进来要 `fund_receipt`，钱出去——付款、退款、退回的收款——要 `fund_payment`）；某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条。
> 2. **发布之前，用这一版的二进制把每一个持有岗位模板的操作者重新分配一次**（`brant-admin assign`；由模板组成的租户岗位用 `brant-admin role`）。岗位模板的权限在分配岗位时复制进授权；资金（`treasury`）与信用经理（`credit_manager`）自 2026-12-02 才持有 `number.issue`，在那之前分配、没有重新分配的**从这一版起被拒**（`PERMISSION_DENIED`，理由写明 `number.issue`）。直接被授予这些命令的人加上 `number.issue`。
> 3. 应用 `stl/000012` 时 `brant-api` 与全部 `brant-worker` 停着；迁移前后的二进制不能混用，要一起部署；**之后要退回旧二进制只能恢复数据库**。
> 4. 锁持有到文件提交：`settlement_statement`、`fund_record`、`credit_note`、`payable_adjustment`、`charge` 持 `ACCESS EXCLUSIVE`，`opening_balance` 持 `SHARE ROW EXCLUSIVE`；期间 STL 的结算、资金、信用、费用、核销与期初命令都不能运行；`brant-migrate` 不设 `lock_timeout`。
> 5. `brant-migrate` 之后再执行一次 `deploy/postgres/10_app_grants.sql`（`credit_note`、`payable_adjustment`、`charge` 的 `UPDATE (number)`）。
> 6. **命令要等第一次尝试结束之后再用原来的键重发。**
> 7. 不为过去发号；期初余额与冲销永远不取号。
>
> 全文在 `migrations/stl/000012_stl_settlement_numbers.sql` 的开头、仓库根目录的 `README.md` 与《单据编号设计 V0.1》6.7。

本目录是档案 V1.24 的证据。这一版记录三件事：

1. **`S7-12` 第 4 批已建成，在本机分支上；有了它，26 种单据都有命令取号。** 分支 `s7/12d-settlement-numbers`，尖端 `bbeba5e`：五个提交（`1d6cde6` 至 `f4a90fc`），主导者把 `main` `d0be7dd` 合并进来（`8008bbc`），再加评审轮的三个提交。写本目录时**没有推送，不在 `main`，没有 GitHub Actions 运行**。单据决定类型：对账单的类型由它的种类定，资金记录的类型由钱的方向定（六种资金记录都编号，结汇取收款单号——主导者在评审轮定）；贷项、费用与应付调整在确认时取号；期初余额与冲销不取号。范围之外的 `f4a90fc` 让 QLT 对并发的重复检验记录由第一份回答，关闭 V1.23 的那一未决项。它经过一个独立代理的只读评审（不是人的评审），一个中等缺陷与其余意见在一轮修改里都已处理。**门禁从这一批起在一个与 CI 一样 100 个连接的容器上跑。**
2. **`S7-12` 第 3 批与档案 V1.23 已在 `main`**：拉取请求 #32 于 2026-12-09T12:06:52Z 合并，合并提交 `d0be7dd`，`main` 上的推送运行 48298253742 结论成功。修正之后的拉取请求运行第一次在 “bootstrap race 6/6” 失败于一个早已存在、与 `S7-12` 无关的偶发测试（`TestWorkerAgentTraceIsOptInAndHoldsNoCredential`，在拉取请求 #22 的运行里见过同样的现象），重跑成功。见 `03_github_actions.md`。
3. **还剩什么。** `S7-12` 仍是 PARTIAL，直到第 4 批进入 `main` 并有成功的远程运行。之后还有两件不属于 `S7-12` 的：`S7-11` 的工作台“单据编号”页面（在前端仓库，已经建成并在使用，不是本档案的证据）与 MFG、STK、CLM 的 HTTP 读取（已定、未开始）。

**本目录里的本机门禁不是档案单元执行的。** 档案单元只改文档。`04_local_gates.md` 记的是代码单元在 `bbeba5e` 上执行、写在它的报告里的门禁，以及主导者另跑的 `make check` 与在演示数据副本上应用迁移的一次运行；远程的部分是 GitHub Actions 的运行记录；本机的部分是 E2。时间都写 UTC。

| 文件 | 内容 | 来源 |
|---|---|---|
| 01_environment.json | 主机、分支与提交、#32 与它的运行（含那个偶发测试与 #22 的同样现象）、门禁由谁在哪里执行（100 个连接）、脚本化评测的合计、单据决定类型的对照、运维须知、迁移文件的 SHA-256、没有执行的项目、与 24 号目录快照的差异清单 | 档案单元 |
| 02_go_source_manifest.txt | 本版源码树的 SHA-256（规则与 15、17—24 号目录相同），1,731 个文件，就是 `bbeba5e` 的源码。与 24 号目录的快照（`27fc6b6`）相比改了 44 个、多了 9 个，都是第 4 批与 `f4a90fc` 的（其中有迁移 `stl/000012`）。构建器用本清单对照当前源码；24 号目录的快照仍是 V1.23 的记录 | 档案单元 |
| 03_github_actions.md | 拉取请求 #32 修正之后的两次分支运行（拉取请求运行第一次在竞态第 6 片失败于那个偶发测试，重跑成功）、合并提交 `d0be7dd` 与它在 `main` 上的推送运行 48298253742（16 项作业全部成功）；#22 的同样现象 | `gh` 查询，2026-12-09 12:56—13:00 UTC；不复制作业日志 |
| 04_local_gates.md | 代码单元在 `bbeba5e` 上（100 个连接）的本机门禁、评审轮之前的两次门禁与 QLT 修正、修正被证明在起作用、两个方向的二进制、主导者的 `make check` 与演示数据副本上的迁移、这些门禁证明了什么，以及没有执行的项目 | 代码单元的报告与日志的结尾；主导者交给档案单元的结果 |
| 05_scripted_eval-20261209T125047Z/ | `bbeba5e` 上脚本化评测的 `summary.md` 与 `report.json`（85／85），评测框架写出的原样 | 代码单元的运行；不含 `trace/` 与进程日志 |

没有放进本目录：代码单元的报告与进程日志（在主导者的交接目录里，不是档案）；本版自己的提交的远程运行（没有推送）；工作台页面的任何东西；MFG、STK、CLM 的 HTTP 读取（已定，没有开始）。

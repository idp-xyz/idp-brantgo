# MFG、STK、CLM 的读取进入 main：拉取请求 #34 的运行与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 34`、`gh run list --branch s7/12e-docs`、`gh run list --branch main --event push`、`gh run view` 在 2026-12-10 09:15 UTC 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#34](https://github.com/idp-xyz/idp-brantgo/pull/34) “HTTP reads of MFG, STK and CLM; stock movements seen by their owner's viewers; local tests at 100 connections; archive V1.25”，分支 `s7/12e-docs`，状态 MERGED |
| 拉取请求的头提交 | `bca670b9fdab3b4acce68c313c3912436fa7a7eb`（档案 V1.25 的提交，其下是代码分支 `s7/12e-reads` 的尖端 `1f770a4`）；其上 32 项检查全部 SUCCESS |
| 分支的运行 | 推送运行 [48486733466](https://github.com/idp-xyz/idp-brantgo/actions/runs/48486733466)（2026-12-10T06:21:49Z 创建，06:31:11Z 结束）与拉取请求运行 [48486742058](https://github.com/idp-xyz/idp-brantgo/actions/runs/48486742058)（06:21:53Z 创建，06:35:53Z 结束）：**都是第一次尝试即 success**，各 16 项作业全部成功 |
| 合并 | 2026-12-10T06:36:08Z，合并提交 `1dfac745b50d34088a9d71acc849cd6a5c3aed44` |
| `main` 上的推送运行 | [48488684792](https://github.com/idp-xyz/idp-brantgo/actions/runs/48488684792)，事件 push，头提交 `1dfac74`；2026-12-10T06:36:11Z 创建，06:44:19Z 结束；第一次尝试即 completed，**结论 success**；16 项作业全部 success |

这次合并带进 `main` 的：MFG、STK、CLM 的 HTTP 读取（`ADR-BR-NUM-007`，八条读取，迁移 `mfg/000003`、`stk/000003`、`clm/000003`）、库存流水按它自己的所有人可见（`ADR-BR-NUM-008`）、本机测试容器默认 100 个连接，以及档案 V1.25。它的运维须知见 26 号目录与设计文件 6.8。

有了它，`S7-12` 的四批与读取都在 `main`，五次合并在 `main` 上的推送运行都成功：47039801178（#30）、48251467305（#31）、48298253742（#32）、48460184507（#33）、48488684792（#34）。前四次见 23—26 号目录。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的 AI 运行器停止的修正（分支 `fix/agent-trace-flake`）与档案 V1.26 截至归档没有推送，没有远程运行。**

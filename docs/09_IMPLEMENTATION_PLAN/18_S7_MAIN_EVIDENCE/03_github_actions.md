# S7-02、S7-03、S7-04 进入 main：拉取请求 #23 与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 23`、`gh run view 46800008013` 在 2026-12-02 03:10—03:20 UTC 查得（主机时钟为 2026-12-01 晚，EST）。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#23](https://github.com/idp-xyz/idp-brantgo/pull/23) “The apparel industry plugin: costing, quote validation, tolerance, quality, packing and the AI side (S7-03, S7-04)”，分支 `s7/03-apparel-plugin` |
| 拉取请求的头提交 | `fefcb94ffea6d772306ab189f8b7737e4bec915f`；其上 32 项检查全部 SUCCESS |
| 合并 | 2026-12-02T03:05:46Z，合并提交 `ca71155406b048f01340cc99d49293f3475cbbad`（树与 `fefcb94` 相同） |
| `main` 上的推送运行 | [46800008013](https://github.com/idp-xyz/idp-brantgo/actions/runs/46800008013)，工作流 Brant M0 / PG16 / Bento RC2，事件 push，头提交 `ca71155`；2026-12-02T03:05:50Z 创建，03:11:47Z 结束；状态 completed，**结论 success** |
| 该运行的作业（16 项，全部 success） | static (modules, formatting, vet, lint, package rules)；bootstrap 1/6 至 6/6；bootstrap race 1/6 至 6/6；AI evaluation (scripted Q01 suite)；other packages (load smoke, consistency spikes)；brant-ci |

这次合并把 S7-03（插件本体、短溢装、质检、配比与装柜）与 S7-04（AI 行业契约与执行包指纹）的代码，以及档案 V1.15，带进了 `main`。S7-02 的验收里由 S7-03 的成本提供者实现的两项（分码估算、起染量分摊与缺金额拒绝）也因此在 `main` 上：`internal/plugins/apparel/cost_provider.go` 与它的测试在 `ca71155` 的树里（档案单元核对过）。

此前已在 `main` 的部分没有变：S7-01 是拉取请求 #17，合并提交 `d536161`，推送运行 45388078660；S7-02 的交付物是拉取请求 #18，合并提交 `f209800`，推送运行 45808514661。

这次推送运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，跑的是 `ca71155` 上的 17 族，其中 `ct14` 当时仍登记为适用于真实模型（改为只在脚本上成立是本版的提交 `d924d4d`，在这次运行之后，尚未推送）。它不是真实模型评测。**本版自己的提交（`ct14` 的改动与档案 V1.16）截至归档没有推送，没有远程运行。**

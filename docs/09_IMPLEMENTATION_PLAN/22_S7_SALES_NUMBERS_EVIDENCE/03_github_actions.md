# 编号页面的后端进入 main：拉取请求 #29 与合并提交的推送运行

时间都是 UTC。档案单元用 `gh pr view 29`、`gh run list --branch main --event push`、`gh run view 46889731588` 在 2026-12-02 17:12—17:26 UTC 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#29](https://github.com/idp-xyz/idp-brantgo/pull/29) “The reads behind the document numbering page; archive V1.20”，分支 `s7/11-numbering-config` |
| 拉取请求的头提交 | `0bb8b0c279141bf037ed8361c36ad5b135c1ef63`；其上 32 项检查全部 SUCCESS |
| 合并 | 2026-12-02T13:16:24Z，合并提交 `fecde756282d0c3d95047d63b1489b8fda6d0afe` |
| `main` 上的推送运行 | [46889731588](https://github.com/idp-xyz/idp-brantgo/actions/runs/46889731588)，事件 push，头提交 `fecde75`；2026-12-02T13:16:29Z 创建，13:23:44Z 结束；状态 completed，**结论 success**；16 项作业全部 success（静态检查、集成六片、竞态六片、脚本化评测、其余包、`brant-ci`） |

这次合并带进 `main` 的：工作台“单据编号”页面需要的后端（单据类型目录、规则预览、计数与已发号码的读取，配置的经过，标准方案，五个岗位模板的 `number.issue`，`config.lookup` 给出单据类型，迁移 `pol/000011`、`pol/000012`）与档案 V1.20。它是 WBS `S7-11` 的后端部分；页面在前端仓库，不是本档案的证据，所以 `S7-11` 仍是 PARTIAL。

此前一次合并：档案 V1.19 与编号机制是拉取请求 #28，合并提交 `d5d9eec`，推送运行 46865538217 结论 success。

这些运行里的 “AI evaluation (scripted Q01 suite)” 是脚本化评测，不是真实模型评测。**本版所记的 `S7-12` 第 1 批（分支 `s7/12a-sales-numbers`）与档案 V1.21 截至归档没有推送，没有远程运行。**

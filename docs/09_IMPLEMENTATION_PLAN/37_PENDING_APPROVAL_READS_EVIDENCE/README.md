# 37 · 待审批事项的读取（档案 V1.36，2026-12-22）

1. **读取，在本机分支上。** 负责人 2026-12-22 同意的方案：“好，先把待审批列表做全，审批按钮下一轮再加”。五个新列表：订单变更 GET /trd/order_amendments、采购订单变更 GET /pur/purchase_commitment_changes、已交货物处置 GET /pur/purchase_commitment_dispositions、商业放行 GET /ful/commercial_releases（payment_blocked=true 只留被付款条件挡住的）、替代料 GET /cst/cost_bom_substitutions；报价和订单列表多了 awaiting_decision（哪次审核在等、谁提交、何时，报价还说是否只差毛利例外），采购承诺列表多了申请人；GET /auth/permissions 只回答调用者本人的权限。caller_involved 说调用者参与过这件事，决定命令会因独立性拒绝；能不能批仍由决定命令当时判定。可见范围没有放宽，每个列表和它按 ID 的读取同一条规则；没有迁移、命令、权限或状态的变化。代码是 `ui/pending-approvals` 的 `ff33eab`。写本目录时没有推送，不在 `main`，没有 GitHub Actions 运行。全文在工程契约 7.7。
2. **已在 `main`**：档案 V1.35 与出运单证的读取随拉取请求 #45（头提交 7b5b5f0，32 项检查全部成功）于 2026-12-22T06:43:17Z 进入 main（合并提交 1b1b7db，推送运行 50992983848 成功，16 项作业）。

代码、门禁与本目录都出自主导者；没有独立评审。本机的部分是 E2。时间都写 UTC。

| 文件 | 内容 |
|---|---|
| 01_environment.json | 主机、分支、负责人的话、契约的变化与 SHA-256、门禁、没有执行的项目、与 36 号目录快照的差异 |
| 02_go_source_manifest.txt | `ff33eab` 的源码 SHA-256，1,815 个文件（规则与 36 号目录相同）；与 36 号目录相比改了 26 个，多了 2 个，少了 0 个 |
| 03_github_actions.md | 拉取请求 #45 的运行与合并 |
| 04_local_gates.md | 本机门禁与没有执行的项目 |

前端的页面在另一个仓库 `idp-brant-web`，不是本档案的证据。

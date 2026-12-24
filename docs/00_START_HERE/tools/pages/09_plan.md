---
output: 09_IMPLEMENTATION_PLAN/01_IDP_Brant_Implementation_Master_Plan_Go_V0.1.html
title: IDP Brant 工程实施总体计划 · Go V0.1
short: 工程实施总体计划 / Go V0.1
kicker: IDP BRANT / 09 IMPLEMENTATION PLAN
doc_title: 工程实施总体计划 · Go V0.1
doc_desc: M0 与 S1—S8 · {{=wbsTasks}} 项工作 · Python 行为等价 · 服装插件与商业化交付闭环 · 角色、节奏与证据
meta: 版本=V0.2 Candidate; 日期=2026-12-01（S7 状态：四项 DONE_CI，#23 已合并）; 状态=候选 · 无已批准排期; 门禁=G0–G5 NO-GO
stage: 09 · 工程实施总体计划
eyebrow: IMPLEMENTATION PLAN
search: 搜索工作编号、上下文、S7、S8 或验收
foot: Implementation Plan V0.2 · 2026-11-24 · S7 status 2026-12-01
---
<span class="scope-badge">PLAN CANDIDATE / M0–S8 · {{=wbsTasks}} TASKS / NO APPROVED SCHEDULE</span>

<h2>一次做一个可验收的纵向切片：从无头交易内核（M0–S6）走向完整可交付外贸产品（S7–S8）</h2>

<p class="lede">计划把 IDP Brant 实施分为 <b>M0 工程基线</b>与 <b>S1—S8</b> 共 10 个阶段、<b>{{=wbsTasks}} 项工作</b>。S1—S3 对齐 Python V0.50（T01＋共享基础、T02、T03＋T04）以行为等价守住交易内核；S4 补齐 AI-Native 任务层与评测；S5／S5R 与 S6 完成 B0 扩展与 R1 后端条件模块；2026-11-24 依据对照 SAP 与富通天下的六大差距评估，正式纳入 <b>S7（服装行业插件与可交付产品闭环，9 项）</b>与 <b>S8（复杂外贸专项与规模化商业发布，4 项）</b>，实现软件闭环与商业发布路径全覆盖。</p>

::: cover
- 机器可读源 | 02_IDP_Brant_WBS_V0.1.json 与 03_IDP_Brant_WBS_V0.1.csv。
- 顺序依据 | 产品基线 14.1 的 P0 依赖顺序；仓库结构基线的“随真实代码创建目录”原则。
- 排期 | 不给出日期与人力；须在 G0 客户证据与 G1 技术准入之后评估。
:::

## 01 计划原则 {#s1}

:::cards
- 原则一 | 纵向切片，不先建空脚手架 | 每个切片都从命令、聚合、迁移、测试走到可重放的业务结果；目录随第一段真实代码创建。
- 原则二 | 以等价性降低风险 | S1—S3 的退出条件是对应 Python 测试映射行全部有结论（通过、不适用或因 ADR 替代）。
- 原则三 | 阻断项前置 | ADR-BR-004、ADR-BR-011 与十进制实现在 M0 用 PG16 实测后裁决，避免 S2、S3 返工。
- 原则四 | 证据回写档案 | 每个切片的测试、CI 与 PG16 证据像 Cargo V2.4—V2.9 那样回写到 06、10、12 阶段与版本登记。
:::

## 02 阶段路线 {#s2}

{{wbs_roadmap fig="FIG 01"}}

{{wbs_phases}}

## 03 M0 工程基线 {#s3}

M0 建立可构建、可迁移、可测试的空产品仓库，并完成阻断 ADR 的实测原型。M0 不包含业务功能。

{{wbs_tasks phase=M0}}

## 04 S1 主数据与询价切片 {#s4}

S1 交付 EVD、PTY、CAT、POL、INQ 五个上下文，与 Python 的 BC-T01 和共享基础 V0.2 行为等价。它是后续所有上下文的上游，也是第一次验证编译器边界、import 白名单与每上下文独立事务 owner 的切片。

{{wbs_tasks phase=S1}}

## 05 S2 寻源与核价切片 {#s5}

S2 交付 SUP 与 CST，与 Python T02 行为等价，并第一次实现跨上下文资格守卫（S2-06），其方式取决于 ADR-BR-004 的裁决。

{{wbs_tasks phase=S2}}

## 06 S3 报价、确认、订单与采购草稿 {#s6}

S3 交付 TRD 与 PUR 的采购草稿，与 Python T03、T04（A1—A46）行为等价。这是最大的切片，按聚合拆为十二项工作；结束时出具 V0.50 等价性报告，并在 PG16 上重放 BC-AT01 人工链。

{{wbs_tasks phase=S3}}

## 07 S4 业务任务与 AI-Native {#s7}

S4 交付 TSK、internal/ai、Inbox 与真实 AI 评测，是 P0 退出的前提。产品基线明确：仅人工链可用不满足 AI-Native 要求，P0 最终退出需要 BC-AT28 真实 AI 目标链。

{{wbs_tasks phase=S4}}

## 08 S5 B0 受限试点扩展 {#s8}

{{wbs_tasks phase=S5}}

S5 完成后，2026-11-13 的 S5R 模拟签核（证据层级 E0，不是真人签核；10 阶段第 10 章）以 SAP 与富通天下为参照裁决了 S5 的 47 项待决问题与设计缺口。设计源已由 R0 修订；S5 各项的完成状态只对其原范围成立，改变的范围由下列 S5R 实现单元承担（R3 与 S4 的 TRD 对象控制冲突，排在 S4 A2 之后）。

{{wbs_tasks phase=S5R}}

## 09 S6 R1 完整首发（无头后端切片） {#s9}

{{wbs_tasks phase=S6}}

2026-11-23 的执行结果在 [S6 执行报告](14_IDP_Brant_S6_Execution_Report_V0.1.html) 与 [15_S6_EVIDENCE](15_S6_EVIDENCE/README.md)，公开支持矩阵与发布规格在 [R1 发布规格与 G5 材料 V0.1](16_IDP_Brant_R1_Release_Specification_and_G5_Package_V0.1.html)。`S6-01` 至 `S6-05` 与 `S6-07` 已在 `07601c8` 与 `8066e1c`（含报价变更上限、委外累计上限与交接货号、五条渠道命令 HTTP）通过远程 CI，为 `DONE_CI`。`S6-06` 为 `PARTIAL`，G5 仍为模拟 `NO-GO`。BIP 已于 2026-11-23 经负责人确认永久退出路线。

## 09B S7 服装行业插件与可交付产品闭环 {#s9b}

2026-11-24 依据对照 SAP 外贸套件与富通天下外贸系统的客观差距评估，正式将以下 9 项工作纳入 S7，把无头后端核心升级为可直接交付服装与一般贸易出口企业上线使用的完整产品。服装行业插件（`S7-01`—`S7-04`）的详细设计见 [服装行业插件详细设计说明书 V0.1](../05_TACTICAL_DDD/07_IDP_Brant_Apparel_Industry_Plugin_Detailed_Design_V0.1.html)；它原是编码前文件，2026-12-01 已按实现回写。

2026-12-02 增加三项（`S7-10`—`S7-12`）：负责人决定所有业务单据的编号都用平台库 `idp-platform-go` 的 numbering，其余还没有编号的单据也要有正式编号，编号规则由用户在界面里自己维护。三项的编号由文档单元提出，主导者已确认；设计见 [单据编号设计 V0.1](../05_TACTICAL_DDD/08_IDP_Brant_Document_Numbering_Design_V0.1.html)。

{{wbs_tasks phase=S7}}

### S7 的实际状态（2026-12-24，档案 V1.46）

服装行业插件的四项（`S7-01`—`S7-04`）代码已建成，现在全部在 `main` 上，四项都是 `DONE_CI`。时间写的是 UTC；主机时钟是 EST，#23 的合并在主机上是 2026-12-01 晚。

| 工作 | 状态 | 拉取请求与合并提交 | `main` 上成功的推送运行 |
|---|---|---|---|
| `S7-01` 插件底座与防混单 | `DONE_CI` | #17，合并提交 `d536161`（2026-11-24） | [45388078660](https://github.com/idp-xyz/idp-brantgo/actions/runs/45388078660) |
| `S7-02` 款色码、样衣与成本 BOM | `DONE_CI` | 交付物：#18，合并提交 `f209800`（2026-11-26）。验收里的分码估算与起染量分摊（由 `S7-03` 的成本提供者实现）：#23，合并提交 `ca71155` | [45808514661](https://github.com/idp-xyz/idp-brantgo/actions/runs/45808514661)（#18）；[46800008013](https://github.com/idp-xyz/idp-brantgo/actions/runs/46800008013)（#23） |
| `S7-03` 插件本体、短溢装、质检、配比与装柜 | `DONE_CI` | #23（头提交 `fefcb94`，32 项检查全部成功），2026-12-02T03:05:46Z 合并，合并提交 `ca71155` | [46800008013](https://github.com/idp-xyz/idp-brantgo/actions/runs/46800008013)：2026-12-02T03:11:47Z 结束，结论成功，16 项作业全部成功（静态检查、集成六片、竞态六片、脚本化评测、其余包、`brant-ci`） |
| `S7-04` AI 行业契约与执行包指纹 | `DONE_CI` | 同上，#23 | 同上；其中的脚本化评测是 17 族。真实模型上的两个服装族 2026-12-23 各 5/5（#77） |

**这一节在 V1.15 写的是另一个状态，当时属实，现在已过时：** V1.15 归档时 `S7-03` 与 `S7-04` 只在本机分支 `s7/03-apparel-plugin`（`4e0926b`），没有推送，`S7-02`、`S7-03`、`S7-04` 写的是 `DONE_LOCAL`；`S7-02` 当时不写 `DONE_CI` 的理由是它验收里的估算与分摊不在 `main` 上。#23 合并后这两条都不再成立：成本提供者 `internal/plugins/apparel/cost_provider.go` 与证明 `APP-T11`、`APP-T12` 的测试在 `ca71155` 的树里，并随推送运行跑过。`4e0926b` 的本机门禁（2026-11-26 19:10—19:20 UTC）留在 [17_S7_EVIDENCE](17_S7_EVIDENCE/README.md)；#23 与推送运行的记录在 [18_S7_MAIN_EVIDENCE](18_S7_MAIN_EVIDENCE/README.md)。

那时仍然没有的：真实模型上的评测（`make ai-eval-live` 自 `S7-04` 起没有执行，三个服装评测族只有脚本化证据；2026-12-23 已补上，见下面的 `S7-09`）、`make eer-live`、真实服装客户与真人签核。V1.16 在这里写它自己的提交（评测族 `ct14` 的改动与档案 V1.16）没有推送，当时属实；此后它们随拉取请求 #24 于 2026-12-02T04:16:18Z 进入 `main`（合并提交 `606b1c5`，推送运行 [46808657203](https://github.com/idp-xyz/idp-brantgo/actions/runs/46808657203) 成功，16 项作业）。V1.17 在这里写它自己的提交（岗位模板、测试与档案）没有推送，当时属实；此后它们随拉取请求 #26（头提交 `bda55a4`，32 项检查全部成功）于 2026-12-02T07:25:07Z 进入 `main`（合并提交 `fb0a540`，推送运行 [46832480478](https://github.com/idp-xyz/idp-brantgo/actions/runs/46832480478) 成功，16 项作业）。档案 V1.18 也已随拉取请求 #27 进入 `main`（合并提交 `3361089`）。档案 V1.19 与它所记的编号代码已随拉取请求 #28（头提交 `a1f4c35`，32 项检查全部成功）于 2026-12-02T10:52:18Z 进入 `main`（合并提交 `d5d9eec`，推送运行 [46865538217](https://github.com/idp-xyz/idp-brantgo/actions/runs/46865538217) 成功，16 项作业）。档案 V1.20 与它所记的编号页面后端已随拉取请求 #29（头提交 `0bb8b0c`，32 项检查全部成功）于 2026-12-02T13:16:24Z 进入 `main`（合并提交 `fecde75`，推送运行 [46889731588](https://github.com/idp-xyz/idp-brantgo/actions/runs/46889731588) 成功，16 项作业）。档案 V1.21 与它所记的 `S7-12` 第 1 批已随拉取请求 #30（头提交 `9ee12b8`，32 项检查全部成功）于 2026-12-03T05:03:40Z 进入 `main`（合并提交 `17ec313`，推送运行 [47039801178](https://github.com/idp-xyz/idp-brantgo/actions/runs/47039801178) 成功，16 项作业）。档案 V1.22 与它所记的 `S7-12` 第 2 批已随拉取请求 #31（头提交 `f1e0e07`，32 项检查全部成功）于 2026-12-09T07:22:32Z 进入 `main`（合并提交 `d3ab79f`，推送运行 [48251467305](https://github.com/idp-xyz/idp-brantgo/actions/runs/48251467305) 成功，16 项作业；分支上的推送与拉取请求运行第一次各因 GitHub 运行器从 `gopkg.in` 取模块得到 502 在静态检查失败，重跑成功）。档案 V1.23 与它所记的 `S7-12` 第 3 批已随拉取请求 #32（头提交 `91ebc90`，32 项检查全部成功）于 2026-12-09T12:06:52Z 进入 `main`（合并提交 `d0be7dd`，推送运行 [48298253742](https://github.com/idp-xyz/idp-brantgo/actions/runs/48298253742) 成功，16 项作业；拉取请求运行 48294589642 第一次在“bootstrap race 6/6”失败于一个早已存在的偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential`，重跑成功）。档案 V1.24 与它所记的 `S7-12` 第 4 批已随拉取请求 #33（头提交 `8d07c4b`，32 项检查第一次运行即全部成功）于 2026-12-10T02:54:04Z 进入 `main`（合并提交 `9f5984a`，推送运行 [48460184507](https://github.com/idp-xyz/idp-brantgo/actions/runs/48460184507) 成功，16 项作业）。档案 V1.25 与它所记的 MFG、STK、CLM 的读取已随拉取请求 #34（头提交 `bca670b`，32 项检查第一次运行即全部成功）于 2026-12-10T06:36:08Z 进入 `main`（合并提交 `1dfac74`，推送运行 [48488684792](https://github.com/idp-xyz/idp-brantgo/actions/runs/48488684792) 成功，16 项作业）。档案 V1.26 与它所记的 AI 运行器停止的修正已随拉取请求 #35（头提交 `3cadc25`，32 项检查第一次运行即全部成功）于 2026-12-10T09:46:13Z 进入 `main`（合并提交 `6084795`，推送运行 [48517990997](https://github.com/idp-xyz/idp-brantgo/actions/runs/48517990997) 成功，16 项作业）。档案 V1.27 的提交与它所记的结果不明的模型调用怎样计费（规则 `ai.unknown_call_charge.v1`，[S4 执行报告第 16 节](10_IDP_Brant_S4_Execution_Report_V0.1.html#s16)）写入时都没有推送，随后随拉取请求 #36（头提交 `970005d`，32 项检查全部成功）于 2026-12-11T01:20:39Z 进入 `main`（合并提交 `7ad13a6`，推送运行 [48689354551](https://github.com/idp-xyz/idp-brantgo/actions/runs/48689354551) 成功，16 项作业）；档案 V1.28 与采购、质检、出运的列表读取随拉取请求 #37 于 2026-12-16T08:43:13Z 进入 `main`（合并提交 `2723c8a`）；档案 V1.29 与它所记的结算与报关的列表读取随拉取请求 #38 于 2026-12-16T09:32:34Z 进入 `main`（合并提交 `30c52be`，推送运行 [49764959905](https://github.com/idp-xyz/idp-brantgo/actions/runs/49764959905) 成功）；档案 V1.30 与它所记的 STL 读取的后续随拉取请求 #39（头提交 `2ae5cc3`，32 项检查全部成功；拉取请求运行 49801673983 第一次在“bootstrap race 6/6”失败于 `TestTwoRunnersResumingAtOnceSendOnce`，重跑成功）于 2026-12-16T13:17:26Z 进入 `main`（合并提交 `5530564`，推送运行 [49805745894](https://github.com/idp-xyz/idp-brantgo/actions/runs/49805745894) 成功，16 项作业）；档案 V1.31 的提交与它所记的执行器修正（那次失败的原因：两个运行器同时恢复同一任务时，发送者的对账重放了另一个运行器在发送途中得到的答案，[S4 执行报告第 17 节](10_IDP_Brant_S4_Execution_Report_V0.1.html#s17)）写入时都没有推送，随后随拉取请求 #40（头提交 `d7fb42e`，32 项检查第一次运行即全部成功）于 2026-12-21T08:49:03Z 进入 `main`（合并提交 `d29b41a`，推送运行 [50763594679](https://github.com/idp-xyz/idp-brantgo/actions/runs/50763594679) 成功，16 项作业）；档案 V1.32 的提交与它所记的五个页面的读取写入时都没有推送，随后随拉取请求 #41（头提交 `2add565`，32 项检查第一次运行即全部成功）于 2026-12-21T12:46:03Z 进入 `main`（合并提交 `84718eb`，推送运行 [50803718763](https://github.com/idp-xyz/idp-brantgo/actions/runs/50803718763) 成功，16 项作业）；档案 V1.33 的提交与它所记的报价列表的有效期写入时都没有推送，随后随拉取请求 #42（头提交 8c4271f；推送运行 50975508433 第一次在“other packages”失败于一个与它无关的旧测试，只重跑失败的作业后 32 项检查全部成功）于 2026-12-22T05:05:06Z 进入 main（合并提交 093df72，推送运行 50977695347 成功，16 项作业）；那个旧测试 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 的时序问题（写失败由另一个 goroutine 布置，整个请求可能先发完）随拉取请求 #43（只改测试，头提交 c3850b0，32 项检查全部成功）于 2026-12-22T05:25:22Z 进入 main（合并提交 59fa40c）；档案 V1.34 的提交与它所记的只看已过期的过滤写入时都没有推送，随后随拉取请求 #44（头提交 7c4cdd3，32 项检查全部成功）于 2026-12-22T05:45:46Z 进入 main（合并提交 d6d16d8，推送运行 50983896618 成功，16 项作业）；档案 V1.35 的提交与它所记的出运单证的读取写入时都没有推送，随后随拉取请求 #45（头提交 7b5b5f0，32 项检查全部成功）于 2026-12-22T06:43:17Z 进入 main（合并提交 1b1b7db，推送运行 50992983848 成功，16 项作业）；档案 V1.36 的提交与它所记的待审批事项的读取（`S7-06` 的表的最后一行）写入时都没有推送，随后随拉取请求 #46（头提交 eed4155，32 项检查全部成功）于 2026-12-22T08:09:12Z 进入 main（合并提交 5a22e53；推送运行 51007399380 失败，16 项作业成功 14 项：竞态作业里 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 失败，汇总作业随之失败）；拉取请求 #47（头提交 20691fb，32 项检查全部成功）于 2026-12-22T08:59:01Z 进入 main（合并提交 31d0cd3，推送运行 51016602796 成功，16/16 项作业），改正那个测试；档案 V1.37 的提交写入时没有推送，随后随拉取请求 #48（头提交 4f52f68，32 项检查全部成功）于 2026-12-22T09:30:45Z 进入 main（合并提交 caeee13，推送运行 51022834239 成功，16 项作业）；采购条款的列表读取（`S7-06` 的表的最后一行）随拉取请求 #49（头提交 03ee11f，32 项检查全部成功）于 2026-12-22T10:28:16Z 进入 main（合并提交 234b62b，推送运行 51034181209 成功，16 项作业）；档案 V1.38 的提交写入时没有推送。V1.27 的模型调用规则与 V1.31 的执行器修正都属于 `S4-03` 的范围（`internal/ai` 的执行与账本），`S4-03` 仍是 `DONE_CI`，没有新增 WBS 项。上面提到的偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential` 的原因已查明并修正（随 #35 在 `main`，[S4 执行报告第 15 节](10_IDP_Brant_S4_Execution_Report_V0.1.html#s15)）。

`APP-T01`—`APP-T13` 各由哪些测试证明、哪一半没有被证明，实现与设计的 30 处差异（第 30 处是 2026-12-02 负责人决定保持的：款式、样衣批准与成本 BOM 的命令不校验插件是否启用），以及 13 项未建成与已知限制，都写在设计文件的第 09、11 章与各章末尾，本计划不重复；`DONE_CI` 说的是验收测试在远程 CI 上通过，不是那 13 项已经建成。六项业务参数 `APP-D01`—`APP-D06`：2026-12-02 负责人陈述，一位有二十年经验的业务专家已确认这六项，软件现有的默认处理是对的。档案里没有这位专家的姓名、确认日期与书面记录，也没有设计文件 10.2 表中各责任角色的书面确认；这是否满足进入真实服装客户 B0 试点（G0 / G3）前的书面确认要求，由负责人决定。本计划此前（至 V1.17）写的是“仍待真实服装业务角色确认”。

**拼柜、邮件与总账凭证（`S7-05`、`S7-07`、`S7-08`，2026-12-22 建成并进入 `main`）。** 交付了什么、哪些没有经机构确认，写在 [S7 与 S8 执行报告](40_IDP_Brant_S7_S8_Execution_Report_V0.1.html) 第 02、04、05 章，这里不重复。

| 工作 | 状态 | 拉取请求与合并提交 | `main` 上成功的推送运行 | 没有验证的 |
|---|---|---|---|---|
| `S7-05` 拼柜出运与运费按实测分摊 | `DONE_CI` | #55，合并提交 `2a0c416` | [51149389684](https://github.com/idp-xyz/idp-brantgo/actions/runs/51149389684) | 没有对接真实船公司或货代；柜号只查校验位 |
| `S7-07` 标准邮件（IMAP／SMTP） | `DONE_CI` | #56，合并提交 `052c1de` | [51161180694](https://github.com/idp-xyz/idp-brantgo/actions/runs/51161180694) | 没有接过任何真实的邮件服务商；不支持 OAuth 登录 |
| `S7-08` 总账凭证按批导出 | `DONE_CI` | #54，合并提交 `5e87538` | [51141340728](https://github.com/idp-xyz/idp-brantgo/actions/runs/51141340728) | 没有把任何文件导进过金蝶或用友 |

`S7-06`（前端工作台）为 `DONE_LOCAL`：页面在另一个仓库（私有，它的 CI 跑类型检查、单元测试和构建），验收用的浏览器回归只在本机跑。后端的部分和页面的验收在下表：

| 事项 | 状态 | 依据 |
|---|---|---|
| 本仓库为工作台提供的列表读取与读取响应 schema | 在 `main` | 拉取请求 #18 至 #22 |
| 核价、成本 BOM、款式与样衣页面要用的六条列表读取（`/cst/costing_contexts`、`/cst/cost_scenarios`、`/cst/cost_snapshots`、`/cst/cost_boms`、`/cat/items`、`/cat/sample_approvals`）、九条按 ID 读取的响应 schema，以及谁能读到成本的那一条规则 | 在 `main` | 拉取请求 [#25](https://github.com/idp-xyz/idp-brantgo/pull/25)（头提交 `56141d7`，32 项检查全部成功），2026-12-02T05:47:38Z 合并，合并提交 `84139d1`；推送运行 [46819716312](https://github.com/idp-xyz/idp-brantgo/actions/runs/46819716312) 结论成功，16 项作业全部成功。六条读取自 V1.17 起登记在读取目录 |
| 业务岗位读取行业插件状态（`ext.read`，页面在填表前据此说明服装插件是否启用） | 在 `main` | 负责人决定 2026-12-02；档案 V1.17 的提交，随拉取请求 #26 于 2026-12-02T07:25:07Z 合并（合并提交 `fb0a540`，推送运行 46832480478 成功）；证据见 [19_S7_READS_AND_ROLES_EVIDENCE](19_S7_READS_AND_ROLES_EVIDENCE/README.md) |
| 采购、供应商交货、检验与放行、出运页面要用的六条列表读取（`/pur/purchase_drafts`、`/pur/purchase_commitments`、`/pur/supplier_deliveries`、`/qlt/inspections`、`/qlt/quality_releases`、`/ful/shipments`）与 18 条按 ID 读取的 200 响应 schema | 在 `main`：本机分支 `ui/ui-reads-a` 的 `b03ab10` 连同档案 V1.28 随拉取请求 [#37](https://github.com/idp-xyz/idp-brantgo/pull/37)（头提交 `42cddbf`，32 项检查全部成功）于 2026-12-16T08:43:13Z 合并，合并提交 `2723c8a` | 负责人 2026-12-15：“先做结算、采购、发运、质检、报关的单据页面”；主导者的计划：先做只读的列表与详情页，后端分两个单元，这是 PUR、QLT、FUL 的那个。列表的规则与仍开着的见工程契约 7.1；合并前的证据见 [29_UI_GOODS_FLOW_READS_EVIDENCE](29_UI_GOODS_FLOW_READS_EVIDENCE/README.md)，#37 的运行见 [30_UI_MONEY_CUSTOMS_READS_EVIDENCE](30_UI_MONEY_CUSTOMS_READS_EVIDENCE/03_github_actions.md) |
| 对账结算、收款与核销、费用与应付、报关页面要用的 STL 六条列表读取（`/stl/settlement_statements`、`/stl/receivables`、`/stl/payables`、`/stl/fund_records`、`/stl/credit_notes`、`/stl/charges`），CNX 的报关案、单证包与证书三条列表改为分页，STL 13 条与 CNX 5 条读取的 200 响应 schema | 在 `main`：本机分支 `ui/ui-reads-b`（代码 `1e69b7b`，与档案 V1.28 合并为 `ae77c46`）连同档案 V1.29 随拉取请求 [#38](https://github.com/idp-xyz/idp-brantgo/pull/38)（32 项检查全部成功）于 2026-12-16T09:32:34Z 合并，合并提交 `30c52be` | 同一句话的第二个单元。看见的规则、不给余额、未通过核验的证书、对已有调用者的变化与仍开着的见工程契约 7.2；合并前的证据见 [30_UI_MONEY_CUSTOMS_READS_EVIDENCE](30_UI_MONEY_CUSTOMS_READS_EVIDENCE/README.md)，#38 的运行见 [31_STL_READ_FOLLOWUPS_EVIDENCE](31_STL_READ_FOLLOWUPS_EVIDENCE/03_github_actions.md) |
| STL 读取的后续：应付调整的按 ID 读取（`/stl/payable_adjustments/{id}`）、期初余额列表分页（合计只在第一页）、订单结算位置只答订单账户的读者并扣下算进看不见单据的合计、对账单列表的 `commitment_id` 只留采购对账单、九条列表写明枚举与格式 | 在 `main`：本机分支 `fix/stl-read-followups` 的 `39cdbdd` 连同档案 V1.30 随拉取请求 [#39](https://github.com/idp-xyz/idp-brantgo/pull/39)（头提交 `2ae5cc3`，32 项检查全部成功）于 2026-12-16T13:17:26Z 合并，合并提交 `5530564` | 负责人 2026-12-16：“继续全做”，主导者认为包括页面单元记下的这些后端问题；主导者的决定与对已有调用者的变化见工程契约 7.3；证据见 [31_STL_READ_FOLLOWUPS_EVIDENCE](31_STL_READ_FOLLOWUPS_EVIDENCE/README.md) |
| 贸易合规、出口许可、退税与进项发票、客户信用、订单损益页面要用的读取：CNX 跨订单的合规检查列表（`/cnx/trade_compliance_checks`），许可证、采购发票、退税案与期初退税材料四条列表改为分页；STL 的客户信用、额度申请（与它的按 ID 读取）、占用、信用决定与订单损益五条列表；TRD 的进程内查找 `OrderSightSetLookups`；CNX、PTY、STL 11 条已有的按 ID 与按对象读取的 200 响应 schema | 在 `main`：本机分支 `ui/ui-reads-c`（`550649c`）与 `ui/ui-reads-d`（`174507e`）合并为 `9d06d01`，连同档案 V1.32 随拉取请求 [#41](https://github.com/idp-xyz/idp-brantgo/pull/41)（头提交 `2add565`，32 项检查全部成功）于 2026-12-21T12:46:03Z 合并，合并提交 `84718eb` | 负责人 2026-12-21：“做缺读取接口的那几个页面”；两个后端单元，各经一个独立代理只读评审（不是人的评审）；看见的规则、主导者的决定、对已有调用者的变化与仍开着的见工程契约 7.4；合并前的证据见 [33_UI_COMPLIANCE_CREDIT_READS_EVIDENCE](33_UI_COMPLIANCE_CREDIT_READS_EVIDENCE/README.md)，#41 的运行见 [34_QUOTE_LIST_EXPIRY_EVIDENCE](34_QUOTE_LIST_EXPIRY_EVIDENCE/03_github_actions.md) |
| 报价列表（`/trd/quotes`）给出生效修订的有效期终点与读页时是否已过期 | 在 `main`：本机分支 `ui/quote-list-expiry` 的 `f1bd94e` 连同档案 V1.33 随拉取请求 [#42](https://github.com/idp-xyz/idp-brantgo/pull/42) 于 2026-12-22T05:05:06Z 合并，合并提交 `093df72` | 负责人 2026-12-21：“把报价列表也加上‘已过期’标记”；见工程契约 7.5；合并前的证据见 [34_QUOTE_LIST_EXPIRY_EVIDENCE](34_QUOTE_LIST_EXPIRY_EVIDENCE/README.md)，#42 的运行见 [35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE](35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE/03_github_actions.md) |
| 报价列表只看已过期的过滤（`?active_expired=true`） | 在 `main`：本机分支 `ui/quote-list-expired-filter` 的 `af23e91` 连同档案 V1.34 随拉取请求 [#44](https://github.com/idp-xyz/idp-brantgo/pull/44) 于 2026-12-22T05:45:46Z 合并，合并提交 `d6d16d8` | 负责人 2026-12-22：“给报价列表加上只看已过期的筛选”；见工程契约 7.5；合并前的证据见 [35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE](35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE/README.md)，#44 的运行见 [36_SHIPMENT_DOCUMENT_READS_EVIDENCE](36_SHIPMENT_DOCUMENT_READS_EVIDENCE/03_github_actions.md) |
| 出运单证的读取（`/ful/document_sets` 列表、四条读取的响应 schema、随出运单可见） | 在 `main`：本机分支 `ful/document-set-reads` 的 `851d9ee` 连同档案 V1.35 随拉取请求 [#45](https://github.com/idp-xyz/idp-brantgo/pull/45) 于 2026-12-22T06:43:17Z 合并，合并提交 `1b1b7db` | 负责人 2026-12-22 同意的方案：“好，按方案做，看得到出运单就看得到单证”；见工程契约 7.6；合并前的证据见 [36_SHIPMENT_DOCUMENT_READS_EVIDENCE](36_SHIPMENT_DOCUMENT_READS_EVIDENCE/README.md)，#45 的运行见 [37_PENDING_APPROVAL_READS_EVIDENCE](37_PENDING_APPROVAL_READS_EVIDENCE/03_github_actions.md) |
| 待审批事项的读取（五个列表、`awaiting_decision`、`caller_involved`、`/auth/permissions`） | 在 `main`：本机分支 `ui/pending-approvals` 的 `ff33eab` 连同档案 V1.36 随拉取请求 [#46](https://github.com/idp-xyz/idp-brantgo/pull/46) 于 2026-12-22T08:09:12Z 合并，合并提交 `5a22e53` | 负责人 2026-12-22 同意的方案：“好，先把待审批列表做全，审批按钮下一轮再加”；见工程契约 7.7；合并前的证据见 [37_PENDING_APPROVAL_READS_EVIDENCE](37_PENDING_APPROVAL_READS_EVIDENCE/README.md)，#46、#47 的运行见 [38_PENDING_APPROVAL_READS_MAIN_EVIDENCE](38_PENDING_APPROVAL_READS_MAIN_EVIDENCE/03_github_actions.md) |
| 采购条款的列表（`GET /sup/purchase_terms`；按 ID 的读取有了响应 schema） | 在 `main`：`03ee11f` 随拉取请求 [#49](https://github.com/idp-xyz/idp-brantgo/pull/49) 于 2026-12-22T10:28:16Z 合并，合并提交 `234b62b` | 负责人 2026-12-22 的话：“然后给采购条款加列表接口”；见工程契约 7.8；门禁与运行见 [39_PURCHASE_TERMS_LIST_EVIDENCE](39_PURCHASE_TERMS_LIST_EVIDENCE/README.md) |
| 草稿作废后的采购订单可以拒绝；采购订单取消或修订前进后，等审批的变更可以拒绝 | 在 `main`：拉取请求 [#51](https://github.com/idp-xyz/idp-brantgo/pull/51)，合并提交 `8056620` | 工作台的审批按钮要用；见 [S7 与 S8 执行报告](40_IDP_Brant_S7_S8_Execution_Report_V0.1.html) 第 01 章 |
| 里程碑计划与出口批次按订单、出运单查；跨订单的分配复核与出运复核列表；一批订单的采购覆盖 | 在 `main`：拉取请求 [#52](https://github.com/idp-xyz/idp-brantgo/pull/52)、[#53](https://github.com/idp-xyz/idp-brantgo/pull/53)，合并提交 `73c6a77`、`3d99886` | 同上，第 03 章 |
| 契约里每一个读取都写明它的回答；34 个新读取；审计分页 | 在 `main`：拉取请求 [#57](https://github.com/idp-xyz/idp-brantgo/pull/57)，合并提交 `bfd3192` | 同上，第 03 章 |
| 服务端拒绝时可能说的每一句理由发布成清单，页面照它给出中文 | 在 `main`：拉取请求 [#63](https://github.com/idp-xyz/idp-brantgo/pull/63)，合并提交 `5d5561a` | 见[S7 与 S8 执行报告](40_IDP_Brant_S7_S8_Execution_Report_V0.1.html) 第 13 章的 1.67 |
| 放行台的十一个守卫逐个说明、料的交接、名称与正式单号按一批编号查、列表带金额 | 在 `main`：拉取请求 [#64](https://github.com/idp-xyz/idp-brantgo/pull/64)，合并提交 `0577310` | 同上，第 10 章 |
| 每条命令都有对账路由；AI 的预算、不同意、费用更正；跨上下文的审计；银行流水 | 在 `main`：拉取请求 [#65](https://github.com/idp-xyz/idp-brantgo/pull/65)，合并提交 `a7e80ee` | 同上，第 10、11 章 |
| 收款账户、旧订单带入、人给 AI 的一句话 | 在 `main`：拉取请求 [#66](https://github.com/idp-xyz/idp-brantgo/pull/66)，合并提交 `2b50338` | 同上，第 12 章 |
| 发给客户的单据写给客户看；等检验和放行的清单 | 在 `main`：拉取请求 [#67](https://github.com/idp-xyz/idp-brantgo/pull/67)，合并提交 `1a49e26` | 同上，第 12 章 |
| 发给供应商的采购订单单据；索赔与结清它的单据 | 在 `main`：拉取请求 [#69](https://github.com/idp-xyz/idp-brantgo/pull/69)，合并提交 `084e22f` | 同上，第 12.6、12.7 章 |
| 工作台页面本身 | 建成，`DONE_LOCAL`：浏览器回归 389 项通过、0 项失败、4 项按计划 NOT EXECUTED（2026-12-23，本机） | 在另一个仓库 `idp-brant-web`（私有的 GitHub 仓库，2026-12-23 起有远端；CI 跑类型检查、单元测试和构建），代码不在本档案里；回归的报告在 [41_S7_S8_EVIDENCE](41_S7_S8_EVIDENCE/05_browser_regression/summary.md)，说明见 [S7 与 S8 执行报告](40_IDP_Brant_S7_S8_Execution_Report_V0.1.html) 第 13 章 |

`UI-01`—`UI-09` 的验收是上面那次浏览器回归；它只在本机跑，所以这一项是 `DONE_LOCAL`，不是 `DONE_CI`。

**单据编号（`S7-10`—`S7-12`，2026-12-02 新增）。**

| 工作 | 状态 | 依据 |
|---|---|---|
| `S7-10` 号码改由平台库形成（POL 持有计数与发号记录） | `DONE_CI` | 拉取请求 [#28](https://github.com/idp-xyz/idp-brantgo/pull/28)（头提交 `a1f4c35`，32 项检查全部成功），2026-12-02T10:52:18Z 合并，合并提交 `d5d9eec`；`main` 上的推送运行 [46865538217](https://github.com/idp-xyz/idp-brantgo/actions/runs/46865538217) 结论成功，16 项作业全部成功。合并前经一个独立代理只读评审（不是人的评审）。V1.19 归档时它在本机分支上，写的是 `DONE_LOCAL`。跨这次合并升级要停服务应用迁移 `pol/000010`（设计文件第 03 章的升级须知）。证据见 [21_S7_NUMBERING_READS_EVIDENCE](21_S7_NUMBERING_READS_EVIDENCE/README.md) 与 [20_S7_NUMBERING_EVIDENCE](20_S7_NUMBERING_EVIDENCE/README.md) |
| `S7-11` 编号规则由用户在界面里维护：配置后端与工作台“单据编号”页面 | `DONE_LOCAL` | **后端在 `main`**：本机分支 `s7/11-numbering-config` 的提交 `c5198f8`（基于 `d5d9eec`，两轮，第二轮在页面第一次实际使用之后）随拉取请求 [#29](https://github.com/idp-xyz/idp-brantgo/pull/29)（头提交 `0bb8b0c`，32 项检查全部成功）于 2026-12-02T13:16:24Z 合并，合并提交 `fecde75`；`main` 上的推送运行 [46889731588](https://github.com/idp-xyz/idp-brantgo/actions/runs/46889731588) 结论成功，16 项作业全部成功。内容：单据类型目录（含每个在效序列现在的规则与下一个号）、规则预览（含发布会不会被拒）、计数与已发号码的读取、配置的经过、标准方案（由目录读取给出草稿，没有新命令）、五个岗位的 `number.issue`、`config.lookup` 给出单据类型。合并前的本机门禁（代码单元在 `c5198f8` 上：`make check` 0、集成 912 个 bootstrap 测试与 222 个包退出 0、脚本化评测 85／85）见 [21_S7_NUMBERING_READS_EVIDENCE](21_S7_NUMBERING_READS_EVIDENCE/README.md)，#29 的运行见 [22_S7_SALES_NUMBERS_EVIDENCE](22_S7_SALES_NUMBERS_EVIDENCE/03_github_actions.md)。V1.20 归档时它在本机分支上。**页面**在前端仓库，由只在本机跑的浏览器回归里“单据编号”一部分验收，所以这一项是 `DONE_LOCAL`，不是 `DONE_CI`。 |
| `S7-12` 其余 21 类单据接入正式编号（四批） | `DONE_CI` | 四批（#30—#33）与 MFG、STK、CLM 的读取（#34）都在 `main`，26 种单据都有命令取号，验收里“列表与详情读取显示正式编号”对全部 26 种成立；五次合并在 `main` 上的推送运行都成功：[47039801178](https://github.com/idp-xyz/idp-brantgo/actions/runs/47039801178)（#30）、[48251467305](https://github.com/idp-xyz/idp-brantgo/actions/runs/48251467305)（#31）、[48298253742](https://github.com/idp-xyz/idp-brantgo/actions/runs/48298253742)（#32）、[48460184507](https://github.com/idp-xyz/idp-brantgo/actions/runs/48460184507)（#33）、[48488684792](https://github.com/idp-xyz/idp-brantgo/actions/runs/48488684792)（#34）。**第 1 批（销售链）在 `main`**：本机分支 `s7/12a-sales-numbers` 的提交 `197324f` 随拉取请求 [#30](https://github.com/idp-xyz/idp-brantgo/pull/30)（头提交 `9ee12b8`，32 项检查全部成功）于 2026-12-03T05:03:40Z 合并，合并提交 `17ec313`，`main` 上的推送运行 [47039801178](https://github.com/idp-xyz/idp-brantgo/actions/runs/47039801178) 结论成功：客户询价在确认范围时、销售订单在生效或生成销售合同时（哪个先）、合同变更在应用时取正式编号；负责人 2026-12-02 决定“用哪条编号规则是确定的，不能回退”（设计文件 5.5，`ADR-BR-NUM-006`）。合并前的门禁见 [22_S7_SALES_NUMBERS_EVIDENCE](22_S7_SALES_NUMBERS_EVIDENCE/README.md)。**第 2 批（采购与生产）在 `main`**：本机分支 `s7/12b-purchase-numbers` 的提交 `a01629d`（十三个提交）随拉取请求 [#31](https://github.com/idp-xyz/idp-brantgo/pull/31)（头提交 `f1e0e07`，32 项检查全部成功）于 2026-12-09T07:22:32Z 合并，合并提交 `d3ab79f`，推送运行 [48251467305](https://github.com/idp-xyz/idp-brantgo/actions/runs/48251467305) 结论成功：供应商询价在保存或登记发出一份还没有编号的询价时、采购订单变更在应用时、供应商交货单在交付第一次核实时、委外加工单在下达时取正式编号；Context Map 新增 R90 POL → MFG。取号前的准备只判断本上下文，上游守卫只在事务里（设计文件 3.8），第 1 批的订单生效与合同变更应用也照此修改；执行人缺 `number.issue` 时在单据的成员上回答、理由写明它，第 1 批的命令也一样。经一个独立代理只读评审（不是人的评审），六个问题在一轮修改里都已处理，又按主导者的决定做了第二轮。代码单元在 `c1b38ea` 上的门禁：`make check` 0（主导者另跑一次，0）；集成 973 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85。最后一个提交 `a01629d` 让目录的 `numbered_by` 为 `supplier_rfq` 也列出 `supplier_rfq.record_issued`，它的门禁是定向的：`make check` 0，目录与供应商询价的 19 个集成测试通过；主导者在合并后的树上 `make check` 0；合并前的门禁见 [23_S7_PURCHASE_NUMBERS_EVIDENCE](23_S7_PURCHASE_NUMBERS_EVIDENCE/README.md)。跨这次合并升级的须知见设计文件 6.5（四种单据的规则、执行人的 `number.issue`、停服务应用 `sup/000004`、`pur/000008`、`mfg/000002`、再执行一次授权文件）。**第 3 批（质检、出运、报关、库存、索赔）在 `main`**：本机分支 `s7/12c-fulfilment-numbers` 的提交 `27fc6b6`（十个提交）随拉取请求 [#32](https://github.com/idp-xyz/idp-brantgo/pull/32)（头提交 `91ebc90`，32 项检查全部成功）于 2026-12-09T12:06:52Z 合并，合并提交 `d0be7dd`，推送运行 [48298253742](https://github.com/idp-xyz/idp-brantgo/actions/runs/48298253742) 结论成功：验货报告在记录检验时、出运单在第一次编制时、报关资料在确认报关案时（与海关的报关单号并列）、入库单、出库单、库存调整单在收、发、调整时、索赔在立案时取正式编号；出运确认与物料交接写的库存流水不取号；Context Map 新增 R91—R93（POL → QLT、STK、CLM）。负责人 2026-12-09 决定 MFG、STK、CLM 的 HTTP 读取在 `S7-12` 之后一起做（`ADR-BR-NUM-007`，当时未开始，现在已建成于本机分支，见本格末尾），在那之前这些号工作台看不到。经一个独立代理只读评审（不是人的评审），没有高或中等严重度的代码缺陷，对运维须知、前端契约与测试的意见在一轮修改里都已处理。代码单元在 `1373ea6` 上的门禁：`make check` 0（主导者另跑一次，0）；集成 1009 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85。档案 V1.23 的第一稿随拉取请求 #32 推送后，GitHub 上第 6 片（普通与竞态）失败：一个测试的辅助函数把 CI 的 100 个 PostgreSQL 连接用尽（本机容器有 300 个）；CI 修正 `27fc6b6` 让每个测试只开一个迁移角色连接池，在 100 个连接的容器上第 6 片普通与竞态各 183／183、完整集成 1009 个与 222 个包通过，`make check` 0（主导者在合并后的树上另跑一次，0）。合并前的门禁见 [24_S7_FULFILMENT_NUMBERS_EVIDENCE](24_S7_FULFILMENT_NUMBERS_EVIDENCE/README.md)；跨这次合并升级的须知见设计文件 6.6（七种单据的规则、重新分配岗位、停服务应用五个迁移、再执行一次授权文件、等第一次尝试结束再重发）。**第 4 批（结算）在 `main`**：本机分支 `s7/12d-settlement-numbers` 的尖端 `bbeba5e` 随拉取请求 [#33](https://github.com/idp-xyz/idp-brantgo/pull/33)（头提交 `8d07c4b`，32 项检查第一次运行即全部成功）于 2026-12-10T02:54:04Z 合并，合并提交 `9f5984a`，推送运行 [48460184507](https://github.com/idp-xyz/idp-brantgo/actions/runs/48460184507) 结论成功：客户对账单与供应商对账单在 `settlement.confirm` 时（类型由对账单的种类定）、收款单与付款单在 `fund.record` 时（类型由钱的方向定，六种资金记录都编号，结汇取收款单号——主导者在评审轮定）、贷项通知、费用单与应付调整在确认时取正式编号；期初余额与冲销不取号；Context Map R33 加 `NumberIssue v1`。范围之外修正了 QLT 对并发重复记录的回答（`f4a90fc`），关闭 V1.23 的那一未决项。经一个独立代理只读评审（不是人的评审），一个中等缺陷（为已结清的补救退款取了付款单号）与其余意见在一轮修改里都已处理。代码单元在 `bbeba5e` 上、一个与 CI 一样 100 个连接的容器上的门禁：`make check` 0（主导者另跑一次，0）；集成 1028 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85。合并前的门禁见 [25_S7_SETTLEMENT_NUMBERS_EVIDENCE](25_S7_SETTLEMENT_NUMBERS_EVIDENCE/README.md)。**跨这次合并的升级须知：发布之前每家公司要为 `sales_statement`、`purchase_statement`、`credit_note`、`fund_receipt`、`fund_payment`、`charge`、`payable_adjustment` 发布编号规则；发布之前用这一版的二进制把持有岗位模板的操作者全部重新分配一次（资金与信用经理自 2026-12-02 才持有 `number.issue`），直接授予命令的人加上 `number.issue`；应用 `stl/000012` 时停服务，之后退回旧二进制只能恢复数据库；之后再执行一次 `10_app_grants.sql`；命令等第一次尝试结束后再重发**（设计文件 6.7）。**MFG、STK、CLM 的 HTTP 读取（`ADR-BR-NUM-007`）在 `main`**：本机分支 `s7/12e-reads` 的提交 `1f770a4`（基于 `main` `9f5984a`，十一个提交）随拉取请求 [#34](https://github.com/idp-xyz/idp-brantgo/pull/34)（头提交 `bca670b`，32 项检查第一次运行即全部成功）于 2026-12-10T06:36:08Z 合并，合并提交 `1dfac74`，推送运行 [48488684792](https://github.com/idp-xyz/idp-brantgo/actions/runs/48488684792) 结论成功；负责人 2026-12-09 的决定（“同意改成100，然后做三个模块的读取接口”）：八条读取（读取目录共 165 条），委外加工单、库存单据与索赔的号从此在工作台看得见，已发号码的业务引用能打开单据；库存流水按它自己的所有人可见（负责人 2026-12-10 的决定，`ADR-BR-NUM-008`）；三个只建索引的迁移；本机测试容器默认用 CI 的 100 个连接（`scripts/dev-postgres.sh`；`BRANT_PG_MAX_CONNECTIONS` 可以覆盖）。经一个独立代理只读评审（不是人的评审），意见在一轮修改里都已处理。代码单元在 `1f770a4` 上、100 个连接的容器上的门禁：`make check` 0（主导者另跑一次，0）；集成 1032 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85。`S7-11` 的页面在前端仓库，已经建成并在使用，不是本档案的证据。合并前的证据见 [26_S7_DOCUMENT_READS_EVIDENCE](26_S7_DOCUMENT_READS_EVIDENCE/README.md)，#34 的运行见 [27_AI_RUNNER_STOP_EVIDENCE](27_AI_RUNNER_STOP_EVIDENCE/03_github_actions.md) |

`S7-09` 是 `PARTIAL`：中继一半做完，本机 2 个 worker 在 16＋16 负载下 P95 从 9.456 秒降到 0.845 秒（拉取请求 [#62](https://github.com/idp-xyz/idp-brantgo/pull/62)，没有生产主机的数据）；真实模型一半做完：2026-12-23 在 `gpt-5.5` 上 12 个适用族都是 5/5（[#66](https://github.com/idp-xyz/idp-brantgo/pull/66)、[#77](https://github.com/idp-xyz/idp-brantgo/pull/77)，合成数据）。所以只缺独立的 Linux 与 NVMe 主机。 `S7-09` 的验收原来写的是“11 个适用族”，那 11 个里有 `ct14`。`ct14` 不调用模型，自 V1.16 起在真实模型套件上是 NOT APPLICABLE（勘误见 [S4 执行报告第 14 章](10_IDP_Brant_S4_Execution_Report_V0.1.html#s14)）；现在 17 族里适用于真实模型的是 12 个（原 14 族里的 10 个，加 `apparel` 与 `apparel_sample`）。V1.15 在这里写的“13 个”把 `ct14` 算在内。负责人 2026-12-01 决定把这句验收改为“全部 12 个适用族达标”，WBS 已按此更新。

## 09C S8 复杂外贸专项与规模化商业发布 {#s9c}

S8 覆盖面向中大型及集团型出口企业的专项能力（信用证／中信保／锁汇、香港离岸＋境内双主体关联交易）、真实企业 OIDC 与外部政务／银行渠道联调，以及首批真实服装外贸客户试点与 G0—G5 真人评审签核。

{{wbs_tasks phase=S8}}

### S8 的实际状态（2026-12-24，档案 V1.46）

| 工作 | 状态 | 拉取请求与合并提交 | `main` 上成功的推送运行 | 没有验证的 |
|---|---|---|---|---|
| `S8-01` 信用证与托收 | `DONE_CI` | #60，合并提交 `e6cd5ed` | [51193477458](https://github.com/idp-xyz/idp-brantgo/actions/runs/51193477458) | 银行、SWIFT 报文与 UCP 600、URC 522 的专业人员都没有确认过这些规则 |
| `S8-01` 出口信用保险与远期结汇 | `DONE_CI` | #58，合并提交 `f655a03` | [51188184650](https://github.com/idp-xyz/idp-brantgo/actions/runs/51188184650) | 保险公司、保单条款与银行没有确认；报损与索赔没有做 |
| `S8-02` 集团两家公司之间的交易 | `DONE_CI` | #61，合并提交 `f7411a4` | [51200435513](https://github.com/idp-xyz/idp-brantgo/actions/runs/51200435513) | 转让定价、合并口径与境外税务没有经税务顾问或审计师确认 |
| `S8-03` 登录、银行流水 | `PARTIAL` | [#64](https://github.com/idp-xyz/idp-brantgo/pull/64)、[#65](https://github.com/idp-xyz/idp-brantgo/pull/65)，合并提交 `0577310`、`a7e80ee` | [51239779047](https://github.com/idp-xyz/idp-brantgo/actions/runs/51239779047)、[51258162974](https://github.com/idp-xyz/idp-brantgo/actions/runs/51258162974) | 登录只接过本机的 Keycloak；没有真实银行的文件；金税、单一窗口、外汇申报没有接口可接 |
| `S8-04` 发布包、整套恢复演练、租户退场、旧订单带入、签核包 | `PARTIAL` | [#65](https://github.com/idp-xyz/idp-brantgo/pull/65)、[#66](https://github.com/idp-xyz/idp-brantgo/pull/66)、[#67](https://github.com/idp-xyz/idp-brantgo/pull/67)，合并提交 `a7e80ee`、`2b50338`、`1a49e26` | [51258162974](https://github.com/idp-xyz/idp-brantgo/actions/runs/51258162974)、51297861120、51337855381 | 没有真实客户，没有第二个机房，没有值班与签过的 SLA；G0—G5 无人签字（[签核包](42_IDP_Brant_Gate_Signoff_Pack_V0.1.html)） |

### 对照 SAP 与富通天下六大差距的 WBS 全覆盖矩阵

| 识别出的核心差距 | 对应 WBS 工作项 | 所在阶段 | 当前状态 |
|---|---|---|---|
| 1. 前端工作台（UI-01—UI-09）、双语单证套打与 Excel 批量交互 | `S7-06` | S7 | `DONE_LOCAL`（后端在 `main`；页面在另一仓库建成，浏览器回归在本机通过） |
| 2. 邮件协同（替代永久退出的 BIP）＋ 外部财务总账凭证导出（金蝶／用友） | `S7-07`、`S7-08` | S7 | 都是 `DONE_CI`（#56、#54）；没有接过真实邮件服务商，没有导进过真实的金蝶或用友 |
| 3. 四项高频外贸实战场景（短溢装容差、多单拼柜分摊、L/C 与中信保、香港离岸双主体） | `S7-03`、`S7-05`、`S8-01`、`S8-02` | S7 / S8 | 四项都是 `DONE_CI`（#23、#55、#58 与 #60、#61）；规则没有经银行、保险公司与税务专业人员确认 |
| 4. 服装行业插件完整实现（底座、样衣、分码 CostBOM、MCQ 版费、质检配比、装柜、AI 契约） | `S7-01`、`S7-02`、`S7-03`、`S7-04` | S7 | `S7-01`—`S7-04` 均为 `DONE_CI`（#17、#18、#23）；设计文件第 11 章列的 13 项里 8 项后来补上（#65、#79），其余写在那里；真实模型上两个服装族各 5/5（合成数据） |
| 5. 已暴露工程硬伤（独立主机中继 P95 ≤ 5 s ＋ 生产级大模型 Q01 全量适用族达标） | `S5R-11`、`S4-07` → `S7-09` 收口 | S4 / S5R / S7 | `PARTIAL`：中继在本机达标（P95 0.845 秒），没有独立主机；真实模型上 12 个适用族都是 5/5，`S4-07` 结案 |
| 6. 企业 OIDC、真实单一窗口／金税／银行联调、真实客户样本撞击与 G0—G5 签核 | `S5-06`、`S4-08`、`S6-06` → `S8-03`、`S8-04` 收口 | S4 / S5 / S6 / S8 | `PARTIAL`：标准登录在 Keycloak 上通过，银行流水按文件导入，安装、恢复、退场各演练过，签核包备好；没有真实客户、机构接口和签核 |

## 10 角色与节奏 {#s10}

产品基线要求至少覆盖产品与行业、领域与后端、交互与前端、AI 与集成、测试与交付五类角色，可以由同一人兼任，但工作量、可用时间与缺口必须登记后再估算工期。

| 角色 | 主要责任 | 关键签核 |
|---|---|---|
| 产品与行业 | 范围、客户证据、服装与外贸行业规则 | G0、G3 |
| 首席架构师 | 上下文边界、插件扩展点、ADR、白名单、一致性策略 | ADR-BR-001—017、ADR-BR-EXT |
| 领域与后端 | 聚合、命令、迁移、插件实现、测试移植 | 各上下文 Domain Owner |
| 交互与前端 | Web 工作台、套打与 Excel 交互（UI-01—UI-09，`S7-06`） | 页面与端到端验收 |
| AI 与集成 | TSK、internal/ai、EER／标准邮件 ACL、总账导出、政务渠道、评测（BIP 已永久退出） | BC-AT26—28、S7-07/08/09、S8-03 |
| 测试与交付 | 映射表维护、PG16 与 CI 证据、独立主机压测、真实客户试点 | G1、G2、G4、G5 |

每个切片的节奏：更新 UL 与战术模型 → 实现命令与聚合 → 移植映射用例 → PG16 集成与并发测试 → 回写档案证据 → 切片评审。

## 11 质量门槛与证据 {#s11}

| 层 | 门槛 | 证据 |
|---|---|---|
| 静态 | gofmt、go vet（带与不带 integration 标签）、golangci-lint、dependency-check | CI 日志 |
| 领域 | go test ./...；每个不变量至少一条拒绝用例 | Go 测试报告 |
| 并发 | go test -race；CAS、幂等、名额与撤销竞争 | Race 与 PG16 竞争测试 |
| 数据库 | 真实 PostgreSQL 16 迁移、RLS、角色、约束与 Outbox 原子性 | PG16 集成报告 |
| 契约 | contract-check；负向载荷；事件重放 | 契约测试报告 |
| 等价性 | 映射表对应行全部有结论 | 等价性报告 |

本机门禁与 CI 用同样的连接上限：`scripts/dev-postgres.sh` 新建的 PostgreSQL 16 容器默认 `max_connections` 100，与 GitHub 的服务容器相同（负责人 2026-12-09；`BRANT_PG_MAX_CONNECTIONS` 可以覆盖，已有的容器保留自己的设置）。本机 `make integration SHARDS=4` 让四片与其余的包共用这一台服务器，CI 每片一台，所以本机不比 CI 宽。此前本机容器是 300 个连接，两次让 CI 的失败在本机通过（S4 执行报告 `S4-D36`；拉取请求 #32）。

## 12 排期与资源声明 {#s12}

> [!warn] 本计划不含排期
> 本计划只规定顺序、依赖与退出条件，不给出日期、工时或人数。Cargo 主档案同样没有自动认可原排期。排期须在取得 G0 客户证据、完成 M0 实测与 G1 技术准入、登记实际人员与可用时间之后评估，并作为本计划的新版本发布。

---
output: 05_TACTICAL_DDD/01_IDP_Brant_DDD_Domain_Design_Master_V0.1.html
title: IDP Brant 战术 DDD 主文件 V0.1
short: 战术 DDD / Domain Design Master V0.1
kicker: IDP BRANT / 05 TACTICAL DDD / DOMAIN DESIGN MASTER
doc_title: 战术 DDD 主文件 V0.1
doc_desc: 候选聚合 · 状态机 · 锁序与一致性 · 不变量登记 · 编排 · 事件信封 · 参考验收
meta: 版本=V0.1; 日期=2026-11-06; 状态=候选 · 源自 Python V0.50 已验证规则; 门禁=G0 / G1 NO-GO
stage: 05 · 战术 DDD
eyebrow: TACTICAL DDD
search: 搜索聚合、命令、状态或不变量
foot: Tactical DDD V0.1 · 2026-11-06 · 主档案 V1.0
---
<span class="scope-badge">TACTICAL DESIGN CANDIDATE / GO NOT IMPLEMENTED</span>

<h2>先确定必须在一个事务内成立的不变量，再命名聚合根</h2>

<p class="lede">本稿给出 {{=contexts}} 个上下文的 {{=aggregates}} 个候选聚合、{{=stateMachines}} 个状态机与 {{=invariantRegister}} 条不变量。其中 PTY、CAT、POL、EVD、INQ、SUP、CST、TRD、PUR、TSK 十个上下文完整深化，因为 Python V0.50 已经实现并测试了它们的大部分规则；其余八个上下文给出轮廓，待 B0、R1 前详细设计。</p>

::: cover
- 机器可读源 | 02_IDP_Brant_Tactical_DDD_Candidate_V0.1.json；状态转换矩阵、不变量登记与参考验收 CSV 由构建器生成。
- 行为基准 | 每个完整深化的聚合都标出 Python 来源模块与测试；Go 实现以这些测试的等价用例为验收。
- 未决 | 跨上下文资格重查（ADR-BR-004）与 PostgreSQL 锁序（ADR-BR-011）会改变部分守卫的实现方式，不改变规则本身。
:::

## 01 战术建模原则 {#s1}

{{td_kpis}}

{{td_principles}}

聚合审查五问（沿用 Cargo 方法论）：是否有明确的根 ID、生命周期与业务所有者；所有不变量能否在一个本地事务中保证；能否通过命令拒绝非法状态与版本冲突；对跨上下文对象是否只保存不可变引用或快照；拆分后能否用事件与幂等消费者维持业务闭环。

## 02 上下文与聚合总览 {#s2}

{{td_context_overview}}

## 03 TRD：报价根、客户确认与外销订单 {#s3}

TRD 是 Brant 最复杂的上下文。它把四个聚合放在同一上下文里，是因为它们共享报价根冲突键 root_quote_id、统一锁序与同事务资格重查。QuoteRoot 聚合较大，但它的规模来自真实不变量：单一 active、批准绑定、转换名额锁定与对象控制都以根为单位成立。

{{td_aggregates context=TRD}}

> [!decision] 同上下文两聚合事务例外（ADR-BR-002）
> order.prepare 在同一事务内占用报价根的 full_v1 名额并创建 SalesOrder 草稿，违反“一个事务只修改一个聚合实例”的默认规则。业务核心设计明确要求名额与草稿同事务保留；备选方案是订单表上的唯一约束 (company, root_quote_id, slot) 加报价根行锁，quote.replace 与 quote.cancel 在同一锁下查询名额是否被占用。两种实现须在 PG16 上通过 BC-AT15、BC-AT17 与 SC-03 后择一。

## 04 TRD 状态机 {#s4}

### 4.1 报价修订效力

修订效力与商业内容分开保存：商业内容冻结后不可变，效力只能由注册命令改变。pending_approval 只表示修订处于生效前状态，不能推断存在可用批准；审核请求与批准效力另有各自的状态机。

{{td_state_machine id=SM-TRD-REVISION fig="FIG 01"}}

### 4.2 外销订单

{{td_state_machine id=SM-TRD-ORDER fig="FIG 02"}}

### 4.3 对象控制绑定

{{td_state_machine id=SM-TRD-CONTROL fig="FIG 03"}}

## 05 SUP 与 CST：供应条件与核价 {#s5}

SUP 拥有供应条件的已核实修订；CST 拥有场景、评估与冻结快照。两者分开，是因为采购草稿（PUR）同样直接绑定供应报价与采购条件，而不经过核价（ADR-BR-006）。

{{td_aggregates context=SUP}}

{{td_aggregates context=CST}}

{{td_state_machine id=SM-SUP-OFFER fig="FIG 04"}}

## 06 PTY、CAT、POL、EVD、INQ：主数据、政策、证据与询价 {#s6}

{{td_aggregates context=PTY}}

{{td_aggregates context=CAT}}

{{td_aggregates context=POL}}

{{td_aggregates context=EVD}}

{{td_aggregates context=INQ}}

{{td_state_machine id=SM-INQ-RFQ fig="FIG 05"}}

## 07 PUR 与 TSK：采购草稿与业务任务 {#s7}

{{td_aggregates context=PUR}}

{{td_aggregates context=TSK}}

{{td_state_machine id=SM-TSK-TASK fig="FIG 06"}}

## 08 轮廓上下文 {#s8}

以下上下文在 Python V0.50 中没有实现，本稿只给出候选聚合轮廓，用于确认边界与依赖；详细状态机与不变量在对应阶段（S5、S6）前完成。

{{td_aggregates context=QLT}}

{{td_aggregates context=FUL}}

{{td_aggregates context=STL}}

{{td_aggregates context=CNX}}

{{td_aggregates context=MFG}}

{{td_aggregates context=STK}}

{{td_aggregates context=CLM}}

{{td_aggregates context=CRM}}

### S7 服装插件补录（2026-12-01，按代码）

服装行业插件落地后，本模型按已实现的代码补录，补录项的状态写作 IMPLEMENTED（代码自拉取请求 #23 起在 main 并经远程 CI；未经模拟评审与真人签核），与其余 ACCEPTED 项分开：

- 两个原为“轮廓聚合，待详细设计”的聚合现已存在：`CAT-AGG-Item`（款式与款色码矩阵）与 `CAT-AGG-SampleApproval`（样衣批准与 SampleGuard v1），见第 06 章 CAT 的聚合表。
- 新增聚合 `CST-AGG-CostBOM`（版本化成本 BOM、分码单耗、起染量与版费附加、替代申请、CostBOMGuard v1），见第 05 章。
- 新增 12 条不变量（第 11 章）：`CAT-INV-003`、`CAT-INV-004`、`INQ-INV-003`、`CST-INV-008`、`CST-INV-009`、`TRD-INV-025`、`TRD-INV-026`、`QLT-INV-003`、`FUL-INV-006`、`FUL-INV-007`、`STL-INV-015`、`TSK-INV-005`。每条的正向、负向与并发栏写的是已有测试覆盖的情形；没有测试的并发情形在栏内写明。
- 插件激活状态（brant_ext）属于平台扩展底座，不是限界上下文，没有聚合条目；它的规则写在服装插件设计文件第 07 章。
- 锁序补一条（第 10 章）：平台插件守卫排在授权行之后、业务上下文守卫之前；TRD 先调 SampleGuard v1 再调 SkuGuard v1。

设计与实现的逐项差异不在本文件重复，见 [服装行业插件设计文件](07_IDP_Brant_Apparel_Industry_Plugin_Detailed_Design_V0.1.html)。

单据编号（`POL-AGG-DocumentNumberSequence`、`POL-INV-005`）自 2026-12-02 起另有设计文件：号码由平台库 idp-platform-go 的 numbering 形成，POL 持有计数与发号记录，规则由用户在界面里维护；机制已随拉取请求 #28 在 `main`；编号页面需要的读取（类型目录、规则预览、计数、已发号码）与配置的经过随拉取请求 #29 在 `main`；`S7-12` 第 1 批——客户询价、销售订单（销售合同）、合同变更在各自命令上取号，一种单据类型在一家公司里只有一条在用的规则（`POL-INV-008`，负责人决定 2026-12-02“用哪条编号规则是确定的，不能回退”）——随拉取请求 #30 在 `main`，见 `INQ-AGG-CustomerRfq` 与 `TRD-AGG-SalesOrder` 的备注；`S7-12` 第 2 批——供应商询价、采购订单变更、供应商交货单、委外加工单在各自命令上取号，取号前的准备只判断本上下文、上游守卫只在事务里，取号的人要有 `number.issue`——随拉取请求 #31 在 `main`，见 `SUP-AGG-SupplierRfq`、`PUR-AGG-PurchaseCommitment`、`PUR-AGG-SupplierDelivery`、`MFG-AGG-SubcontractOrder` 的备注；`S7-12` 第 3 批——验货报告、出运单、报关资料、入库单、出库单、库存调整单、索赔在各自命令上取号，副作用写下的库存流水不取号——随拉取请求 #32 在 `main`，见 `QLT-AGG-Inspection`、`FUL-AGG-Shipment`、`CNX-AGG-DeclarationCase`、`STK-AGG-StockLedger`、`CLM-AGG-ClaimCase` 的备注；MFG、STK、CLM 的 HTTP 读取负责人 2026-12-09 决定以后一起做，未开始；`S7-12` 第 4 批——客户与供应商对账单、贷项通知、收款单、付款单、费用单、应付调整在各自命令上取号，单据决定类型，期初余额与冲销不取号——随拉取请求 #33 在 `main`，见 `STL-AGG-SettlementStatement`、`STL-AGG-FundRecord`、`STL-AGG-Charge` 的备注；26 种单据都有命令取号，都在 `main`。MFG、STK、CLM 的 HTTP 读取（`ADR-BR-NUM-007`）已建成于本机分支 `s7/12e-reads`（`1f770a4`，写入时不在 `main`），库存流水按它自己的所有人可见（`ADR-BR-NUM-008`，负责人 2026-12-10），见 `MFG-AGG-SubcontractOrder`、`STK-AGG-StockLedger`、`CLM-AGG-ClaimCase` 的备注。见 [单据编号设计 V0.1](08_IDP_Brant_Document_Numbering_Design_V0.1.html)。

## 09 其余状态机 {#s9}

{{td_state_tables skip=SM-TRD-REVISION,SM-TRD-ORDER,SM-TRD-CONTROL,SM-SUP-OFFER,SM-INQ-RFQ,SM-TSK-TASK}}

## 10 事务、锁序与一致性 {#s10}

强一致只在聚合内成立：命令 → 校验预期版本 → 守卫 → 变更 → 持久化 → Outbox，全部在一个数据库事务里提交。聚合之间与上下文之间采用最终一致：事件 → Inbox 去重 → 防腐层 → 命令 → 状态。

统一锁序（ADR-BR-011）：先锁本上下文的聚合根，再锁同根下级行，最后以 FOR SHARE 调用上游守卫；撤权、纠错、替代、订单准备、生效、变更与接管使用相同锁序与条件更新；持锁期间禁止模型与网络等待。上游从不锁下游行，守卫锁边必须无环（03 阶段关系表“守卫锁”列，构建器校验）；导入白名单中的双向关系至多一个方向使用守卫锁。

{{td_lock_order}}

| 机制 | Python V0.50 | Go 候选 |
|---|---|---|
| 写串行化 | SQLite BEGIN IMMEDIATE：全库写锁，所有守卫天然串行 | PostgreSQL 16 READ COMMITTED：按锁序显式 SELECT … FOR UPDATE／FOR NO KEY UPDATE（ADR-BR-011） |
| 跨模块资格重查 | 同一连接、同一事务内调用 costing_snapshot_in_transaction | 取决于 ADR-BR-004：资格守卫读取或事务外预取＋风险暂停 |
| 幂等 | (scope, command, idempotency_key) 唯一＋request_hash | 同左；按上下文 schema 保存命令回执 |
| 提交证据 | 与业务写入同事务追加 | 同左；server_commit_at 为持锁事务末尾的裁决时点 |
| 事件 | 本地 outbox 表 | idp-bento-go Outbox；brant-worker 中继 |

## 11 不变量登记 {#s11}

每条不变量至少要有一个能失败的负向用例；“Python 证据”列指向已实现该规则的测试文件，Go 实现须建立等价用例（08 阶段映射）。

{{td_invariants context=all}}

## 12 跨上下文编排 {#s12}

编排归属拥有决策的上下文；Q01 由 TSK 的业务任务承载，但每一步的业务决策仍在 INQ、CST、TRD 中，TSK 只记录步骤、等待与核验。

{{td_orchestrations}}

## 13 集成事件信封 {#s13}

对外发布的集成事件使用统一信封；eventType 带主版本后缀。载荷含标识与版本，以及各聚合 eventPayloads 登记的业务值（数量、金额、期限、结论），不含法定标识、个人数据与文件内容（S5R-D43，取代“载荷只含标识与版本”）。机器可读 Schema 见 06 阶段 04_Integration_Event_Envelope_V0.1.schema.json。

{{td_envelope}}

## 14 参考验收用例 {#s14}

BC-AT01—BC-AT28 沿用业务核心设计的编号；SC-03、SC-04 来自 Context Map；T02、T03、A46 用例来自对应规格与报告。状态 SPEC 表示待在 Go 中执行，不是已通过。

{{td_tests}}

## 15 签核矩阵 {#s15}

{{td_approval_matrix}}

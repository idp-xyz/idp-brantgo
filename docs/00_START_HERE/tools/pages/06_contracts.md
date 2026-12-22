---
output: 06_ENGINEERING_CONTRACTS/01_IDP_Brant_Engineering_Contracts_Go_V0.1.html
title: IDP Brant 工程契约 · Go V0.1
short: 工程契约 / Go V0.1
kicker: IDP BRANT / 06 ENGINEERING CONTRACTS
doc_title: 工程契约 · Go V0.1
doc_desc: 契约事实源 · 命令与响应约定 · 命令、事件与错误码目录 · PG16 数据所有权 · Go 进程内契约
meta: 版本=V0.1 Candidate; 日期=2026-11-06; 状态=候选 · 无可调用 Go 接口; 门禁=G0 / G1 NO-GO
stage: 06 · 工程契约
eyebrow: ENGINEERING CONTRACTS
search: 搜索命令、事件、错误码或 schema
foot: Engineering Contracts V0.1 · 2026-11-06 · 主档案 V1.0
---
<span class="scope-badge">CONTRACT CANDIDATE / NOT A PUBLISHED API</span>

<h2>每份契约只有一个事实源，并由 CI 检查兼容性</h2>

<p class="lede">本稿把战术模型转为工程契约候选：{{=commands}} 个写命令、{{=events}} 种集成事件、{{=errorCodes}} 个错误码、{{=contexts}} 个 PostgreSQL schema 的归属，以及 Go 进程内契约的组织方式。Python V0.50 的候选 JSON Schema 与参考 SQL 原件逐字节收录，作为设计输入而非已发布契约。</p>

::: cover
- 进程内契约 | 上下文之间以各自 api/ 包的 Go 类型为准；api 是只依赖标准库与 kernel 的叶子包。
- 进程外契约 | HTTP、事件与跨产品接口以 contracts/ 中的 OpenAPI 3.1、AsyncAPI、JSON Schema 为准。
- 目录 | 命令、事件、错误码与 schema 归属的 CSV 在 02_CONTRACT_CATALOG，由构建器从战术模型生成。
:::

::: notice 状态声明
本页的路由、类型与字段均为候选，不是可调用接口。Go 代码目前只有 M0 工程基线（kernel、foundation、迁移与中继），没有业务上下文与业务接口；发布任何写接口之前必须具备封闭 schema、角色映射、状态转换与确定错误测试。
:::

## 01 契约原则与事实源 {#s1}

| 编号 | 规则 | 级别 |
|---|---|---|
| C1 | 上下文之间的进程内契约以 api/ 的 Go 类型为准：命令、回执、查询、引用类型、事件名与载荷、错误类别 | 必须 |
| C2 | 进程外契约以 contracts/ 中的 OpenAPI、AsyncAPI、JSON Schema 为准；对应 Go 类型或由 tools/codegen 生成，或由 tools/contract-check 校验，二者择一并写入 ADR | 必须 |
| C3 | 事件类型名带主版本后缀，如 idp-brant.trd.quote_activated.v1；破坏性变更发布新主版本并并行一段时间 | 必须 |
| C4 | 事件来源统一为 idp-brant.<bc>；载荷含标识、版本与战术模型 eventPayloads 登记的业务值（数量、金额、期限、结论），不含法定标识、个人数据与文件内容（S5R-D43） | 必须 |
| C5 | 入站协议只依据 api 错误类别映射状态码，不依据内部错误原因 | 必须 |
| C6 | 行业标准与中国专业系统报文先经 foundation/interop 编解码，再由上下文 adapters/external 转为本上下文模型 | 必须 |
| C7 | 封闭结构：拒绝额外字段、重复 JSON 键、浮点数、科学计数法、NaN／Infinity 与无效 UTF-8；业务小数一律用字符串 | 必须 |
| C8 | 旧 q01-contracts 0.1.0 的 23 个定义与 Python 候选契约保持原义，新契约通过版本投影兼容，不放宽旧 schema | 必须 |

## 02 命令请求与响应约定 {#s2}

所有写命令采用统一请求形状；租户、公司与操作者由服务端从已验证令牌注入，请求体不得自报。新建对象 expected_version 为 0，更新严格 CAS；草稿保存是整稿替换，不是 PATCH。

```json
{
  "contract": "brant.quotation/0.1.0",
  "command": "quote.activate",
  "idempotency_key": "req-2026-11-06-0001",
  "args": {
    "quote_id": "quote.1",
    "business_revision": 1,
    "business_hash": "sha256:…",
    "expected_root_version": 6
  }
}
```

成功与错误是两个封闭分支，不以任意 result 字段容纳未知输出：

```json
{"ok": true, "action_id": "act-…", "object_id": "quote.1", "root_version": 7,
 "business_revision": 1, "state": "active", "replayed": false, "result_hash": "sha256:…"}
{"ok": false, "code": "APPROVAL_REVOKED", "category": "业务拒绝", "message": "…",
 "field_errors": [], "retryable": false, "correlation_id": "corr-…"}
```

准入顺序沿用 Python 实现：契约与结构 → 当前身份与范围 → 已成功幂等结果及当前读取授权 → 根 CAS 与状态 → 引用与业务完整性 → 金额与规则 → 动作审批与提交。授权前不读取隐藏依赖正文；无权或不存在按防泄露规则返回通用错误。

| 资源限制 | 值（沿用 Python T02／T03） |
|---|---|
| 原始请求 | 1 MiB |
| JSON 嵌套 | 64 层；100,000 个值 |
| 直接引用 | 1,000；展开节点 5,000；依赖深度 8 |
| 询价／报价行 | 200；销售收费 100；付款阶段 20 |
| 主正式文档 | 1 MiB UTF-8 |
| 金额 | 每项及总额最多 24 位最小单位整数；整数部分最多 12 位 |

## 03 命令目录 {#s3}

{{ec_kpis}}

“执行身份”：05 阶段 humanOnlyCommands 清单中的命令为“仅人工”（唯一来源，构建器校验状态机与之一致）；其余由状态机转换的执行者推导（没有状态机的命令可在战术模型 commandActors 中写明，如 order_account.open 为人工或系统，S5R-D02），未出现在状态机中的命令为“人工或 AI（按动作权限）”；结汇是 fund.record 的 kind=fx_conversion，没有单独命令；“Python 对应”列给出 V0.50 中的命令或本地接口名，未实现的标为 Python 未实现。候选路由形如 POST /api/brant/v1/<bc>/commands/<command>，最终路由在 OpenAPI 发布时确定。

{{ec_commands}}

## 04 集成事件目录 {#s4}

事件表达已经提交的事实，不是对其他上下文的远程更新。“登记的载荷字段”取自战术模型各聚合的 eventPayloads（S5R-D43）：S5 的上下文按代码登记，新增事件的载荷为设计，其余上下文由 S4 E2 补登。投递语义为至少一次；消费方按事件 ID 去重，不宣称 exactly-once。信封的 partitionKey 为 aggregateType:aggregateId，同一聚合的事件按 aggregateVersion 顺序投递。预算耗尽的消息进入死信并告警，由授权运维按事件 ID 重放；撤销、否认与风险类事件不得静默放弃（ADR-BR-015）。

{{ec_events}}

## 05 错误码目录 {#s5}

错误码从 Python V0.50 源码中的常量提取并按类别整理。HTTP 状态只是传输分类：结构或业务校验失败 400／422，未认证 401，授权拒绝 403，作用域内不存在 404，并发、幂等与名额冲突 409，暂时不可用 503。业务处理以错误码为准。

{{ec_errors}}

## 06 PostgreSQL 16 数据所有权 {#s6}

| 编号 | 规则 | 级别 |
|---|---|---|
| DB1 | schema 命名为 brant_<bc>；流程状态用 brant_proc，外部代码表用 brant_ref，框架表在 bento | 必须（ADR-BR-REPO-07） |
| DB2 | 上下文只经自己的仓储写自己的 schema；禁止跨 schema 外键与跨上下文写 SQL | 必须 |
| DB3 | 跨上下文引用使用稳定 ID、版本化快照与本地投影；投影表属于消费方 schema | 必须 |
| DB4 | 应用角色 brant_app 没有 owner、superuser、BYPASSRLS 与 DDL 权限；迁移由 brant_migrator 执行 | 必须 |
| DB5 | 每个事务经租户事务器设置 app.tenant_id 与 app.company_id；业务表 ENABLE 并 FORCE ROW LEVEL SECURITY | 必须 |
| DB6 | 资格守卫读取若获批准（ADR-BR-004 方案 B），只能调用上游发布的版本化守卫函数，并在 03 阶段关系表标记守卫锁、在 dependency-check 与 migration-check 中登记；守卫锁边必须无环 | 模拟评审接受（ADR-BR-004） |
| DB7 | Bento 技术迁移由 idp-bento-go 发布；brant-migrate 先建 bento schema，再按批准顺序执行框架与 Brant 迁移并记录校验值 | 必须 |
| DB8 | 迁移文件一经执行不得修改；迁移 ID 取自文件名，校验值取自内容 | 必须 |
| DB9 | 封存行（商业修订、批准、正式文档、提交证据、采购草稿）由数据库触发器或权限禁止更新与删除，服务层同时守卫 | 必须 |

{{ec_schemas}}

## 07 查询与读取契约 {#s7}

查询同时区分持久状态、当前资格、检查时点与原因。历史可读与当前可用分开表达：历史报价可读不代表当前 quote_ready；订单 active 不代表后续资格仍满足。

| 查询 | 返回边界 | Python 来源 |
|---|---|---|
| quote_ready | 当前根、报价与批准时效、风险、正式文件完整性、成本与配置资格，带 as_of | T03 A8、A34 |
| 报价／审批／文档历史 | 封存内容与效力事件；读取时重查当前权限与传递依赖权限 | A9—A11 |
| Outbox 状态与提交证据 | 内部正式化事实与证据；不表示外部送达 | A12—A13 |
| 发送前准入与投递目标 | 正式文档、投递目标快照与渠道配置的检查结论 | A14—A16 |
| 客户回复与确认 | 回复分类、来源定位、核实摘要或 null | A45 |
| 订单审批 | 请求、裁决、撤销与经审核激活记录 | A42 |
| 动作对账 | committed、payload_conflict 或 not_committed；不重新执行 | A22、A23、A43 |

读取、重放与对账都必须重查当前调用方权限与对象范围；来源权限撤回后，查询、同键写重放与对账均不能返回成功事实。

读取目录（S5R-D43）：每个上下文与平台提供方的读取登记在 Context Map 的 queries 中，名称取 OpenAPI 候选的 operationId，权限为 <bc>.read，全部审计；POL 的 fx.convert、unit.convert、tax.preview 是进程内查询。构建器校验目录与 contracts/openapi 的 GET 路由一一对应（通用审计路由 /api/brant/v1/{bc}/audit 与 healthz 除外），并生成 02_CONTRACT_CATALOG/06_Query_Catalog_V0.1.csv。

2026-12-02 登记拉取请求 #25 的六条分页列表读取，目录共 152 条：`cst.costing_context.list`、`cst.cost_scenario.list`、`cst.cost_snapshot.list`、`cst.cost_bom.list`（`cst.read`）与 `cat.item.list`、`cat.sample_approval.list`（`cat.read`）。每个列表只列按 ID 读取不答 NOT_FOUND 的对象。

谁能读到成本：只有一条规则，即 `cost_snapshot.get` 与 `cost_evaluation.get` 的判定（看得见对象，并且仍能读到冻结评估所绑的每一项输入，否则 `PERMISSION_DENIED`）。按 ID 读取会拒绝的快照与评估，在三处只以 `restricted: true` 和标识出现，不带结果哈希、币种与合计：快照列表 `cst.cost_snapshot.list`、`cst.cost_scenario.get` 里的评估摘要 `evaluations[]`，以及代理的进程内读取 `cost_snapshot.list`（它不是 HTTP 路由，不在本目录）。销售可以看到成本与毛利（负责人决定 2026-12-01）：价格建议 `trd.quote.price_proposal` 与报价上的核价内容保持原样，能读到该询价、该报价的人照旧读到其中的成本与毛利。

`ext.plugins` 的权限 `ext.read` 自 2026-12-02 起由人持有的全部 15 个岗位模板持有（负责人决定；此前只有管理员），`ai_q01_agent` 不持有。

2026-12-02 登记单据编号页面的四条读取（`S7-11`；写入时在本机分支，随后随拉取请求 #29 进入 `main`；目录由 152 条变为 156 条）：`pol.document_type.list`、`pol.number_sequence.preview`、`pol.number_counter.list`、`pol.issued_number.list`，权限都是 `pol.read`。预览不发号。`pol.issued_number.list` 向持有 `pol.read` 的人显示全公司的业务引用，不按数据范围收窄：发号记录属于公司，这是 POL 一贯的立场。同一轮里 `pol.config.get` 增加了配置的经过（谁在何时保存、发布、退役、丢弃与当时写的理由）并有了 200 响应的 schema：发布、退役、丢弃配置时填写的理由，原先只有持 `pol.audit` 的人读得到；现在随配置一起向每一个持有 `pol.read` 的人显示。各读取的成员见 05 阶段《单据编号设计 V0.1》第 05 章。

同日登记 POL 的进程内读取 `pol.number.check`（`S7-12` 第 1 批；写入时在本机分支，随后随拉取请求 #30 进入 `main`），目录共 157 条：它是 `NumberIssue v1` 的检查 `CheckNumberIssue`，权限 `pol.read`，记入审计（命令名 `number.check`），不是 HTTP 路由；用 `number.issue` 判定所用的函数回答按单据类型取号会得到什么号或什么拒绝，不发号。TRD 的 `trd.order.check` 用它说明订单生效会不会因取号被拒，`OrderCheck` 增加 `reason`。同一批给已有读取加的：`GET /inq/rfqs/{id}` 与 `GET /inq/rfqs` 的 `number` 与过滤 `?number=`；`GET /trd/orders/{id}` 与 `GET /trd/orders` 的 `order_number`、`quote_number` 与过滤 `?order_number=`，订单读取的 `amendments[].number`；`pol.document_type.list` 的 `sequences[].draft`，`pol.number_sequence.preview` 的 `rule_of_type` 与 `numbers_at_local`。

2026-12-09，`S7-12` 第 2 批（写入时在本机分支，随后随拉取请求 #31 进入 `main`）没有新增读取，给已有读取加的：`GET /sup/supplier_rfqs/{id}` 与 `GET /sup/supplier_rfqs` 的 `number` 与过滤 `?number=`；`GET /pur/purchase_commitment_changes/{id}` 的 `number`，`GET /pur/purchase_commitments/{id}` 的 `revisions[].change_number`，承诺的变更列表的 `[].number`；`GET /pur/supplier_deliveries/{id}` 与承诺的交付列表的 `number`。委外加工单的号只在进程内读取 `SubcontractView` 与事件里，MFG 没有 HTTP 读取（2026-12-10 起有了，见下文）。PUR 没有变更与交付的分页列表，所以没有按号过滤；按号找这些单据用 `pol.issued_number.list`（`?number=`），它给出的业务引用就是单据的标识。（档案 V1.28 起承诺与交付有全公司的列表，可按号过滤，见 7.1；变更仍没有。）

同日，`S7-12` 第 3 批（写入时在本机分支，随后随拉取请求 #32 进入 `main`）也没有新增读取，读取目录仍是 157 条，OpenAPI 文件没有变（这些读取没有 200 响应的 schema）。给已有读取加的：`GET /qlt/inspections/{id}` 的 `number` 与受检对象读取 `GET /qlt/subjects/{kind}/{id}/lines/{line_id}` 的 `inspections[].number`（只对读者看得见的检验）；`GET /ful/shipments/{id}` 的 `number` 与订单履约读取 `GET /ful/orders/{id}/fulfilment` 的 `shipments[].number`；`GET /cnx/declaration_cases/{id}` 与 `GET /cnx/declaration_cases` 的 `number`（我方报关资料编号，与海关的 `declaration_number` 并列）。入库单、出库单、库存调整单与索赔的号只在 STK、CLM 的进程内读取与事件里：这两个上下文与 MFG 一样没有 HTTP 读取，负责人 2026-12-09 决定三者的读取在 `S7-12` 之后一起做（2026-12-10 建成于本机分支，见下文）。这五个上下文都没有这些单据的分页列表，所以没有按号过滤。（此后：MFG、STK、CLM 的列表随 #34，QLT 与 FUL 的随 #37，见 7.1；CNX 的报关案列表自档案 V1.29 起分页、可按号过滤，见 7.2。）

同日，`S7-12` 第 4 批（写入时在本机分支，随后随拉取请求 #33 进入 `main`）也没有新增读取，读取目录仍是 157 条，OpenAPI 文件没有变（STL 的读取没有 200 响应的 schema）。给已有读取加的：`GET /stl/settlement_statements/{id}` 的 `number` 与它的 `credit_notes[].number`、`adjustments[].number`；`GET /stl/receivables/{id}` 与 `GET /stl/payables/{id}` 的 `number`（对账单的）与 `adjustments[].number`；`GET /stl/orders/{id}/settlement` 的 `receivables[].number`、`payables[].number`；`GET /stl/fund_records/{id}`、`GET /stl/credit_notes/{id}`、`GET /stl/charges/{id}` 的 `number`。进程内的 CreditNoteRef v1 与 FundRecordRef v1（CNX 读）也带 `Number`。STL 没有这些单据的分页列表，所以没有按号过滤。（档案 V1.29 起有了，见 7.2。）

2026-12-10 登记 MFG、STK、CLM 的八条读取（`ADR-BR-NUM-007`；写入时在本机分支，随后随拉取请求 #34 进入 `main`），目录共 165 条：`mfg.subcontract_order.list`（`GET /mfg/subcontracts`）、`mfg.subcontract_order.get`（`GET /mfg/subcontracts/{id}`）、`mfg.collaboration_plan.get`（`GET /mfg/collaboration_plans/{id}`），权限 `mfg.read`；`stk.stock_movement.list`（`GET /stk/movements`，审计名与进程内的“一份结存的流水”相同）、`stk.stock_movement.get`（`GET /stk/movements/{id}`）、`stk.stock_balance.get`（`GET /stk/balances/{sku_id}/{location_id}/{batch_id}/{custody_kind}`），权限 `stk.read`；`clm.claim.list`（`GET /clm/claims`）、`clm.claim.get`（`GET /clm/claims/{id}`），权限 `clm.read`——CLM 在读取目录里第一次有条目。人、AI 与系统身份都可以读，都记入审计（传输层在问上下文之前就拒绝的查询参数答 422、不记审计，与已有的列表相同）。这八条读取都有 200 响应的 schema。可见性按各自单据的所有人；**库存流水按它自己的所有人可见，看得见结存不等于看得见上面的流水**（负责人 2026-12-10 的决定，`ADR-BR-NUM-008`）：出库流水的分配与合计照样可见，所取的成本层只给层 ID，开出这个层的入库流水 ID 只在调用者看得见那条入库流水时才给。看不见的对象与不存在的对象答得一样（`NOT_FOUND`）。各读取的成员见 05 阶段《单据编号设计 V0.1》6.8。

2026-12-10（档案 V1.27；写入时在本机分支，随后随拉取请求 #36 进入 `main`）：读取 `ai.model_call.list`（`GET /api/brant/v1/ai/tasks/{id}/model_calls`）的每次调用多六个可选成员——`unknown_cause`（`timeout`、`stop`、`incomplete_answer`、`interrupted`、`not_recorded`）、`assumed_charge`（`currency`、`minor_units`、`amount`）、`charge_basis`（`assumed_reservation`）、`charge_rule`（`ai.unknown_call_charge.v1`）、`assumed_at`——只有结果不明（`state` 为 `unknown`）的调用才有，这样的调用没有 `cost`；以及 `settle_by`，带期限的模型调用的结算期限。读取的名称、路由与权限不变，目录仍是 165 条；OpenAPI 已重新生成。规则与适配器的逐项情形见 S4 执行报告第 16 节。

### 7.1 采购、质检、出运的列表读取（2026-12-16，档案 V1.28；本机分支 `ui/ui-reads-a`，写入时不在 `main`）

负责人 2026-12-15 说：“先做结算、采购、发运、质检、报关的单据页面”。主导者的计划（告知了负责人）：先做只读的列表与详情页，与 MFG、STK、CLM 一样；这五个上下文只有按 ID 读取、没有响应 schema，几乎没有列表，所以先做两个后端单元——`ui-reads-a`（PUR、QLT、FUL，本节）与 `ui-reads-b`（STL、CNX，下一版）。代码在本机分支 `ui/ui-reads-a`，27 个提交，尖端 `b03ab10`，基于 `main` `7ad13a6`；写入时没有推送、不在 `main`、没有远程运行；后来连同档案 V1.28 随拉取请求 #37 于 2026-12-16T08:43:13Z 进入 `main`（合并提交 `2723c8a`）。

**六条列表**（读取目录共 171 条）。都是记入审计的读取，权限是各上下文已有的 `pur.read`、`qlt.read`、`ful.read`（人、AI 与系统身份都可以读）；按不透明的游标翻页，`limit` 1—200（默认 50），最后一页没有 `next`；空的一页是 `{"ok":true}`，列表成员不出现。上下文拒绝的查询记入审计；传输层在问上下文之前就拒绝的查询（未知、重复或空的参数，不是 `true` 的标志，1—200 之外的 `limit`）答 422、不记审计。`status`、`route`、`subject_kind` 带 `enum`，`from`／`until` 带 `format: date-time`，只接受 `Z` 结尾的 UTC 时间；时间段含 `from`、不含 `until`。

| 路由 | 读取（operationId） | 审计名 | 顺序 | 主要过滤 |
|---|---|---|---|---|
| `GET /pur/purchase_drafts` | `pur.purchase_draft.list` | `purchase.draft.list`（新） | 编制时间倒序 | 状态、供应商、订单、`q`（ID）、编制时间段 |
| `GET /pur/purchase_commitments` | `pur.purchase_commitment.page` | `purchase.commitment.list`（已有的名字） | 最后改动倒序 | 状态、供应商、订单、草稿、采购订单号（精确）、`q`（ID 或号）、申请时间段 |
| `GET /pur/supplier_deliveries` | `pur.supplier_delivery.page` | `supplier_delivery.list`（已有的名字） | 最后改动倒序 | 状态、`pending=true`（待核实，含已核实交付的更正）、承诺、供应商、订单、号码、`q`、最新版本的交接时间段 |
| `GET /qlt/inspections` | `qlt.inspection.list` | `inspection.list`（新） | 记录时间倒序 | 状态、`nonconforming=true`、受检对象的种类／ID／行、供应商、订单、号码、`q`、检验时间段 |
| `GET /qlt/quality_releases` | `qlt.quality_release.list` | `quality_release.list`（新） | 放行时间倒序 | 状态、受检对象、供应商、订单、依据的检验、`q`（ID）；放行没有编号，没有时间段 |
| `GET /ful/shipments` | `ful.shipment.list` | `shipment.list`（新） | 编制时间倒序 | 状态、路线、订单、客户、引用的承诺／交付／质量放行、号码、`q`、编制时间段 |

`purchase.commitment.list` 与 `supplier_delivery.list` 原来是按订单、按承诺的读取的审计名，现在也是全公司那一页的审计名（对象 ID 为空），做法同 STK 与 CST。读取目录没有审计名一栏，审计名记在这里。按创建时间排序的四个列表，一行改动之后不移到前面（这些行不存最后改动的时间）。列表的一项只给行自己的事实，不计算任何东西（不给 `expired` 之类按时钟推出的状态，不给合计）。

**列表的规则**（`internal/foundation/listquery` 的 `Scan` 与 `Run`；本节说的这五个要问上游的列表都按它）：

- **列表从不给出按 ID 读取会藏起来的东西。** 每个列表在 SQL 里用和按 ID 读取相同的所有人规则；按 ID 读取还要问上游的（PUR 的草稿、承诺、交付问 TRD 订单读不读得到、草稿还问 SUP 的供货条件；QLT 的检验问受检对象在 PUR 或 MFG 读不读得到、标准与证据来源在 EVD 读不读得到；放行问受检对象），列表对一页的行同样去问。FUL 的出运只按所有人判定，不问上游。
- **受限的行**：数据范围覆盖、而按 ID 读取会拒绝的一行，列为 `restricted: true`，只有 ID、`owner_actor_id` 与排序用的时间。先例是 `main` 上的 `cost_snapshot.list`。
- **受限的行不匹配任何过滤条件**（主导者在第一轮评审之后定：过滤条件曾经能用来探查受限的行）。查询里只要有 `after`、`limit` 之外的东西（`q` 与标志也算），按 ID 读取会拒绝的行就不出现；页由继续扫描补满，短页不透露被略去的行；扫描到大约 1,000 行（`listquery.ScanRows`，与 `limit` 无关）为止，到了界限就照样返回这一页和 `next`。一个明确的拒绝对所有行都成立时（例如没有 `evd.read` 的人看检验），有过滤的读取一轮就答空页。没有过滤条件时列表与以前一样。
- **问不到不是拒绝**（主导者在第二轮评审之后定）：上游明确的回答（读不到、找不到、没有权限、模块关闭、没有接上）让它涉及的行受限；问不到（连接或事务失败、超时、取消）让整个读取失败，答传输层可重试的 `UNAVAILABLE`，有没有过滤都一样。没有一行被拒的行会变成完整的。
- **先问列表自己的权限**：扫描的查找就问列表自己的命令，所以没有 `pur.read` 或 `qlt.read` 的人在读任何一行、问任何上游之前就被拒绝，审计的读取照样记下这次拒绝。
- 页在审计之外的查找里扫描，问完上游之后在审计的读取里按 ID 再读一遍、再套一次过滤：中间离开了调用者视野或过滤条件的行不在答案里；不再是被判定的那一行的，列为受限。

**一个人看到什么**：负责人知道并没有要求改的一点——数据范围是团队、而不在销售订单所有人团队里的采购，看自己团队的承诺、交付与草稿是受限的，因为订单读不到；按 ID 读取本来就这样回答。十五个人工岗位模板都持有 `pur.read`、`qlt.read`、`ful.read`、`trd.read`、`sup.read`、`evd.read`；`ai_q01_agent` 不持有前三项。

**18 条按 ID 读取有了 200 响应 schema**（视图没有改；金额是带 `currency` 的最小单位整数文本，时间是 UTC）：PUR 的 `/pur/purchase_drafts/{id}`、`/pur/purchase_commitments/{id}` 与它的 `/changes`、`/deliveries`、`/pur/purchase_commitment_changes/{id}`、`/pur/supplier_deliveries/{id}`、`/pur/orders/{id}/commitments`、`/pur/orders/{id}/allocations`；QLT 的 `/qlt/inspections/{id}`、`/qlt/quality_releases/{id}`、`/qlt/subjects/{kind}/{id}/lines/{line_id}`；FUL 的 `/ful/shipments/{id}` 与它的 `/bookings`、`/commercial_releases`、`/ful/commercial_releases/{id}`、`/ful/milestone_plans/{id}`、`/ful/export_lots/{id}`、`/ful/orders/{id}/fulfilment`。档案单元对照 `7ad13a6` 按 JSON 比较过 OpenAPI：多了 6 条路径，这 18 条 GET 只是 200 响应多了 schema，没有删掉的，组件不变，operationId 唯一。还没有 schema 的：`/pur/allocation_reviews/{id}`、`/pur/orders/{id}/allocation_reviews`、`/ful/document_sets/{id}` 与它的单证、保险、`/ful/shipment_reviews/{id}`、`/ful/orders/{id}/shipment_reviews`；STL 与 CNX 的是下一版的事。

**对已有调用者的变化**：

- 本节的列表带过滤时不给受限的行；一页可以短于 `limit` 而仍有 `next`——客户端要跟着 `next` 翻，不能见短页就停。上游问不到时这些列表答 `UNAVAILABLE`（可重试），页面应显示为“加载失败，重试”，不是空列表。
- `inspection.get` 与 `quality_release.get` 先判定看不看得见：调用者看不见的对象答 `NOT_FOUND`，不论受检对象的所有人或 EVD 怎样回答；上游给的拒绝在审计的读取里返回。所以没有 `evd.read` 的人以前能分清“数据范围外的检验”和“不存在的检验”，现在不能；被拒绝的 `inspection.get` 以 `PERMISSION_DENIED` 记入审计时有两种意思（没有 `qlt.read`，或没有 `evd.read`），`DEPENDENCY_NOT_SUPPORTED` 现在也是记入审计的拒绝。
- 每个列表（共用的代码）：不能解析的查询串答 422（在 `/`）；游标里的时间不在 1—9999 年之间答 422 `SCHEMA_INVALID`（在 `/after`）。以前分别是不带过滤的列表与 500。
- TRD 新的进程内查找 `OrderSightLookups.ReadableOrders`，在 R19（TRD→PUR）上与 `ActiveOrderRef v1` 并列；白名单不变。
- `cost_snapshot.list` 与 `main` 相同。
- 没有改已有的路由、命令、权限或岗位模板；Q01 的工具清单与执行包的钉住值不变。

**迁移**：`pur/000009`（草稿、承诺、交付的列表索引与按供应商、按订单的索引）、`qlt/000006`（检验与放行的列表、按供应商、按订单的索引）、`ful/000016`（出运的列表与按客户的索引）。**运维须知：三个文件只建索引，用的是 `CREATE INDEX`（不是 `CONCURRENTLY`）；`brant-migrate` 在一个事务里执行一个文件，所以每张表从它的第一个建索引的语句起到文件提交都持 `SHARE` 锁，那段时间对这张表的写都等着（草稿、承诺、交付、检验、放行、出运），读不受影响；表越大越久。不改列，授权文件 `deploy/postgres/10_app_grants.sql` 没有变。**

**评审**：一个独立代理只读评审了两轮（不是人的评审）。第一轮：没有给出被拒绝的行的完整一项、没有数据范围之外的行；但过滤条件能探查受限的行（高）、一行判定不了就让整个 QLT 列表失败、`inspection.get` 的第二个探查口、页检查的代价——都改了。第二轮：修改轮守得住（308 个界限以下的差分回答，与那些受限的行不存在时的回答相同）；两条残余比说的大、一项待定——由主导者写的第三遍处理（`57ee93e`：问不到不是拒绝；`4dff004`：撤回对 `cost_snapshot.list` 的改动），**第三遍主导者读过，没有经独立评审**。

**仍开着**：

- **界限的残余**：扫描在读了大约 1,001 行匹配的行而没有找到 `limit + 1` 行可列出的行时停下，这要大约 1,001 − `limit` 行被拒的匹配行（不必连续）；在那里把扫描的起点移过一行被拒的行，窗口的远端恰在那一行匹配时移动，于是能从页的最后一项推出成员关系。游标点名一行被略去的行，要一页里一行可列出的都没有（连续 1,000 行）。
- **时间的残余**：匹配一行受限行的过滤要问它的上游，什么都不匹配的不问，两者都答同样的空页；评审者在进程内量到 7.9 ms 对 5.2 ms（承诺）、11.7 ms 对 5.2 ms（检验）。两条残余都只涉及调用者自己数据范围之内的行；要关掉，需要密封并绑定查询的游标，以及代价与行无关的判定。
- 六条 PUR 的按 ID 读取（草稿、承诺、交付、承诺的交付列表、承诺变更与它的列表）先问 TRD（草稿还问 SUP）再判定看不看得见；今天这些查找只对格式错误的 ID 答拒绝，存下的行没有这种 ID，所以业务上的拒绝到不了调用者，只有 TRD 或 SUP 失败时才看得出差别。
- PUR 的 `InspectionSubject v1` 每份采购承诺 4 条语句：检验与放行的列表在界限上要问约 1,000 份不同的承诺，约 4,000 条语句、1.2—1.3 秒（代码单元量到的是克隆数据上的 3,088 条、约 1 秒）。
- 没有全公司的承诺变更列表（变更从承诺或 `/pol/issued_numbers` 找）；上面那几条读取还没有 schema；不走索引的过滤（`q`、`nonconforming=true&status=recorded`、`inspection_id`、少见的状态、`pending`、时间段）要走全公司的行（评审者在 15 万行上量到 8—124 ms，随行数线性增长）；一行受限的项给出 `owner_actor_id` 与排序时间（承诺与交付是 `updated_at`，是一个活动信号），而按 ID 读取只说对象存在——主导者接受了，只涉及调用者自己数据范围之内的行。

门禁与证据见 [29_UI_GOODS_FLOW_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/29_UI_GOODS_FLOW_READS_EVIDENCE/README.md)。

### 7.2 结算与报关的列表读取（2026-12-16，档案 V1.29；本机分支 `ui/ui-reads-b`，写入时不在 `main`）

负责人 2026-12-15 的话的第二个后端单元（7.1 的计划）：STL 与 CNX，为工作台的对账结算、收款与核销、费用与应付、报关四个页面。代码在本机分支 `ui/ui-reads-b`，九个提交（`99bc2bd` 至 `1e69b7b`），基于 `main` `7ad13a6`；主导者把档案 V1.28 的分支合并进来（`ae77c46`，传输层的三张表三处冲突，两边都保留，契约重新生成没有差别），本节在那之上。写入时没有推送、不在 `main`、没有远程运行；后来随拉取请求 #38 于 2026-12-16T09:32:34Z 进入 `main`（合并提交 `30c52be`）。没有改写路由、命令、权限、岗位模板或状态机；`internal/ai/capability/reasons.txt` 与 `main` 逐字节相同。

**STL 的六条列表**（读取目录共 177 条；权限 `stl.read`，人、AI 与系统身份都可以读；审计名是 operationId 去掉 `stl.`）：

| 路由 | 读取（operationId） | 主要过滤 |
|---|---|---|
| `GET /stl/settlement_statements` | `stl.settlement_statement.list` | 种类（销售、采购）、状态（已确认、已冲销）、对方、订单（销售对账单的订单；带这个订单行的采购对账单）、采购承诺、号码（精确）、确认时间段、`q`（ID 或号码） |
| `GET /stl/receivables` | `stl.receivable.list` | 状态、对方、订单、号码、到期时间段（期内有一期到期，付没付都算）、`q` |
| `GET /stl/payables` | `stl.payable.list` | 同应收，加采购承诺 |
| `GET /stl/fund_records` | `stl.fund_record.list` | 方向（进、出）、种类、状态、对方、号码、起息日时间段、`q`（ID、号码或银行流水号） |
| `GET /stl/credit_notes` | `stl.credit_note.list` | 种类、状态、对账单、订单、对方（对账单的）、号码、申请时间段、`q` |
| `GET /stl/charges` | `stl.charge.list` | 状态、来源种类、来源方、订单（受益方）、成本分项、号码、**发生日的日期段**（`YYYY-MM-DD`，含起、不含止）、`q`（ID、号码或开票方的单号） |

**CNX 的三条列表名字不变，变成分页列表**：`cnx.declaration_case.list`（`GET /cnx/declaration_cases`：状态、出运、出口批次、订单、我方号码、开立时间段、`q` 含海关报关单号）、`cnx.document_bundle.list`（`GET /cnx/document_bundles`：状态、出口批次、订单、开立时间段、`q`）、`cnx.certificate.list`（`GET /cnx/certificates`：按**当前**修订的种类、市场、对象种类与对象、发证方的号码、`q`；没有时间段）。九条列表都按最后改动倒序（`updated_at`，再按 ID 倒序；九张表本来就存 `updated_at`），默认 50、最多 200，最后一页没有 `next`，空页是 `{"ok":true}`；上下文拒绝的查询记入审计，传输层先拒绝的答 422、不记审计。时间是 UTC、带六位小数的时间戳（费用除外，用日期）。

**看见的规则（从按 ID 读取读出来的，不是新定的）**：

- STL 的单据按它**自己的所有人**的数据范围判定，列表在 SQL 里用同一条：对账单（应收、应付是它的两种）是确认它的人（表强制 `owner_actor_id = confirmed_by_id`），资金记录与费用是登记的人，**贷项是申请它的人，不论它的对账单是谁的**——一个人可能看得见一张贷项而打不开它的对账单（对账单的链接对他答 404），列表与详情照样给出对账单的 ID 与客户。
- CNX 的报关案、单证包与证书对公司里持有 `cnx.read` 的每个人都是全公司的，按 ID 读取就是这样（数据范围只到租户与公司），所以本人或团队范围的人也列出公司的全部。
- 测试：对 11 个调用者（三个所有人、两个团队读者、另一家公司、岗位模板的资金与信用经理、一个团队的 AI 身份、系统身份、另一个租户里同一个公司 ID 的人），每条列表恰好列出按 ID 读取会回答的那些。十五个人工岗位模板都持有 `stl.read` 与 `cnx.read`；`ai_q01_agent` 都不持有。

**STL 的列表不给余额。** STL 不存余额（S5 计划 D-3）：已核销、未结、可用、已付、逾期、费用的付款状态、贷项的余额都由按 ID 的读取从核销记录推出。列表的一项不给，也没有按它们过滤——没有“只看未结”的过滤、没有未结金额一栏，要做就得先决定把余额存下或用 SQL 推出；负责人 2026-12-16 知道，没有要求。金额是 `*_minor` 里的最小单位整数文本，带 `currency` 与 `minor_units`（列表的一项每行都有，页面不用再读一次就能排版）；没有浮点。**一张已冲销的对账单以它的全额与 `status: reversed` 列出**（在对账单、应收、应付列表里都是），它上面没有应收应付：页面不能把它加进应付应收的合计。应收、应付的一项带它的分期（存下的行，受付款计划约束），不是一个算出来的“到期日”。

**未通过核验的证书**（主导者在第一轮评审之后定：一行坏的永远不让列表不能用）：证书列表只读当前修订并核验它。缺当前修订、当前修订与它存下的哈希不符、或相符却读不成一份修订的证书，列为 `intact: false`，`not_intact_kind` 是 `no_revision`、`revision_mismatch` 或 `unreadable`，前两种带 `not_intact_reason`（“A certificate stands on no revision”、“A certificate revision is not intact”）；只给不需要修订的成员（证书行自己的种类、号码、发证方、当前修订号、行版本与时间），不给协定代码、市场、对象、有效期与状态。按证书行自己的过滤（种类、号码、`q`）保留它，按修订的过滤（市场、对象种类、对象）永远不匹配它；为了不让这样被略去的行把一页变短或变空，适配器先读一页需要的行数，再每批 200 行、一页最多读 1,000 行地继续读满，到了界限就带着已有的项与 `next` 返回（这时 `next` 指的是被过滤略去的证书，不带过滤的列表本来就给同一个调用者看它）。**失去的信号**：列表只核验每张证书的当前修订，一份被改过的旧修订只有 `certificate.get` 发现（它核验所有修订，然后拒绝整个读取）；旧的不分页列表遇到这种情况整个失败。“A certificate stands on no revision” 现在不是任何拒绝的理由（`certificate.get` 对没有修订的证书答 200、不带修订），它被带进列表的一项；`reasons.txt` 逐字节不变。

**对已有调用者的变化**（只在 CNX 的三条列表；找到的调用者只有传输层与测试，工作台一条都没调用）：

1. 不带查询时给前 **50** 个与 `next`，不是全部。
2. 顺序是最后**改动**倒序（`updated_at`，再按 ID 倒序），不是开立或登记倒序（再按 ID 正序）。
3. 空列表是 `{"ok": true}`，没有列表成员；以前是 `"declaration_cases": []` 等。有项时成员名不变。
4. 查询参数受检：未知、重复或空的参数答 422 `SCHEMA_INVALID`（以前什么查询都被忽略），所以一个以前无害的多余参数现在答 422。
5. 项多了成员（报关案的出运、订单、开立人、`updated_at`；单证包的订单、开立人、`updated_at`；证书的登记时间、`updated_at`，以及上面的 `intact` 等），没有删掉或改名的。
6. 审计名不变；上下文拒绝的查询现在也记入审计。
7. 证书列表只读并核验每张证书的当前修订（以前是全部修订：一份旧修订对不上哈希就让整个列表答 `REFERENCE_INVALID`）；未通过核验的证书列为上面那样的一项。
8. 进程内：`Declarations`、`Bundles`、`Certificates` 换成返回一页的 `ListDeclarations`、`ListBundles`、`ListCertificates`。
9. 每页是单独的一次读取，不再是一个事务里的一张快照：两页之间改动的对象移到前面，这一遍可能错过它（下一遍会遇到）。
10. 契约不再给这三条列表写 404 响应（列表答空页）。

STL 没有已有的回答改变：按 ID 的读取只是多了 schema，`/stl/opening_balances` 仍不分页（档案 V1.30 起分页，见 7.3）。

**有了 200 响应 schema 的读取**：STL 13 条——`customers/{id}/credit`、`credit_reservations/{id}`（以前就有）、`settlement_statements/{id}`、`receivables/{id}`、`payables/{id}`、`fund_records/{id}`、`applications/{id}`、`credit_notes/{id}`、`charges/{id}`、`order_accounts/{id}`、`orders/{id}/settlement`、`opening_balances`、`opening_balances/{id}`——加六条列表；CNX：`trade_compliance_checks/{id}`、`orders/{id}/trade_compliance`（以前就有）、`declaration_cases/{id}`、`document_bundles/{id}`、`certificates/{id}`，加三条列表。档案单元对照 V1.28 的尖端 `b03ab10` 按 JSON 比较过 OpenAPI：多了六条 STL 路径，改了 17 条（三条 CNX 列表的参数、响应与摘要，十四条按 ID 读取的 200 响应），没有删掉的，组件不变。**还没有 schema 的**：STL 的 `credit_decisions/{id}`、`order_accounts/{id}/payment_plan_reviews`、`orders/{id}/result`；CNX 的 `regulations/{id}/trade_compliance`、`programme_lists/{id}/trade_compliance`、`export_licenses`（与 `/{id}`）、`shipments/{id}/export_license`、`purchase_invoices`（与 `/{id}`）、`tax_refund_cases`（与 `/{id}`）、`certificates/{id}/applicability`、`tax_openings`（与 `/{id}`）——其中的列表也仍不分页。（档案 V1.32 起除 STL 的付款计划复核与 CNX 的 `certificates/{id}/applicability` 之外都有了 schema，这些列表也分页，见 7.4。）

**响应 schema 的生成规则**（`internal/transport/httpapi/openapi.go`；档案此前没有写下来）：一条读取的 200 schema 从它的 api 结构生成，按读取写出的样子——没有值的成员不出现，只有按值的结构成员即使是空的也写出（所以 schema 不要求它的任何成员），列表的元素与指针后面的成员为空时不出现、保留必需的 `id`；schema 是封闭的（不允许未命名的成员），文本至少一个字符，时间是 `date-time`。本单元加的三条：

- **嵌入的结构就地描述**，像 `encoding/json` 写的那样（资金记录与贷项的视图嵌入已发布的引用结构）；只接受按值嵌入的结构，嵌入的指针、具名标量或时间由形状测试拒绝，嵌入结构的成员不能与兄弟成员同名。
- **`neverWritten`**：对一个视图被几条读取共用的读取，列出这个结构自己的规则使它在这里不可能写出的成员，这条读取的 schema 去掉它们，写出的 JSON 不变；封闭的 schema 让一致性测试拒绝写出了它们的回答。现在用在应收、应付、贷项、对账单、订单结算位置与期初余额上（例如应收没有应付调整与采购发票，应付没有自己的订单与付款阶段，贷项的来源从不是交付，期初余额没有号码与订单）。仍写出而在那里恒定的几个成员（例如应收的 `adjusted_minor` 恒为 `"0"`）没有去掉，页面不要依赖它们。
- **`enum:"…"` 标签**：api 结构上一个文本成员带这个标签时，schema 写出它的取值集合（现在用在证书的 `not_intact_kind`）。

**迁移**：`stl/000013`（对账单、对账单行、分期、资金记录、贷项、费用上的八个索引，含按到期日的 `settlement_installment_due`）与 `cnx/000012`（报关案、单证包、证书结果三张表上的五个索引）。**运维须知：两个文件只建索引，用的是 `CREATE INDEX`（不是 `CONCURRENTLY`）；一个文件在一个事务里执行，所以 `stl/000013` 涉及的六张表要到八个索引全部建完、文件提交才能写，`cnx/000012` 的三张表同样；那段时间这些表的写都等着，读不受影响。不改列，授权文件没有变。从同一个 `main` 发布时，V1.28 的 `pur/000009`、`qlt/000006`、`ful/000016`（7.1）也是这样。** `stl/000013` 在评审轮里原地改过（加了 `settlement_installment_due`）；它只在代码单元与评审者的容器里应用过，演示库没有迁移到这条分支。

**评审**：一个独立代理只读评审了两轮（不是人的评审）。第一轮：没有看见的规则或金额上的缺陷；`order_id`／`commitment_id` 过滤后面是逐行的子查询（在 20 万张对账单上 693—982 ms，改后 0.2—1.1 ms）、一个测试辅助函数的名字两个单元都声明了、一个测试分不清贷项的所有人与它的对账单的所有人、证书列表遇到坏的一行的行为——都改了（`2ac66cf`、`3cc7425`、`7933c5d`）。第二轮：修改轮是对的（261 种过滤组合与旧的谓词结果相同）；证书列表的四个低级问题在 `1e69b7b` 里改了，**`1e69b7b` 没有再经评审**。

**仍开着**：

- STL 列表里的余额：要决定存下或推出。
- 名字而不是 ID：对方、订单、SKU 都只给 ID（名字在 PTY、TRD 的读取里，按它们自己的可见性）。
- 没有核销、应付调整（也没有按 ID 读一份应付调整）、订单账户与付款计划复核的列表；`orders/{id}/result`、`credit_decisions/{id}`、付款计划复核没有类型；期初余额不分页。（档案 V1.30 起应付调整有按 ID 的读取、期初余额分页，见 7.3；档案 V1.32 起 `orders/{id}/result` 与 `credit_decisions/{id}` 有了类型，信用决定与经营结果有了列表，见 7.4；其余列表的缺口照旧。）
- CNX 的其他列表（许可证、采购发票、退税案、退税开立、合规）仍不分页、没有类型（档案 V1.32 起分页、有类型，合规检查有了跨订单的列表，见 7.4）；不能按海关报关单号精确过滤或按出口日期过滤（用 `q`）；单证包没有出运；证书不能按状态或有效期过滤。
- `certificate.get` 对一份与哈希相符却读不成修订的存档答 503（传输层的 `UNAVAILABLE`），不是拒绝——早于这个单元。
- 一致性测试按结构的成员名集合认结构：STL 31 个、CNX 45 个 schema 成员没有任何回答持有（多是只有真实的 FUL、TRD 或 CNX 采购发票才给的），它们的 schema 与检过的成员按同样的规则生成，没有对照真实的回答。
- 什么都不匹配的 `q` 要走公司的整个列表索引（代码单元在 20 万行上量到 37 ms，评审者 137 ms）：包含搜索没有自己的索引。
- `3cc7425` 单独构建是红的（它的测试在 `7933c5d`），二分查找时要跳过。

门禁与证据见 [30_UI_MONEY_CUSTOMS_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/30_UI_MONEY_CUSTOMS_READS_EVIDENCE/README.md)。

### 7.3 STL 读取的后续（2026-12-16，档案 V1.30；本机分支 `fix/stl-read-followups`，写入时不在 `main`，随拉取请求 #39 进入 `main`）

工作台对账结算、收款与核销、费用与应付页面合并之后，主导者把页面单元记下而没有处理的后端问题列给负责人，并问要不要给演示操作者授读取、补演示数据；负责人 2026-12-16 答：“继续全做”。主导者认为这句话也包括这些后续。代码在本机分支 `fix/stl-read-followups`，九个提交（`887dbe8` 至 `39cdbdd`），基于 `main` `30c52be`；写入时没有推送、不在 `main`、没有远程运行；后来随拉取请求 #39 于 2026-12-16T13:17:26Z 进入 `main`（合并提交 `5530564`，推送运行 49805745894 成功）。没有改写路由、命令、权限、岗位模板或迁移；`internal/ai/`、`deploy/`、`migrations/` 都没有变。

**新读取 `stl.payable_adjustment.get`**（`GET /stl/payable_adjustments/{id}`，审计名 `payable_adjustment.get`，`stl.read`，人、AI 与系统身份都可以读；读取目录共 178 条）。看见的规则同 `payable.get`：先要看得见它的对账单（确认人在调用者的数据范围之内），再要看得见这份调整自己的申请人；不存在的、对账单看不见的、申请人看不见的都答同样的 `NOT_FOUND`（在 `/id`）。回答是应付读取里那份调整的样子（`PayableAdjustmentView`），加对账单的 ID、号码与状态、对方与 `checked_at`。已发号码的业务引用就是调整的 ID，所以发号记录里的应付调整号能打开它（看不见的答 404）。

**主导者的决定**（记为主导者的）：

- 对账单列表的 `commitment_id` 只留采购对账单——契约这样写，代码以前做得更多（销售对账单的行也记着货物来自的承诺，过滤会把它也找出来）。
- `GET /stl/orders/{id}/settlement` 只答读得到这个订单账户的人（正好是 `order_account.get` 回答的时候），否则 `NOT_FOUND`，与没有账户的订单一样；**一个合计算进了调用者看不见的单据，就扣下**——不出现、绝不是零，并写 `sums_withheld: true`（每个回答都写这个成员）：阶段的 `settled_minor`、`unsettled_minor` 要看得见订单的每一张在效的销售对账单；阶段与位置的 `prepaid_minor` 要看得见每一笔阶段核销与它来自的资金记录或贷项。`paid_minor` 照给（账户的读取本来就给同一个读者看每个阶段的 `applied`）。
- 期初余额列表分页，**合计只随第一页给出**。

**对已有调用者的变化**（之前 → 之后）：

- 对账单列表 `?commitment_id=X`：以前也给出行上记着 X 的销售对账单 → 现在只给采购对账单；`?kind=sales&commitment_id=X` → 空页。
- 九条 STL、CNX 列表在契约里写明过滤的取值集合与格式：`kind`、`status`、`direction`、`source_kind`、`cost_component`、`object_kind` 带 `enum`，时间段（`from`／`until`、`due_from`／`due_until`）是 `date-time`，费用列表的 `from`／`until` 是 `date`；证书的 `market` 写明模式 `^[A-Z]{2}$`（`cnxapi.MarketPattern`）。取值本身没有变（上下文的查询校验用同一组集合）。
- **`stl.opening_balance.list`**（`GET /stl/opening_balances`）：以前不带查询就给全部期初项、最早的截止日在前，`?limit=` 被忽略，未知参数被忽略 → 现在是列表读取：`cutoff_at`（`date-time`）、`after`、`limit`（默认 50、最多 200）与 `next`；按最后改动倒序（`updated_at`，再按 ID）；**`totals` 只在第一页（没有 `after` 的请求）**，是查询选中的全部在效期初项按截止日、种类、币种的合计，以后的页没有 `totals`；`limit` 为 0、201 或不是整数，以及未知、重复或空的参数，在传输层答 422、不记审计；格式错误的 `cutoff_at` 或 `after` 到上下文答 `SCHEMA_INVALID`（在它的成员）并记入审计。看见的规则（记录人在调用者的数据范围之内）在 SQL 里。**这里的一项仍带推出的数字**（自截止以来已核销、现在未结），与其他列表“一项不计算任何东西”不同。没有加索引。
- **`stl.order_settlement.get`**（`GET /stl/orders/{id}/settlement`）：自 S5-04b 起，它只在调用者既看不见账户也看不见订单的任何对账单时才答 404，各部分按各自的所有人过滤；账户由系统的收件身份开立，所以团队与本人范围的读者从来看不见账户，他们以前得到 `order_revision 0`、没有币种、`stages []` 与只算自己应收的合计 → 现在答 404。没有账户而有采购对账单的订单以前对公司范围的读者答 200（采购行与应付）→ 现在对每个读者都答 404；它的采购对账单仍可从 `/stl/payables?order_id=` 与 `/stl/settlement_statements?order_id=` 找到。公司范围的读者与系统身份照旧，只是合计可能被扣下。

**评审**：一个独立代理只读评审了一轮（不是人的评审），没有正确性缺陷。它量到分页的期初列表的代价——857 项时不论页大小每页约 1 秒，50 一页读完约 16 秒——于是合计只随第一页（之后：800 项时第一页 1.07—1.22 秒，以后一页 50 项 97—112 ms，一页 200 项 369—397 ms，50 一页读完 2.56—2.80 秒；没有做批量）；人开的账户的读者看得到算进他看不见的单据的阶段合计（早于这个单元）→ 扣下；一处测试缺口补上（加了一笔部分核销的期初预收，让评审的变异 M1——`openingOpen` 对预收给出它的全额——现在会失败）。**修改轮由主导者读过，没有再经评审。**

**仍开着**：

- 期初列表的第一页仍要推出所选的每一项（不在本页的每一项约四次往返）；批量要一套按集合读的加载器，现在没有（只有分期与费用受益方有）。
- 扣下的规则没有到 `order_account.get`：它给同一个读者看每个阶段的 `applied`（也就是位置里照给的 `paid_minor`）；`credited_minor` 与 `net_sales_minor` 算进调用者看得见的对账单上每一张生效的贷项，包括别人的（`settlement_statement.get` 给同样的数字）。
- 期初列表没有索引。
- 订单结算位置没有对照 TRD 的订单可见性（`order_result.get` 用的那条），与账户读取一样。

门禁与证据见 [31_STL_READ_FOLLOWUPS_EVIDENCE](../09_IMPLEMENTATION_PLAN/31_STL_READ_FOLLOWUPS_EVIDENCE/README.md)。

### 7.4 贸易合规、出口许可、退税与进项发票、客户信用、订单损益的读取（2026-12-21，档案 V1.32；本机分支 `ui/ui-reads-c` 与 `ui/ui-reads-d`，主导者合并为 `9d06d01`，写入时不在 `main`）

主导者 2026-12-16 收尾时（档案 V1.30 之后；建议先查 AI 并发问题的同一份交接）列的其他待办里有“客户信用、订单损益、出口许可、退税、贸易合规这几个页面（缺读取接口）”；负责人 2026-12-21 说：“做缺读取接口的那几个页面”。两个后端单元同时在 `main` `d29b41a` 上做，各用自己的工作树与 100 个连接的 PostgreSQL 16 容器：`ui-reads-c`（CNX 与 PTY 筛查读取的 schema；十个提交，`d58617f` 至 `550649c`）与 `ui-reads-d`（STL，加 TRD 的一个进程内查找；十一个提交，`f0f1069` 至 `174507e`）。主导者把两条分支合并为 `9d06d01`（没有文本冲突，契约重新生成与合并的相同），本节在那之上。写入时没有推送、不在 `main`、没有远程运行。没有改写路由、命令、权限、岗位模板或状态机；`internal/ai/` 与 `main` 逐字节相同。

**七条新读取**（读取目录共 185 条）。都是记入审计的读取（审计名是 operationId 去掉上下文前缀），权限是已有的 `cnx.read` 与 `stl.read`，人、AI 与系统身份都可以读；十五个人工岗位模板都持有这两项与 `pty.read`，`ai_q01_agent` 只持有 `pty.read`。列表的共同约定同 7.2：`after`、`limit`（默认 50、最多 200），最后一页没有 `next`，空页是 `{"ok":true}`；时间段含 `from`、不含 `until`，是 `date-time`（采购发票的是日期）；上下文拒绝的查询记入审计，传输层先拒绝的答 422、不记审计；闭集合的过滤在契约里带 `enum`，取值来自上下文自己的集合。

| 路由 | 读取（operationId） | 看见的规则（从按 ID 读取读出来的） | 顺序 | 主要过滤 |
|---|---|---|---|---|
| `GET /cnx/trade_compliance_checks` | `cnx.trade_compliance.list` | 开立人（表强制所有人就是开立人）在调用者的数据范围之内，同 `trade_compliance.get` | 最后改动倒序（每次评估、决定、重开都改动） | 存下的状态（pending、clear、blocked）、最新评估的结论（no_match、match、incomplete）、订单、法规、国别项目名单（`list_code`）、开立时间段、`q`（检查或订单 ID） |
| `GET /stl/customer_credits` | `stl.customer_credit.list` | 公司里每个持有 `stl.read` 的人看见每个由命令建出的客户信用根（行版本 > 0），同 `customer_credit.get` | 最新额度版本的发布时间倒序，没有版本的在后，各组按客户 ID 倒序 | 客户、`limit_status`（`in_force`、`none`）、`request_pending=true`（调用者看得见的待决申请）、`q` |
| `GET /stl/credit_limit_requests` | `stl.credit_limit_request.list` | 申请人在调用者的数据范围之内 | 决定时间，否则申请时间，倒序 | 客户、状态（requested、published、rejected）、申请时间段、`q` |
| `GET /stl/credit_limit_requests/{id}` | `stl.credit_limit_request.get`（一份额度申请第一次有自己的读取） | 同上；看不见的与不存在的答同样的 `NOT_FOUND`（在 `/id`） | — | — |
| `GET /stl/credit_reservations` | `stl.credit_reservation.list` | 占用人在调用者的数据范围之内（承接来的占用沿用原占用的所有人） | 释放，否则消耗，否则占用时间，倒序 | 客户、订单（每个修订）、存下的状态（reserved、consumed、released）、占用时间段、`q` |
| `GET /stl/credit_decisions` | `stl.credit_decision.list`（信用例外） | 开立它的那次 `credit.reserve` 的执行人在调用者的数据范围之内 | 决定时间，否则开立时间，倒序 | 客户、订单、存下的状态（open、released、rejected）、开立时间段、`q` |
| `GET /stl/order_results` | `stl.order_result.list` | **TRD 对订单的可见性**（订单所属报价的所有人在调用者的数据范围之内），不是 STL 的数据范围，同 `order_result.get` | 最后一次复核、关闭或重开的时间倒序；从未复核的（版本 0）排在后面；再按订单 ID 倒序 | 订单、状态（open、reviewed、settled，存下的）、**最后一次关闭**的时间段（从未关闭的不在任何时间段里）、`q` |

**四条 CNX 列表名字不变，变成分页列表**：`cnx.export_license.list`（`GET /cnx/export_licenses`：许可证**现在**的状态 `state`——valid、expired、not_yet_valid，在读这一页的时刻按有效期判定，起含止不含——号码（精确；号码只在签发机关之内唯一，所以可能找到几个签发机关的）、目的国（模式 `^[A-Z]{2}$`）、出运（分配给这次出运或它的出口批次）、有效期与时间段**有重叠**、`q`）；`cnx.purchase_invoice.list`（`GET /cnx/purchase_invoices`：状态、种类、红蓝、供应商、号码、采购承诺（匹配到它的一行）、开票日的日期段、`q`）；`cnx.tax_refund_case.list`（`GET /cnx/tax_refund_cases`：SM-CNX-TAXCASE 的九个状态、出口批次、订单、税期 `YYYY-MM`（最新一次拟申报的期间）、出口日期的时间段、`q`）；`cnx.tax_opening.list`（`GET /cnx/tax_openings`：种类、截止时刻（精确）、采购发票、退税案、来源单据、`q`）。许可证、采购发票、退税案与期初退税材料对公司里每个持有 `cnx.read` 的人都是全公司的（按 ID 读取就是这样），所以本人或团队范围的人也列出公司的全部；只有合规检查因人而异。

**测试**：每条列表都按性质测过——对 8 到 12 个调用者（写的人、本人与团队范围的读者、另一家公司、一个团队的 AI 身份、系统身份、另一个租户），列表恰好列出按 ID 读取会回答的那些；一项与按 ID 读取逐成员相同（或是它的视图）；过滤单独与合起来；过滤不放宽可见性；翻页时有对象改动或新建；拒绝的查询记入审计；没有读取权限答 `PERMISSION_DENIED`。变异（去掉合规检查的 `Sees`、去掉信用列表与待决申请的所有人条件、让订单损益列出看不见的结果）都让测试失败。经 HTTP 的一致性测试让每个回答满足它的 200 schema（封闭的：不多、不缺、类型都对）。

**一项里有什么**（成员全文见契约；与按 ID 读取的关系）：

- 合规检查：订单与它绑定的修订和哈希、存下的状态，以及在 `checked_at` 由 TradeComplianceGuard v1 判定的 `state` 与 `reason`（`order_checks` 给的那种推出，一页一条语句）；**最新的**评估（结论、法规与修订、所用名单的版本与内容哈希、评估人与时间、有效期）与最新的决定，不只是当前的——重开之后检查没有当前的评估与决定，页面仍要看到上次的结论，`current_evaluation_id`／`current_decision_id` 说明它们是不是当前的（主导者定）；重开的次数与最近一次重开。列表读评估行的列，不解封评估文件；按 ID 读取解封它，对不完整的答 `REFERENCE_INVALID`，表的约束让两者只在数据库被应用之外改动时才不同。
- 许可证：条款、货物（SKU 规格或管制分类）、最终用户、登记人与时间、`state`，以及与按 ID 读取同一函数推出的用量（许可与已分配、可用的数量与金额）与分配数；`currency` 带 `minor_units`。
- 采购发票：已核实就是核实后的事实，否则是候选事实（`verified` 说明是哪一种）；**供应商是 `supplier {party_id, name, tax_id}`，原来的 `supplier_name` 改为 `supplier.name`**（主导者定：没有找到调用者）；金额是发票上写的十进制文本，带 `currency_code` 与 `minor_units`（主导者定：CNX 不为发票存最小单位，换算就是计算）；行数、匹配到的采购承诺、红蓝关系、决定。逐个匹配的状态与逐行的凭证余额只在按 ID 读取里。
- 退税案：出口批次与第几次、订单、出口日期、是否期初、政策与退税方式、税期，`amounts` 是每个阶段最新的金额（预计、拟申报、核准、抵减、到账，`*_minor` 加币种与 `minor_units`）；两个差额只在按 ID 读取里。退税案没有对方，也没有我方编号（CNX 只给报关资料编号）。
- 期初退税材料：每项就是按 ID 读取的视图，和以前一样；它从不改动，所以按记录时间排序。
- 客户信用：额度版本数、**现在生效的额度**（按 ID 读取的 `LimitVersionView`）、有没有调用者看得见的待决申请、最新额度版本的发布时间 `latest_published_at`。**没有敞口**：STL 不存它（S5 计划 D-3），`customer_credit.get` 从每一份在效占用（不论是谁的）与每一笔未结应收推出并折成额度币种；在列表里求和要么越过调用者的视野，要么与按 ID 读取的数字不同。
- 额度申请、占用、信用决定：一项就是按 ID 读取的视图（申请多一个客户），`state` 与 `checked_at` 在读这一页时判定（到期而未用的占用或决定是 `expired`）；页面看 `state`，不看 `status`。
- 订单损益：状态、版本、最后一次复核（谁、何时）、最后一次关闭（谁、何时、原因、是否已重开）与那次关闭封存的已确认数字（净销售、贷项、销售成本、直接费用、结果与毛利率，结果币种与 `minor_units`）。**实时**的数字与关闭条件只在 `GET /stl/orders/{id}/result`（要跨 TRD、FUL、PUR、POL 与 STL 推出）。没有经营结果行的订单（还没有费用、也没有复核）不在列表里，`order_result.get` 照样回答它。

**订单损益怎样看见**（评审之后，主导者定）：TRD 在 `trd/api` 发布进程内查找 `OrderSightSetLookups.ReadableOrderSet`——调用者读得到的订单作为一个集合：公司范围的调用者答“全部”，否则答所属报价的所有人在调用者数据范围之内（本人或本团队）的订单 ID，判定与 `OrderCommercialSnapshot v1` 的查找相同（有效授权、报价在数据范围之内），在 TRD 的一条语句里以 TRD 的 executor 计算、不加锁。STL 先不记审计地查一次 `stl.read`（没有它就不去问 TRD），然后在审计的读取之前问 TRD 要这个集合，把它放进自己的查询（“全部”时没有订单条件，否则 `order_id = ANY`），是普通的按键翻页。**调用者读不到的订单的结果从不被读、被数或写进游标。** TRD 明确拒绝调用者时答空页；STL 的端口不给这个集合、或问不到 TRD 时读取失败，不退回逐行判定。Context Map 的 R32（TRD→STL）在 `OrderCommercialSnapshot v1` 旁登记了这个查找；STL 不再用 `OrderSightLookups`（R19 上给 PUR 的那个）。白名单只改了表头的哈希。

**有了 200 响应 schema 的已有读取**（回答没有变，个别多了成员，见下）：CNX 的 `export_licenses/{id}`、`shipments/{id}/export_license`、`purchase_invoices/{id}`、`tax_refund_cases/{id}`、`tax_openings/{id}`、`regulations/{id}/trade_compliance`、`programme_lists/{id}/trade_compliance`（后两条还写明了它们本来就接受的 `revision`、`version`）；PTY 的 `parties/{id}/screening` 与 `screenings/due`（写明 `at`）；STL 的 `credit_decisions/{id}` 与 `orders/{id}/result`。现在 STL、CNX、PTY 各只剩一条读取没有 schema：`order_accounts/{id}/payment_plan_reviews`、`certificates/{id}/applicability`、`parties/{id}/trading_profile`。档案单元对照 `main` `d29b41a` 按 JSON 比较过 OpenAPI：620 条路径变为 627 条，多了 7 条，改了 15 条（CNX 与 PTY 13 条，STL 2 条），没有删掉的，组件不变。响应 schema 的生成规则（7.2）多一条：按对象的列表读取，所有者成员不是 ID 时写明它的格式（`memberOwnerFormats`；现在只有 `screenings/due` 的 `at`，`date-time`）。

**对已有调用者的变化**（只在 CNX；找到的调用者只有传输层与测试，工作台只调用采购发票的按 ID 读取）：

1. 四条列表不带查询时给前 **50** 个与 `next`，不是全部。
2. 顺序是最后**改动**倒序（`updated_at`，再按 ID 倒序），期初退税材料是记录时间倒序；以前是许可证按登记、采购发票按导入、退税案按开立倒序（再按 ID 正序），期初材料按截止时刻**正序**。
3. 空列表是 `{"ok": true}`，没有列表成员；以前是 `"licenses": []` 等。有项时成员名不变。
4. 查询参数受检：未知、重复或空的参数、1—200 之外的 `limit`、不能解析的查询串在传输层答 422 `SCHEMA_INVALID`、不记审计；CNX 拒绝的过滤值、`after` 或 `limit` 在它的成员上答 `SCHEMA_INVALID` 并记入审计（以前什么查询都被忽略）。
5. 项多了成员，没有删掉的；**唯一改名的是采购发票的 `supplier_name`，现在是 `supplier.name`**。许可证一项多了 `currency`（带 `minor_units`），退税案一项的 `amounts` 多了 `minor_units`；`GET /cnx/tax_refund_cases/{id}` 的 `amounts.minor_units` 与 `results[].minor_units` 也是新加的（只在写明币种时给出，没有金额的案子回答照旧）。
6. 每页是单独的一次读取，不再是一张快照：两页之间改动的对象移到前面，这一遍可能错过它。
7. 契约不再给这四条列表写 404。
8. 进程内：`Licenses`、`Invoices`、`TaxCases`、`TaxOpenings` 换成返回一页的 `ListLicenses`、`ListInvoices`、`ListTaxCases`、`ListTaxOpenings`；`LicenseSummary` 与 `InvoiceSummary` 删去。

STL 没有已有的回答改变：两条按 ID 读取只是多了 schema。

**迁移**：`cnx/000013`（合规检查、许可证、采购发票、退税案、期初退税材料五张表上的六个索引，退税案多一个按订单的）与 `stl/000014`（额度申请、占用、信用决定、经营结果、经营结果快照五张表上的六个索引，占用多一个按订单的，快照一个按关闭时间的）。**运维须知：两个文件只建索引，用的是 `CREATE INDEX`（不是 `CONCURRENTLY`）；一个文件在一个事务里执行，所以它涉及的表要到它的索引全部建完、文件提交才能写，那段时间这些表的写都等着，读不受影响。不改列，授权文件没有变。** `stl/000014` 在单元里原地改过两次（加了按关闭时间的索引；评审之后去掉客户信用根上的索引、改了经营结果索引的表达式），只有代码单元的容器应用过早先的版本；主导者在合并后的树上的容器应用的是最终版本，事后删除；演示库在 `d29b41a`，没有迁移到这些分支。

**评审**：两个单元各由一个独立代理只读评审（不是人的评审）。

- `ui-reads-c`（`b2afeab`）：没有正确性或可见性缺陷。四个低级问题都改了：许可证、合规检查、期初材料的列表每项一次查询（1＋N）→ 一页固定几条语句（`d679c2f`；200 项一页时合规检查 202 → 3 条、许可证 201 → 2 条、期初材料 401 → 5 条；约 3,000 行、首页 200 项、读 7 次的中位数：96 → 26 ms、90 → 9 ms、79 → 6 ms，客户端与数据库在同一台主机上）；许可证有效期的边界没有测（`c590cf8`，从起点前 1 微秒到终点，六个变异都被抓住）；`*_minor` 旁边没有最小单位（`29e081a`，它让三个已有测试失败——没有金额的案子答成 `{"minor_units": 0}`——在 `550649c` 里只在写明币种时给出）；号码过滤的措辞（可能有几个签发机关）。交接没有记载对这一修改轮的再评审。
- `ui-reads-d`（`0efdae5`）：**中**——`order_result.list` 在 SQL 之后才判定 TRD 的可见性；带过滤的扫描到了 `listquery.ScanRows` 的界限时，游标点名一个调用者读不到的订单的结果（评审者用探查证明），短页加 `next` 还透露有几百条读不到的结果。**低**——客户信用的一项与列表的顺序透露同事的信用命令的时刻（根的 `updated_at` 随每一条信用命令改动）。主导者的决定：TRD 发布上面的集合，STL 在 SQL 里过滤，没有它就失败；客户信用列表去掉这些时刻、按最新额度版本的发布排序，经营结果的 `updated_at` 只给复核过的结果。在 `01c5797`（TRD）与 `627c261`（STL）里改了；**再评审**认为修正正确、没有泄露，找到一处测试缺口（把排序键改回 `updated_at` 两个测试仍通过），在 `174507e` 里补上（只有测试）。

**仍开着**：

- TRD 的可读订单集合每一页都重算，走顺序扫描：10 万张订单时每页 26—27 ms，因为报价的所有人上没有索引（以后的 TRD 迁移可以加，或在一次翻阅的几页之间缓存）；客户信用列表每页给公司的全部客户排序，2 万个客户约 10 ms（排序跨两张表，没有索引能用）。
- CNX 按不是列的值过滤（发票 JSON 事实里的供应商与开票日、检查最新评估的结论与法规、退税案的税期、许可证的状态与有效期）与每个 `q` 要走公司的列表索引、逐行判定；没有加表达式或部分索引，也没有在大数据上量过。STL 的本人范围不走索引（20 万占用里 100 行时 20 ms），与每条列表一样。
- 还没有 schema 的读取：STL 的付款计划复核、CNX 的证书适用性、PTY 的交易档案。三条按对象的合规与筛查列表（按法规、按名单、到期筛查）仍不分页，一条法规的 clear 结论没有上限。
- 页面还显示不了的（没有读取给出）：名字（对方、订单、SKU、法规都只给 ID）；跨主体的筛查结论列表（PTY 没有，要做是 PTY 自己的一条新列表）；发票逐个匹配的状态与逐行凭证余额、退税案的两个差额（只在详情）；期初材料只能按确切的截止时刻过滤；合规检查不能按现在的状态（`expired`、`list_updated`）或是否要许可证过滤，许可证不能按持证人或最终用户过滤（持证人用 `q`）；客户的敞口、已用与可用（只在详情，每个客户读一次）、按推出的状态（`expired`）过滤；订单损益的实时数字与关闭条件、没有结果行的订单、订单的客户与按客户过滤、“已重开”的过滤；信用对象与经营结果没有单据号；排序不能选。

门禁与证据见 [33_UI_COMPLIANCE_CREDIT_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/33_UI_COMPLIANCE_CREDIT_READS_EVIDENCE/README.md)。这些读取随拉取请求 #41 于 2026-12-21T12:46:03Z 进入 `main`（合并提交 `84718eb`）。

### 7.5 报价列表说明生效修订是否过期（2026-12-21，档案 V1.33；本机分支 `ui/quote-list-expiry` 的 `f1bd94e`，写入时不在 `main`）

负责人 2026-12-21 先说“好，给过期报价加上‘已过期’标记”（只改前端的报价详情页，用 quote.ready），再说“好，把报价列表也加上‘已过期’标记”。`quote.get` 只给有效期终点，是否过期原来只有 `quote.ready` 逐份回答；列表里没有有效期。

`GET /trd/quotes`（`trd.quote.list`）多了三个成员，已有的成员、过滤、顺序、翻页、权限与看见的规则都没有变：

| 成员 | 在哪里 | 含义 |
|---|---|---|
| `checked_at` | 页 | 判定有效期的时刻（服务端的时钟） |
| `active_expires_at` | 项 | 生效中的修订（`active_revision`）封存的有效期终点；没有生效修订时不出现 |
| `active_expired` | 项 | `checked_at` ≥ `active_expires_at`，与 `quote.ready` 给出 `QUOTE_EXPIRED` 的规则相同；没有生效修订时是 `false` |

- 说的是**生效中的**修订，不是最新的：一份报价的 `status` 可以是后来的草稿的 `working`，而生效中的第 1 版已过期。
- 已转成订单的报价过了有效期同样是 `true`；及时的接受与已成立的订单不受影响（TRD-INV-017）。
- 过期不是存下的状态，没有状态迁移，也没有命令因此改变。
- 没有迁移：有效期终点本来就是 `quote_revision` 的列。
- 测试：`TestQuoteListSaysWhetherTheActiveRevisionExpired`（到期前后、过期后另有草稿、仍有效、没有生效修订，并与 `quote.ready` 对照）。

**只看已过期**（2026-12-22，档案 V1.34；本机分支 `ui/quote-list-expired-filter` 的 `af23e91`，写入时不在 `main`）。负责人 2026-12-22：“给报价列表加上只看已过期的筛选”。`?active_expired=true` 只留 `active_expired` 为真的报价，在查询里按同一个 `checked_at` 判定，所以过滤与每一项说的一致，翻页也不会因过滤而出现短页。它与状态（最新修订的）、客户、询价、awaiting_response 和看见的规则同时起作用；true 以外的值答 422；每一页按自己的时刻判定；没有迁移、命令、权限或状态的变化。`status` 是最新修订的：`status=working&active_expired=true` 是生效修订已过期、又另有草稿的报价。上面的测试同时覆盖它（翻页、与状态和 `awaiting_response` 合用、看不见的不出现）。

上面的有效期三个成员已随拉取请求 #42 于 2026-12-22T05:05:06Z 进入 `main`（合并提交 `093df72`）。

**仍开着**：已冻结、待审核的修订过了有效期，列表与 `quote.ready` 都不说，提交审核与审核决定时才拒绝（`QUOTE_EXPIRED`）。没有独立评审。门禁与证据见 [34_QUOTE_LIST_EXPIRY_EVIDENCE](../09_IMPLEMENTATION_PLAN/34_QUOTE_LIST_EXPIRY_EVIDENCE/README.md) 与 [35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE](../09_IMPLEMENTATION_PLAN/35_QUOTE_LIST_EXPIRED_FILTER_EVIDENCE/README.md)。只看已过期的过滤随拉取请求 #44（头提交 7c4cdd3，32 项检查全部成功）于 2026-12-22T05:45:46Z 进入 main（合并提交 d6d16d8，推送运行 50983896618 成功，16 项作业）。

### 7.6 出运单证的读取（2026-12-22，档案 V1.35；本机分支 `ful/document-set-reads` 的 `851d9ee`，写入时不在 `main`）

负责人 2026-12-22 同意的方案：“好，按方案做，看得到出运单就看得到单证”。此前从出运单找不到它的单证集，四条读取没有响应 schema，而且只有单证集自己的责任人与团队读得到。

| 读取 | 变化 |
|---|---|
| `GET /ful/document_sets`（`ful.shipment_document_set.list`，权限 `ful.read`，记审计） | 新。过滤 `status`（draft、issued）、`shipment_id`、`order_id`、`customer_id`、`number`（任一单证的号）、`q`、`from`、`until`；`after`、`limit` 翻页。每项：单证集、出运单（号与状态）、订单与修订、客户、`documents`（每类现行的版本：草稿与已签发的，种类、版本、状态、号、时间）、`issue_count`、责任人、建立 |
| `GET /ful/document_sets/{id}` | 200 响应 schema。视图多了 `status`、`shipment_number`、`shipment_status`、`customer_id`，每个版本多了 `bill_of_lading` 与 `certificate`（登记的外部单证写了什么） |
| `GET /ful/document_sets/{id}/insurance` | 200 响应 schema |
| `GET /ful/document_sets/{id}/documents/{kind}/versions/{version}/{language}` | 200 响应 schema；`content` 是渲染正文的字节（Base64，`contentEncoding`），每次读取核对 SHA-256 |
| `GET /evd/files/{id}` | 200 响应 schema |

- **谁看得到**：看得到出运单（或单证集）的人都读得到它的单证集、渲染正文与保险；命令的范围没有变，仍是单证集自己的责任人与团队；EVD 文件仍按 EVD 自己的规则。列表按同一条规则在查询里过滤，所以列表从不给出按 ID 读不到的单证集。
- 列表按建立时间排，不说有没有差异（差异在读单证集时由服务端当场核对）；没有迁移、命令、权限或状态的变化。
- 测试：`TestDocumentSetsAreSeenWithTheirShipment`（跟单、单证与无关的人；列表与三条读取一致；命令仍被拒绝）、`TestDocumentSetReadsAnswerWhatTheirSchemasSay`。

**仍开着**：正文是纯文本，没有 PDF 版式。没有独立评审。门禁与证据见 [36_SHIPMENT_DOCUMENT_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/36_SHIPMENT_DOCUMENT_READS_EVIDENCE/README.md)。出运单证的读取随拉取请求 #45（头提交 7b5b5f0，32 项检查全部成功）于 2026-12-22T06:43:17Z 进入 main（合并提交 1b1b7db，推送运行 50992983848 成功，16 项作业）。

### 7.7 待审批事项的读取（2026-12-22，档案 V1.36；`ff33eab`，随拉取请求 #46 在 `main`）

负责人 2026-12-22 同意的方案：“好，先把待审批列表做全，审批按钮下一轮再加”。此前只有报价、订单、采购承诺、信用例外、额度申请、贷项通知和索赔有列表能找到等人决定的，其中报价、订单说不出谁提交、等了多久。

| 读取 | 变化 |
|---|---|
| `GET /trd/order_amendments`（`trd.order_amendment.list`，`trd.read`，审计名 `order.amendment.list`） | 新。过滤 `status`（待决定的是 `pending_approval`）、`order_id`、`number`。变更编号只在订单内唯一。`stale`：订单已有比它所依据的更新的修订 |
| `GET /pur/purchase_commitment_changes`（`pur.purchase_commitment_change.page`，`pur.read`，`purchase.commitment.change.list`） | 新。过滤 `status`（`draft`）、`commitment_id`、`supplier_id`、`order_id`、`number` |
| `GET /pur/purchase_commitment_dispositions`（`pur.purchase_commitment_disposition.page`，`pur.read`，`purchase.commitment.disposition.list`） | 新。过滤 `status`（`requested`）、`commitment_id`、`order_id` |
| `GET /ful/commercial_releases`（`ful.commercial_release.page`，`ful.read`，`commercial_release.list`） | 新。过滤 `status`、`scope`、`shipment_id`、`order_id`、`payment_blocked=true`。`payment` 给出 STL 的原因、未付的阶段、币种与差额；只有 `stage_unpaid` 能批例外，没有账户等原因不能 |
| `GET /cst/cost_bom_substitutions`（`cst.cost_bom_substitution.list`，`cst.read`，`cost_bom.substitution.list`） | 新。跨成本 BOM。过滤 `status`（`requested`）、`bom_id` |
| `GET /trd/quotes`、`GET /trd/orders` | 每项多了 `awaiting_decision`：审核、提交人、提交时间、`caller_involved`；报价另有 `margin_exception_required` 与 `exception_only`（已批准，只差毛利例外），并可用 `awaiting_decision=true` 过滤 |
| `GET /pur/purchase_commitments` | 每项多了 `requested_by` 与 `caller_involved` |
| `GET /auth/permissions`（`auth.permission.list`，任何有效授权） | 新。调用者本人的权限、数据范围与团队；不收参数，问不到别人；没有有效授权是 PERMISSION_DENIED；不记审计 |

- **`caller_involved`**：caller_involved 说调用者参与过这件事，决定命令会因独立性拒绝；能不能批仍由决定命令当时判定。受限条目不给这一项。
- **排序**不变，最近的在前；要“等得最久的在前”由读的人读完再排。
- 可见范围没有放宽，每个列表和它按 ID 的读取同一条规则；没有迁移、命令、权限或状态的变化。采购的两个列表读不到订单的条目只有编号、责任人与时间，有过滤时不返回。
- 测试：`TestQuotesSayWhatWaitsForADecision`、`TestOrdersAndAmendmentsSayWhatWaitsForADecision`、`TestCommitmentChangesAndDispositionsFollowTheirCommitment`、`TestReleasesBlockedByThePaymentConditionAreListed`、`TestSubstitutionsAreListedAcrossCostBOMs`、`TestOwnPermissionsAreTheCallersAlone`、`TestOwnPermissionsRoute`。

**仍开着**：信用例外与额度申请的列表说不出调用者的审批档位够不够。没有独立评审。门禁与证据见 [37_PENDING_APPROVAL_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/37_PENDING_APPROVAL_READS_EVIDENCE/README.md)。它随拉取请求 #46（头提交 eed4155，32 项检查全部成功）于 2026-12-22T08:09:12Z 进入 main（合并提交 5a22e53；推送运行 51007399380 失败，16 项作业成功 14 项：竞态作业里 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 失败，汇总作业随之失败）；那次失败的原因与改正见 [38_PENDING_APPROVAL_READS_MAIN_EVIDENCE](../09_IMPLEMENTATION_PLAN/38_PENDING_APPROVAL_READS_MAIN_EVIDENCE/README.md)。

### 7.8 采购条款的列表（2026-12-22，档案 V1.38；`03ee11f`，随拉取请求 #49 在 `main`）

负责人 2026-12-22 的话：“然后给采购条款加列表接口”。此前采购条款只有按 ID 的读取，没有列表，页面列不出来供人选。

| 读取 | 变化 |
|---|---|
| `GET /sup/purchase_terms`（`sup.purchase_terms.list`，`sup.read`，审计名 `purchase_terms.list`） | 新。过滤 `supplier_id`、`status`（最新修订的：`draft`、`active`、`superseded`、`retired`、`discarded`），分页 `after`、`limit`。每项：最新修订号与状态、现行修订 `active_revision`（没有为 0）、供应商、来源报盘及其修订、`validity_mode` 与有效期、行数、责任人 |
| `GET /sup/purchase_terms/{id}` | 回答没有变；200 响应有了 schema |

- 状态、供应商、来源、有效期和行数都是最新修订的；条款正在改版时状态是 `draft`，`active_revision` 仍指现行的那一版。草稿还没写的内容为空。
- 列表不给价格，也不判断来源报盘现在是否还现行；随来源报盘有效的条款（`dependent_validity`）能不能用，由使用它的命令当时判定。
- 可见范围没有放宽，列表和按 ID 的读取同一条规则；没有迁移、命令、权限或状态的变化。
- 测试：`TestPurchaseTermsListFollowsTheLatestRevisionAndTheDataScope`；按 ID 的读取的响应核对在 `internal/bootstrap/read_schema_integration_test.go`。

**门禁**：代码 03ee11f 上 make check 0；集成 1096 个 bootstrap 测试（281＋270＋265＋280）与 222 个包退出 0（四个分片，墙钟 14m04s）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。它随拉取请求 #49（头提交 03ee11f，32 项检查全部成功）于 2026-12-22T10:28:16Z 进入 main（合并提交 234b62b，推送运行 51034181209 成功，16 项作业）。证据见 [39_PURCHASE_TERMS_LIST_EVIDENCE](../09_IMPLEMENTATION_PLAN/39_PURCHASE_TERMS_LIST_EVIDENCE/README.md)。

{{ec_queries}}

## 08 Go 进程内契约示意 {#s8}

以下是 TRD 上下文 api 包的候选形态，用于说明 C1 规则：api 只暴露命令、回执、引用与错误类别，不以别名、嵌入或返回值暴露内部领域类型。

```go
// internal/contexts/trd/api/commands.go —— 候选示意，尚未实现
package api

import "context"

// Source 是 TRD 发布事件的来源标识。
const Source = "idp-brant.trd"

type ActivateQuote struct {
	CommandID           string
	QuoteID             string
	BusinessRevision    int
	BusinessHash        string
	ExpectedRootVersion int64
}

type PrepareOrder struct {
	CommandID    string
	QuoteID      string
	AcceptanceID string
	Slot         string // 首批仅 "full_v1"
}

type Receipt struct {
	ActionID    string
	ObjectID    string
	RootVersion int64
	Replayed    bool
}

type Commands interface {
	ActivateQuote(ctx context.Context, cmd ActivateQuote) (Receipt, error)
	PrepareOrder(ctx context.Context, cmd PrepareOrder) (Receipt, error)
}
```

```go
// internal/contexts/trd/api/errors.go —— 候选示意
package api

type Category string

const (
	CategoryInvalid   Category = "invalid"   // 结构或业务校验
	CategoryForbidden Category = "forbidden" // 授权拒绝或不存在（防泄露）
	CategoryConflict  Category = "conflict"  // CAS、幂等、名额、对象控制
	CategoryRejected  Category = "rejected"  // 状态、资格或规则拒绝
)

type Rejection struct {
	Code     string // 例如 ROOT_CONVERSION_LOCKED
	Category Category
	Fields   []FieldError
}
```

## 09 Python 候选契约原件 {#s9}

下列文件是收录自 Python V0.50 的冻结参考副本，来自 brant_core/contracts、brant_core/costing_engine/contracts 与 t03_candidate/contracts。它们包含 brant.trade-core、brant.foundation、brant.costing、brant.quotation 的候选 Schema、映射文件与参考 SQL，是 Go 契约设计的输入；其中多版本映射文件（如 authority-control-mapping v0.12—v0.27）在 Go 中须收敛为单一事实源（C2）。

{{ec_legacy}}

## 10 兼容与版本策略 {#s10}

- 契约版本与产品范围版本、软件包版本、证据版本分别管理；契约主版本变更须列出受影响的上下文与消费者。
- 新增可选字段为次版本；删除字段、改变语义、收紧枚举为主版本，并保留旧主版本的并行期。
- 旧记录的哈希算法版本保留用于回放；新算法不重算历史请求。
- 商业哈希的规范化须有黄金向量（字段排序、数值字面差异、数组语义、中文与换行、负例），并通过 Go 与 Python 的互操作验证后才发布。
- 契约检查进入 CI：provider 与 consumer 双向兼容测试、负向载荷拒绝、事件重放。

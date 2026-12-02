---
output: 05_TACTICAL_DDD/08_IDP_Brant_Document_Numbering_Design_V0.1.html
title: IDP Brant 单据编号设计 V0.1（平台库形成号码；规则由用户在界面里维护）
short: 单据编号设计 V0.1
kicker: IDP BRANT / 05 TACTICAL DDD / DOCUMENT NUMBERING DESIGN V0.1
doc_title: 单据编号设计 V0.1 · 平台库形成号码，POL 持有数据，规则由用户维护
doc_desc: 负责人 2026-12-02 的决定 · 每种单据的默认编号 · idp-platform-go numbering 的接入 · 用户在界面里能改什么、系统保证什么 · 各单元要建的东西与顺序
meta: 版本=V0.1; 日期=2026-12-02; 代码=分支 s7/10-platform-numbering 40c041c（不在 main）; 依据=负责人决定 2026-12-02 · IG-09 · POL-INV-005; 证据层级=E2 本机（代码单元的门禁），无远程 CI
stage: 05 · 战术 DDD
eyebrow: DOCUMENT NUMBERING
search: 搜索单据、类型代码、前缀、令牌、ADR-BR-NUM、不变量或命令
foot: Document Numbering Design V0.1 · mechanism built on a local branch, not on main · expansion and UI decided, not built · 2026-12-02
---
<span class="scope-badge">DESIGN V0.1 · MECHANISM BUILT ON BRANCH s7/10-platform-numbering (40c041c), NOT ON MAIN, UNDER REVIEW · ALL DOCUMENTS AND THE UI PAGE: DECIDED, NOT BUILT · 2026-12-02</span>

<h2>每一种业务单据都有正式编号：号码由平台库形成，规则由公司自己在界面里维护</h2>

<p class="lede">2026-12-02 负责人决定：所有业务单据的编号都用公司平台库 <code>go.idp.xyz/idp-platform-go</code> 的 numbering，并且编号规则由用户在界面里自己定义和维护。本文件把这两项决定、主导者受委托拟定的逐单据方案、已经建成的机制和还要建的东西写在一处。</p>

::: cover
- 谁定的 | **负责人的决定有两项**：全部业务单据用平台库的 numbering（含今天还没有编号的单据）；规则由用户在界面里维护。原则、逐单据的表、不编号的清单与界面的不变量由**主导者受负责人委托拟定**，负责人看过之后要求落成文档，没有提出异议。原话见第 01 章。
- 现在到哪一步 | **已建成**：已有编号的类型改由平台库形成号码（分支 `s7/10-platform-numbering`，提交 `40c041c`，基于 `main` `3361089`；写本文件时没有推送、不在 `main`，独立评审进行中）。**已定、未建**：其余 21 类单据的编号、配套工作、工作台的“单据编号”页面。**不提供**：财年重置与加扰流水，理由见第 03 章。
- 读法 | 每张表都有一栏状态，只有三种：已建成（在哪个分支）、已定未建、不提供。第 02 章表里的前缀、位宽与重置周期是**默认值，公司可以在界面里改**，不是写死的规则。
:::

{{num_kpis}}

## 01 负责人的决定与被推翻的旧结论 {#s1}

{{num_words}}

**被推翻的是什么。** 集成门禁 `IG-09`（编号服务：POL 或 idp-platform-go）在 S4 按负责人决定 E-9（S4 执行报告的 `S4-D21`）“以 POL 编号关闭；idp-platform-go 编号服务没有接入”。那时号码由 POL 自己的领域代码拼成（前缀、年份、流水）。2026-12-02 的决定把形成号码这件事交给平台库；POL 的发号命令 `number.issue`、发号记录与配置发布规则不变。

**没有被推翻的。** `IG-09` 要求的原子分配、幂等与号段不回收仍由 POL 的计数行与发号记录保证，`main` 上的 CI 证据是这一部分的。

### 本文件的四项裁决

{{num_adrs}}

这四项写在本文件里，没有登记进 10 阶段的 ADR 登记表：那张表的每一项都要有一条模拟评审记录，而这里没有做过任何评审（代码的独立评审正在进行，那是另一回事）。战术模型 `DocumentNumberSequence` 备注里“若采用 idp-platform-go 编号能力……待 ADR”所等的就是 `ADR-BR-NUM-001`。

## 02 每种单据的编号（默认值，公司可在界面里改） {#s2}

> [!warn] 这张表是默认值
> 前缀、位宽与重置周期是系统预置的**默认值**。负责人的要求是编号规则由用户在界面里自己定义和维护（第 05 章）：一家公司可以把 `QT` 换成自己的前缀、把按年换成按月、加校验位。不能改的只有第 05 章的不变量，例如哪个命令取号。表里“默认的样子”一栏的位宽 N 与分隔符还没有定，随“标准编号方案”（第 06 章配套工作 3）一起定。

### 2.1 原则

{{num_principles}}

### 2.2 逐单据的表

{{num_types}}

合计 {{=numTypes}} 种单据：{{=numIssued}} 种今天已经在取号；{{=numToBuild}} 种待建，其中 `rfq` 与 `order` 两个类型代码已经登记，另外 {{=numNew}} 个类型代码要新登记。主导者的方案文件里写“共 27 种”，按这张表数是 {{=numTypes}} 种。

### 2.3 不编号的，与留到以后的

{{num_not_numbered}}

## 03 机制：平台库形成号码，POL 持有数据 {#s3}

这一章说的都**已建成**，在分支 `s7/10-platform-numbering` 的提交 `40c041c`，写本文件时不在 `main`。

### 3.1 分工

平台库给出四样东西：模板的校验（`numbering.Parse`、`NewRegistry`）、计数属于哪个周期（`Template.PeriodKey`）、重置周期（`Template.Granularity`）、号码与校验位的渲染（`Assigner.Assign`）。POL 自己不再有任何拼号码的代码。

{{num_pol_keeps}}

### 3.2 `number_sequence` 的两种写法

{{num_shapes}}

### 3.3 模板里的令牌：接受的与不提供的

{{num_tokens}}

### 3.4 数据与契约上变了什么

- 迁移 `pol/000010`：计数与发号记录的 `year`（整数）原地变成 `period`（文本，平台库的周期键：`2026`、`2026Q4`、`202612`、`20261202`，不重置时为空）。只改类型与列名，没有 `UPDATE`；已发的号、正在用的计数、已发布的修订都不变，2026 年数到 9 的计数就是周期 `2026` 数到 9。
- 计数的身份由（租户、公司、单据类型、年）变成（租户、公司、单据类型、周期）。同一单据类型的多个序列共用同一周期的计数，和以前共用同一年的计数一样。
- 单据类型的封闭名单从数据库的 `CHECK` 里移到 `internal/contexts/pol/api/api.go` 的 `documentTypes`；数据库只约束类型代码的形式。**以后登记一个新类型只改这一处。**
- 事件 `idp-brant.pol.document_number_issued.v1` 保留 `year`，增加 `period`。
- `NumberIssue v1`（命令、回执、权限、拒绝码）没有变；TRD、PUR、FUL 没有一个文件改动。没有新增错误码：模板被拒是 `TEMPLATE_INVALID`（`/args/data/template`），`reset` 或 `check_algorithm` 不对是 `INVALID_KNOWN_VALUE`。
- Q01 的工具清单与五个钉住值没有动。

### 3.5 它是怎么验证的

代码单元在自己的容器里执行、写在它的报告里的结果（档案单元没有重跑；没有推送，所以没有 GitHub Actions 运行）：

{{num_gates}}

其中证明“旧号不变”的两项：2,430 个由改动前的代码写出的号码向量，平台库逐字节形成同样的号；一份由改动前的代码写入、原样导出的数据库（3 个序列、13 个号）经迁移后，13 个号按业务引用都找得回，下一个号接着发。记录在 [20_S7_NUMBERING_EVIDENCE](../09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE/README.md)。

## 04 平台库的问题（要反馈给维护者） {#s4}

版本 v0.1.0-rc.1；Brant 没有复制也没有修改它。第 1 项是缺陷，Brant 因此不提供财年重置；其余是缺失或宽松，由 POL 的规则补上，补在哪里见第 03 章。

{{num_library}}

## 05 由用户在界面里定义和维护 {#s5}

这一章是负责人的要求（原话第 5 句）；清单与页面的做法由主导者拟定。**都还没有建。**

### 5.1 能改的与不能改的

{{num_ui_rules}}

### 5.2 工作台“单据编号”页面要做到的

页面放在工作台的“设置”组里（那里的“基础配置”现在是待建项）。

{{num_ui_page}}

### 5.3 页面需要的读取与命令

{{num_ui_backend}}

## 06 给开发者：每种单据要建什么、配套工作与顺序 {#s6}

### 6.1 逐单据

现在七种已登记的类型是这样取号的：命令带一个 `sequence_ref`；处理器在 `Prepare` 里，先做完自己的检查（被拒绝的请求不占号），在自己的事务之前调用 `IssueNumber`，幂等键由命令名与命令的键算出，业务引用是单据自己的标识；事务里把号码连同序列修订存下，并用 ConfigGuard v1 复查修订。下游回滚，号码仍然留给那个业务引用。新接入的单据照这个做法。

“现在有什么”“要建什么”两栏来自代码单元对代码的只读调查（它核对了命令名、允许清单、角色与各处理器有没有 `Prepare`）；岗位两栏由构建器对照岗位模板文件校验。

{{num_dev}}

每个单元共同要做的：在 `pol/api/api.go` 登记类型（一个常量、`documentTypes` 里一项）；命令加可选的 `sequence_ref`（已有存量键的命令用 `omitempty`，保持请求哈希）；号码列与唯一性规则；本上下文目录里的迁移，写入方式是 UPDATE 的还要在 `deploy/postgres/10_app_grants.sql` 加列授权；读取与列表视图；重新生成 OpenAPI。

### 6.2 配套工作

{{num_companion}}

### 6.3 顺序

{{num_steps}}

每批做完，工作台的列表与详情页同步显示正式编号。这些工作在实施总计划里是 `S7-10`（第 0 批）、`S7-11`（第 1 批）与 `S7-12`（第 2 至 5 批），见[实施总计划的 S7 一节](../09_IMPLEMENTATION_PLAN/01_IDP_Brant_Implementation_Master_Plan_Go_V0.1.html#s9b)。

## 07 证据与关联 {#s7}

- 机制的代码与测试：分支 `s7/10-platform-numbering`，三个提交 `81bd4db`、`d2c9b64`、`40c041c`；本机门禁与源码快照见 [20_S7_NUMBERING_EVIDENCE](../09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE/README.md)。
- 旧结论所在：[S4 执行报告](../09_IMPLEMENTATION_PLAN/10_IDP_Brant_S4_Execution_Report_V0.1.html)的 `IG-09` 一行与 `S4-D21`；[迁移就绪度](../08_ENGINEERING_READINESS/01_IDP_Brant_Go_Migration_Readiness_V0.1.html)的集成门禁表。
- 规则所在：战术模型的 `POL-AGG-DocumentNumberSequence` 与 `POL-INV-005`（[战术 DDD](01_IDP_Brant_DDD_Domain_Design_Master_V0.1.html)）；`ADR-BR-IMP-001` 的平台复用一条（[12 阶段](../12_GO_FIRST_ALIGNMENT/01_ADR_BR_IMP_001_Go_Backend_Baseline.md)）。
- 本文件的结构化数据：`00_START_HERE/tools/data/document_numbering_design.json`；构建器校验其中的类型登记、命令与岗位同代码和设计源一致。

---
output: 05_TACTICAL_DDD/08_IDP_Brant_Document_Numbering_Design_V0.1.html
title: IDP Brant 单据编号设计 V0.1（平台库形成号码；规则由用户在界面里维护）
short: 单据编号设计 V0.1
kicker: IDP BRANT / 05 TACTICAL DDD / DOCUMENT NUMBERING DESIGN V0.1
doc_title: 单据编号设计 V0.1 · 平台库形成号码，POL 持有数据，规则由用户维护
doc_desc: 负责人 2026-12-02 的决定 · 每种单据的默认编号 · idp-platform-go numbering 的接入 · 用户在界面里能改什么、系统保证什么 · 各单元要建的东西与顺序
meta: 版本=V0.1; 日期=2026-12-02; 代码=机制在 main d5d9eec（#28）；编号页面的后端在本机分支 s7/11-numbering-config 7ce1556（不在 main）; 依据=负责人决定 2026-12-02 · IG-09 · POL-INV-005; 证据层级=机制有远程 CI；页面后端 E2 本机
stage: 05 · 战术 DDD
eyebrow: DOCUMENT NUMBERING
search: 搜索单据、类型代码、前缀、令牌、ADR-BR-NUM、不变量或命令
foot: Document Numbering Design V0.1 · mechanism on main (pull request #28) · backend of the numbering page built on a local branch, not on main · numbering the other documents decided, not built · 2026-12-02
---
<span class="scope-badge">DESIGN V0.1 · MECHANISM ON MAIN (PULL REQUEST #28) · BACKEND OF THE NUMBERING PAGE BUILT ON BRANCH s7/11-numbering-config (7ce1556), NOT ON MAIN · THE PAGE ITSELF BEING BUILT ELSEWHERE · NUMBERING THE OTHER 21 DOCUMENTS: DECIDED, NOT BUILT · 2026-12-02</span>

<h2>每一种业务单据都有正式编号：号码由平台库形成，规则由公司自己在界面里维护</h2>

<p class="lede">2026-12-02 负责人决定：所有业务单据的编号都用公司平台库 <code>go.idp.xyz/idp-platform-go</code> 的 numbering，并且编号规则由用户在界面里自己定义和维护。本文件把这两项决定、主导者受委托拟定的逐单据方案、已经建成的机制和还要建的东西写在一处。</p>

::: cover
- 谁定的 | **负责人的决定有两项**：全部业务单据用平台库的 numbering（含今天还没有编号的单据）；规则由用户在界面里维护。原则、逐单据的表、不编号的清单与界面的不变量由**主导者受负责人委托拟定**，负责人看过之后要求落成文档，没有提出异议。原话见第 01 章。
- 现在到哪一步 | **在 `main`**：号码由平台库形成，会形成同样号码的两份规则不予发布（拉取请求 #28，2026-12-02T10:52:18Z 合并为 `d5d9eec`，推送运行 46865538217 成功；合并前经一个独立代理只读评审，不是人的评审）。**已建成于本机分支，不在 `main`**：工作台“单据编号”页面需要的后端——单据类型目录、规则预览、计数与已发号码的读取、标准方案、五个岗位的取号权限、`config.lookup` 给出单据类型（分支 `s7/11-numbering-config`，提交 `7ce1556`，基于 `main` `d5d9eec`，没有推送）。**在建，不是本档案的证据**：页面本身，在前端仓库里。**已定、未建**：其余 21 类单据在各自的命令上取号（`S7-12`）。**不提供**：财年重置与加扰流水，理由见第 03 章。
- 读法 | 每张表都有一栏状态，只有四种：已建成在 `main`、已建成于本机分支（不在 `main`）、已定未建、不提供。第 02 章表里的前缀、位宽与重置周期是**默认值，公司可以在界面里改**，不是写死的规则。
:::

{{num_kpis}}

## 01 负责人的决定与被推翻的旧结论 {#s1}

{{num_words}}

**被推翻的是什么。** 集成门禁 `IG-09`（编号服务：POL 或 idp-platform-go）在 S4 按负责人决定 E-9（S4 执行报告的 `S4-D21`）“以 POL 编号关闭；idp-platform-go 编号服务没有接入”。那时号码由 POL 自己的领域代码拼成（前缀、年份、流水）。2026-12-02 的决定把形成号码这件事交给平台库；POL 的发号命令 `number.issue`、发号记录与配置发布规则不变。

**没有被推翻的。** `IG-09` 要求的原子分配、幂等与号段不回收仍由 POL 的计数行与发号记录保证，`main` 上的 CI 证据是这一部分的。

### 本文件的五项裁决

{{num_adrs}}

这五项写在本文件里，不登记进 10 阶段的 ADR 登记表（主导者 2026-12-02 确认，做法同服装插件设计文件的 `ADR-BR-EXT-*`）：那张表的每一项都要有一条模拟评审记录，这里没有。战术模型 `DocumentNumberSequence` 备注里“若采用 idp-platform-go 编号能力……待 ADR”所等的就是 `ADR-BR-NUM-001`。

## 02 每种单据的编号（默认值，公司可在界面里改） {#s2}

> [!warn] 这张表是默认值
> 前缀、位宽与重置周期是系统预置的**默认值**。负责人的要求是编号规则由用户在界面里自己定义和维护（第 05 章）：一家公司可以把 `QT` 换成自己的前缀、把按年换成按月、加校验位。不能改的只有第 05 章的不变量，例如哪个命令取号。默认模板由主导者定（2026-12-02）：按年的单据是 `前缀-{yyyy}-{seq:6}`，按月的单据是 `前缀-{yyyy}{mm}-{seq:5}`，时区取公司的时区。这 26 个默认模板两两不会形成同样的号码：按第 03 章 3.4 的发布规则逐对核对过（领域函数 `config.CanCollide`，325 对，0 对相撞；平台库也逐个接受这些模板与表里的重置周期），构建器每次构建再按同样的规则比一遍。

### 2.1 原则

{{num_principles}}

### 2.2 逐单据的表

{{num_types}}

合计 {{=numTypes}} 种单据：{{=numIssued}} 种今天已经由设计指定的命令取号；{{=numToBuild}} 种的类型代码已经登记、取号待建（`S7-12`）。**类型登记了与有命令取它的号是两回事**：登记只是让公司可以为它发布编号规则；哪一种今天真的有命令取号，由单据类型目录的读取逐个说明，取自代码（第 05 章）。`order` 是一个中间情形：销售合同文件今天已经取这个类型的号，订单自己在生效时取号还没有建。主导者的方案文件里写“共 27 种”，按这张表数是 {{=numTypes}} 种。

### 2.3 不编号的，与留到以后的

{{num_not_numbered}}

## 03 机制：平台库形成号码，POL 持有数据 {#s3}

这一章说的都**已建成，在 `main`**：拉取请求 #28（头提交 `a1f4c35`，32 项检查全部成功）于 2026-12-02T10:52:18Z 合并，合并提交 `d5d9eec`，推送运行 46865538217 结论成功。

### 3.1 分工

平台库给出四样东西：模板的校验（`numbering.Parse`、`NewRegistry`）、计数属于哪个周期（`Template.PeriodKey`）、重置周期（`Template.Granularity`）、号码与校验位的渲染（`Assigner.Assign`）。POL 自己不再有任何拼号码的代码。

{{num_pol_keeps}}

### 3.2 `number_sequence` 的两种写法

{{num_shapes}}

### 3.3 模板里的令牌：接受的与不提供的

{{num_tokens}}

### 3.4 两份规则不能形成同样的号码

号码在公司内唯一，不分单据类型。两份规则如果能拼出同样的文字，后发的那张单据就拿不到号。评审指出原来的做法会让这样的序列从此发不出号；评审轮里改成了下面两条。

**发布时：会相撞的规则不予发布。** `config.publish` 一份 `number_sequence` 时，把它的号码与本公司发布过的每一份规则（现行的、已被取代的、已退役的，包括同一序列的旧修订）逐位比较：每种格式是一排位置，每个位置有它可能出现的字符（字面文字是它自己；`{yyyy}` 四位数字，`{yy}` 两位；`{mm}` 是 `[01][0-9]`；`{dd}` 是 `[0-3][0-9]`；`{q}` 是 `[1-4]`；`{seq:N}` N 位数字；`{seq36:N}` N 位 `[0-9A-Z]`；`{check}` 一位数字，mod11 时还可以是 `X`）。**两种格式的号码一样长，并且每一位上都有共同的字符，就算会相撞**，答 `409 BUSINESS_KEY_CONFLICT`，指向 `/args/data/template`（前缀＋位宽的写法指向 `/args/data/prefix`），理由里写出与哪一份规则的哪一个修订相撞；草稿留在原处。唯一的例外是同一单据类型、同一模板、同一校验位算法的两份规则：它们共用一个计数，渲染相同，不会重号（例如只改了时区的新修订）。同一公司的编号规则发布彼此排队，两份会相撞的草稿同时发布时只有一份成功。

这条规则只在发布时判定，保存草稿时不判定。

**发号时：遇到已被占用的号，取下一个空号。** 规则生效之前已经发布的、会相撞的规则仍然有效。`number.issue` 形成的号如果已经在发号记录里，就跳过这个计数值再试下一个，计数停在实际发出的那个值上。事件 `document_number_issued.v1` 在这种时候多带两个成员：`skipped_values`（跳过了几个）与 `skipped_for_sequence`（被哪一份规则占着）。一次请求最多跳过 10000 个，超过即 `BUSINESS_KEY_CONFLICT`（`/args/sequence`）；找到序列的最后一个值仍没有空号是 `SEQUENCE_EXHAUSTED`。两者都不占号。

**已有两份相撞规则的公司会遇到什么**（从 `main` 升级时唯一可能的情形是两种单据类型用了同一个前缀与位宽）：部署时什么都不变；原来每次都以 `VERSION_CONFLICT` 失败的那个序列重新发得出号，两种单据像是共用一串号码，各自跳过对方的号，每个号仍然唯一；之后任何一方发布新修订都必须换成不相撞的格式（哪怕只是想改时区），换前缀或位宽之后接着原来的计数发。

另外，`number.issue` 现在拒绝单据类型没有登记的规则（`REFERENCE_INVALID`，`/args/sequence`），在动计数之前。

### 3.5 数据与契约上变了什么

- 迁移 `pol/000010`：计数与发号记录的 `year`（整数）原地变成 `period`（文本，平台库的周期键：`2026`、`2026Q4`、`202612`、`20261202`，不重置时为空）。只改类型与列名，没有 `UPDATE`；已发的号、正在用的计数、已发布的修订都不变，2026 年数到 9 的计数就是周期 `2026` 数到 9。迁移先锁 `number_counter` 再锁 `issued_number`，与发号碰这两张表的顺序相同，所以正在进行的发号会先完成。
- 计数的身份由（租户、公司、单据类型、年）变成（租户、公司、单据类型、周期）。同一单据类型的多个序列共用同一周期的计数，和以前共用同一年的计数一样。
- 单据类型的封闭名单从数据库的 `CHECK` 里移到 `internal/contexts/pol/api/api.go` 的 `documentTypes`；数据库只约束类型代码的形式。自 `S7-11` 起登记一个类型是 `pol/api` 里的三行（常量、`documentTypes`、目录的一行），一个测试让目录与本文件的数据逐行相等；26 个类型现在都已登记（后 19 个在本机分支上）。
- 事件 `idp-brant.pol.document_number_issued.v1` 保留 `year`，增加 `period`。
- `NumberIssue v1` 的命令、回执与权限没有变；TRD、PUR、FUL 没有一个文件改动。没有新增错误码：模板被拒是 `TEMPLATE_INVALID`（`/args/data/template`），`reset` 或 `check_algorithm` 不对是 `INVALID_KNOWN_VALUE`，会相撞的规则与跳号超限是 `BUSINESS_KEY_CONFLICT`，未登记的类型是 `REFERENCE_INVALID`。
- 前缀＋位宽写法的 `config.save_draft` 的请求哈希与 `main` 上相同（评审轮修正），已发布修订的内容哈希不变。
- Q01 的工具清单与五个钉住值没有动。

> [!warn] 升级须知（给运维）：迁移 `pol/000010`
> 这是仓库里第一次给列改名。**应用这个迁移时 `brant-api` 与全部 `brant-worker` 必须停着。** 迁移之前的二进制读写 `year`，在新结构上发不出号；带着迁移的二进制读写 `period`，在旧结构上也发不出号：两者不能混用，要一起部署。迁移之后如果要把二进制退回去，只能恢复数据库。两张表在 `ACCESS EXCLUSIVE` 锁下重写。迁移工具不设 `lock_timeout`，仓库里也没有一份写明“先停服务”的部署流程，所以写在这里和迁移文件的开头。

### 3.6 它是怎么验证的

{{num_gates}}

证明“旧号不变”的两项：2,430 个由改动前的代码写出的号码向量，平台库逐字节形成同样的号；一份由改动前的代码写入、原样导出的数据（3 个序列、13 个号，两个租户三家公司）经迁移后，13 个号按业务引用都找得回，下一个号接着发。评审轮的测试证明：会相撞的规则不予发布（含同时发布的两份）；早先已相撞的规则继续发号并在事件里记下跳过的数；迁移等待正在进行的发号。合并前的本机记录在 [20_S7_NUMBERING_EVIDENCE](../09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE/README.md)，#28 与推送运行的记录在 [21_S7_NUMBERING_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/21_S7_NUMBERING_READS_EVIDENCE/README.md)。

## 04 平台库的问题（要反馈给维护者） {#s4}

版本 v0.1.0-rc.1；Brant 没有复制也没有修改它，依赖检查只允许 POL 的 `adapters/docnumber` 一个包引用它。第 1 项是缺陷，Brant 因此不提供财年重置；其余是缺失或宽松，由 POL 的规则补上，补在哪里见第 03 章。

{{num_library}}

## 05 由用户在界面里定义和维护 {#s5}

这一章是负责人的要求（原话第 5 句）；清单与页面的做法由主导者拟定。页面需要的后端**已建成于本机分支 `s7/11-numbering-config`（提交 `7ce1556`），写本文件时不在 `main`**；页面本身在前端仓库里正在建，不是本档案的证据。不变量里“两份规则不能形成同样的号码”一条在 `main`（第 03 章 3.4），用户在页面上最常遇到的拒绝会是它，预览现在能在发布之前指出来。

### 5.1 能改的与不能改的

{{num_ui_rules}}

### 5.2 工作台“单据编号”页面要做到的

页面放在工作台的“设置”组里（那里的“基础配置”现在是待建项）。

{{num_ui_page}}

### 5.3 页面需要的读取与命令

{{num_ui_backend}}

### 5.4 四条读取怎么用

四条都是 `GET`，权限 `pol.read`，只答调用方所在公司的数据，都记入审计；没有一条会发号、动计数或写事件。

- **一次目录读取**给出 26 行：每行的中文名、类型代码、设计指定的取号命令、**今天实际取号的命令**（`numbered_by`；没有就是还没有任何命令取这个类型的号）、默认模板与重置周期、本公司这个类型的序列（现行修订、是否在效、有没有草稿）。还没有规则的类型另带 `standard_draft`。
- **采用标准方案不是一条新命令。** `standard_draft` 就是 `config.save_draft` 的完整参数（配置编号、期望版本、生效时刻、公司时区下的默认模板），页面原样提交，得到的是草稿，仍由第二人发布。公司档案里没有时区时目录不给 `standard_draft`。
- **预览**对任何已存的修订（草稿、现行的、已结束的）回答：平台库怎么读这份规则、下一个号、计数现在到几号、本期最后一个号、下一期何时开始与第一个号。三种拒绝分开给：这个修订今天能不能发号（`sequence_refusal`）、还有没有号（`next_refusal`）、草稿发布时会不会被拒（`publication_refusal`，连同 `collides_with` 指出与哪一份规则相撞）。**预览不自己判断**：下一个号、能否发号、会否相撞，用的就是 `number.issue` 与 `config.publish` 调用的那三个函数，测试逐个成员比较预览与命令的回答。下一期的起点也是向平台库问出来的。
- **计数**按单据类型与周期列出已发到几号。
- **已发号码**按号码、单据类型、业务引用（须同时给单据类型）、周期或序列查。**访问上要知道的一点：持有 `pol.read` 的人在这里看到的是全公司的业务引用（单据标识），不按他的数据范围收窄。** 发号记录属于公司，这是 POL 一贯的立场（重放 `number.issue` 本来就看得到）；这个列表让人第一次直接看见它。由谁持有 `pol.read` 是分配岗位的人要考虑的事，这里不改。

代码单元在 `7ce1556` 上执行的本机门禁（档案单元没有重跑；没有推送，没有远程运行）：

{{num_reads_gates}}

## 06 给开发者：每种单据要建什么、配套工作与顺序 {#s6}

### 6.1 逐单据

现在七种已登记的类型是这样取号的：命令带一个 `sequence_ref`；处理器在 `Prepare` 里，先做完自己的检查（被拒绝的请求不占号），在自己的事务之前调用 `IssueNumber`，幂等键由命令名与命令的键算出，业务引用是单据自己的标识；事务里把号码连同序列修订存下，并用 ConfigGuard v1 复查修订。下游回滚，号码仍然留给那个业务引用。新接入的单据照这个做法。

“现在有什么”“要建什么”两栏来自代码单元对代码的只读调查（它核对了命令名、允许清单、角色与各处理器有没有 `Prepare`）；岗位两栏由构建器对照岗位模板文件校验。五个岗位的取号权限已在本机分支上补齐，所以“其中没有 number.issue 的”一栏现在是空的。

{{num_dev}}

每个单元共同要做的：类型已经登记，不用再登记，但要把目录里该类型“今天取号的命令”一栏（`pol/api/numbering.go` 的 `NumberedBy`）改成真的；命令加可选的 `sequence_ref`（已有存量键的命令用 `omitempty`，保持请求哈希）；号码列与唯一性规则；本上下文目录里的迁移，写入方式是 UPDATE 的还要在 `deploy/postgres/10_app_grants.sql` 加列授权；读取与列表视图；重新生成 OpenAPI。

### 6.2 配套工作

{{num_companion}}

### 6.3 顺序

{{num_steps}}

每批做完，工作台的列表与详情页同步显示正式编号。这些工作在实施总计划里是 `S7-10`（第 0 批，`DONE_CI`）、`S7-11`（第 1 批，后端已建成于本机分支、页面在建）与 `S7-12`（第 2 至 5 批，未开始），见[实施总计划的 S7 一节](../09_IMPLEMENTATION_PLAN/01_IDP_Brant_Implementation_Master_Plan_Go_V0.1.html#s9b)。

## 07 证据与关联 {#s7}

- 机制的代码与测试：在 `main`，拉取请求 #28（合并提交 `d5d9eec`）；合并前的本机门禁与当时的源码快照见 [20_S7_NUMBERING_EVIDENCE](../09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE/README.md)。
- 编号页面后端的代码与测试：本机分支 `s7/11-numbering-config`，四个提交 `37e6a30`、`c98c305`、`4a6dcdb`、`7ce1556`；#28 的远程运行、本机门禁与本版的源码快照见 [21_S7_NUMBERING_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/21_S7_NUMBERING_READS_EVIDENCE/README.md)。
- 旧结论所在：[S4 执行报告](../09_IMPLEMENTATION_PLAN/10_IDP_Brant_S4_Execution_Report_V0.1.html)的 `IG-09` 一行与 `S4-D21`；[迁移就绪度](../08_ENGINEERING_READINESS/01_IDP_Brant_Go_Migration_Readiness_V0.1.html)的集成门禁表。
- 规则所在：战术模型的 `POL-AGG-DocumentNumberSequence` 与 `POL-INV-005`（[战术 DDD](01_IDP_Brant_DDD_Domain_Design_Master_V0.1.html)）；`ADR-BR-IMP-001` 的平台复用一条（[12 阶段](../12_GO_FIRST_ALIGNMENT/01_ADR_BR_IMP_001_Go_Backend_Baseline.md)）。
- 本文件的结构化数据：`00_START_HERE/tools/data/document_numbering_design.json`；构建器校验其中的类型登记、命令与岗位同代码和设计源一致。

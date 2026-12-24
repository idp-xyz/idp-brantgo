---
output: 05_TACTICAL_DDD/08_IDP_Brant_Document_Numbering_Design_V0.1.html
title: IDP Brant 单据编号设计 V0.1（平台库形成号码；规则由用户在界面里维护）
short: 单据编号设计 V0.1
kicker: IDP BRANT / 05 TACTICAL DDD / DOCUMENT NUMBERING DESIGN V0.1
doc_title: 单据编号设计 V0.1 · 平台库形成号码，POL 持有数据，规则由用户维护
doc_desc: 负责人 2026-12-02 的决定 · 每种单据的默认编号 · idp-platform-go numbering 的接入 · 用户在界面里能改什么、系统保证什么 · 各单元要建的东西与顺序
meta: 版本=V0.1; 日期=2026-12-02（更新至 2026-12-10）; 代码=机制在 main d5d9eec（#28）；编号页面的后端在 main fecde75（#29）；S7-12 第 1—4 批在 main（#30—#33，9f5984a）；MFG、STK、CLM 的读取在 main 1dfac74（#34）; 依据=负责人决定 2026-12-02、2026-12-09、2026-12-10 · IG-09 · POL-INV-005 · POL-INV-008; 证据层级=机制、页面后端、四批取号与读取都有远程 CI
stage: 05 · 战术 DDD
eyebrow: DOCUMENT NUMBERING
search: 搜索单据、类型代码、前缀、令牌、ADR-BR-NUM、不变量或命令
foot: Document Numbering Design V0.1 · all 26 document types numbered and the HTTP reads of MFG, STK and CLM built, on main (pull requests #28 to #34) · S7-12 DONE_CI · stock movements visible to whoever sees their owner (owner, 2026-12-10) · 2026-12-10
---
<span class="scope-badge">DESIGN V0.1 · ALL 26 DOCUMENT TYPES NUMBERED AND THE HTTP READS OF MFG, STK AND CLM BUILT, ON MAIN (PULL REQUESTS #28–#34) · S7-12 DONE_CI · A STOCK MOVEMENT IS VISIBLE TO WHOEVER SEES ITS OWNER (OWNER, 2026-12-10) · ONE NUMBERING RULE PER DOCUMENT TYPE, NO FALLBACK (OWNER, 2026-12-02) · WHOEVER TAKES A NUMBER NEEDS number.issue · THE PAGE ITSELF IN THE FRONTEND REPOSITORY · 2026-12-10</span>

<h2>每一种业务单据都有正式编号：号码由平台库形成，规则由公司自己在界面里维护</h2>

<p class="lede">2026-12-02 负责人决定：所有业务单据的编号都用公司平台库 <code>go.idp.xyz/idp-platform-go</code> 的 numbering，并且编号规则由用户在界面里自己定义和维护；同一天在第一批单据接入时又定：用哪条编号规则是确定的，不能回退。本文件把这些决定、主导者受委托拟定的逐单据方案、已经建成的东西和还要建的东西写在一处。</p>

::: cover
- 谁定的 | **负责人的决定有五项**：全部业务单据用平台库的 numbering（含今天还没有编号的单据）；规则由用户在界面里维护；“用哪条编号规则是确定的，不能回退”（`ADR-BR-NUM-006`）；MFG、STK、CLM 的 HTTP 读取在 `S7-12` 之后一起做，并且本机测试容器用 CI 的 100 个连接（2026-12-09，`ADR-BR-NUM-007`）；一条库存流水，谁看得见它自己的所有人，谁就看得见它（2026-12-10，`ADR-BR-NUM-008`）。原则、逐单据的表、不编号的清单与界面的不变量由**主导者受负责人委托拟定**，负责人看过之后要求落成文档，没有提出异议。原话见第 01 章。
- 现在到哪一步 | **在 `main`**：号码由平台库形成，会形成同样号码的两份规则不予发布（拉取请求 #28，合并提交 `d5d9eec`，推送运行 46865538217 成功）；工作台“单据编号”页面需要的后端——单据类型目录、规则预览、计数与已发号码的读取、配置的经过、标准方案、五个岗位的取号权限、`config.lookup` 给出单据类型（拉取请求 #29，合并提交 `fecde75`，推送运行 46889731588 成功）；`S7-12` 四批中的第 1 批——客户询价、销售订单（销售合同）、合同变更在各自的命令上取号，一种单据类型在一家公司里只有一条在用的规则（拉取请求 #30，合并提交 `17ec313`）；第 2 批——供应商询价、采购订单变更、供应商交货单、委外加工单在各自的命令上取号，取号前的准备只判断本上下文、上游守卫只在事务里（3.8），取号的人要有 `number.issue`（拉取请求 #31，合并提交 `d3ab79f`）；第 3 批——验货报告、出运单、报关资料、入库单、出库单、库存调整单、索赔在各自的命令上取号，副作用写下的库存流水不取号（拉取请求 #32，合并提交 `d0be7dd`）；第 4 批——客户对账单、供应商对账单、贷项通知、收款单、付款单、费用单、应付调整在各自的命令上取号，单据决定类型（3.7），期初余额与冲销不取号（拉取请求 #33，2026-12-10T02:54:04Z 合并为 `9f5984a`，推送运行 48460184507 成功）。**26 种单据都有命令取号，都在 `main`。** MFG（委外加工单、协作计划）、STK（库存流水、结存）、CLM（索赔）的 HTTP 读取（6.8，`ADR-BR-NUM-007`）随拉取请求 #34 于 2026-12-10T06:36:08Z 合并为 `1dfac74`，推送运行 48488684792 成功；`S7-12` 为 `DONE_CI`。**不是本档案的证据**：页面本身，在前端仓库里，已经建成并在使用。**不提供**：财年重置与加扰流水，理由见第 03 章。
- 读法 | 每张表都有一栏状态，只有四种：已建成在 `main`、已建成于本机分支（不在 `main`）、已定未建、不提供。第 02 章的表另有“已在取号”；26 种现在都在 `main`。第 02 章表里的前缀、位宽与重置周期是**默认值，公司可以在界面里改**，不是写死的规则。
:::

{{num_kpis}}

## 01 负责人的决定与被推翻的旧结论 {#s1}

{{num_words}}

**被推翻的是什么。** 集成门禁 `IG-09`（编号服务：POL 或 idp-platform-go）在 S4 按负责人决定 E-9（S4 执行报告的 `S4-D21`）“以 POL 编号关闭；idp-platform-go 编号服务没有接入”。那时号码由 POL 自己的领域代码拼成（前缀、年份、流水）。2026-12-02 的决定把形成号码这件事交给平台库；POL 的发号命令 `number.issue`、发号记录与配置发布规则不变。

**没有被推翻的。** `IG-09` 要求的原子分配、幂等与号段不回收仍由 POL 的计数行与发号记录保证，`main` 上的 CI 证据是这一部分的。

**第 6 句。** 同一天第 1 批（客户询价、销售订单、合同变更）建造时，代码单元的第一版让三条取号命令可以带一个可选的 `sequence_ref`。负责人说：“用哪条编号规则是确定的，不能回退”。主导者照这句话定了落成的样子（`ADR-BR-NUM-006`，第 05 章 5.5）：一种单据类型在一家公司里只有一条在用的规则；取号的命令不选规则；没有在用的规则就拒绝，什么都不顶替；单据取到的号不随规则以后的变化而改变。代码单元照此改了（提交 `a93cc41`）。

**第 7 句。** 2026-12-09 第 3 批建造时，三个上下文——MFG（委外加工单）、STK（入库单、出库单、库存调整单）、CLM（索赔）——在各自的命令上取号、存下、随事件发出，却没有 HTTP 读取，工作台看不到这些号。负责人答：“同意，那三个模块的读取接口之后一起做”。所以这三个模块的读取在 `S7-12` 之后作为一个单元一起做（`ADR-BR-NUM-007`），当时已定、未开始；不在取号的各批里顺带加。2026-12-10 它随拉取请求 #34 进入 `main`（下面第 8、9 句与 6.8）。

**第 8、9 句。** 2026-12-09 `S7-12` 完成之后，负责人说：“同意改成100，然后做三个模块的读取接口”——本机的测试容器改用 CI 的 100 个连接，然后做 MFG、STK、CLM 的读取（`ADR-BR-NUM-007` 那个单元，6.8）。2026-12-10 读取单元评审之后，主导者建议库存流水按它自己的所有人可见，负责人答：“同意，按你的建议改”（`ADR-BR-NUM-008`）。

### 本文件的八项裁决

{{num_adrs}}

这八项写在本文件里，不登记进 10 阶段的 ADR 登记表（主导者 2026-12-02 确认，做法同服装插件设计文件的 `ADR-BR-EXT-*`）：那张表的每一项都要有一条模拟评审记录，这里没有。战术模型 `DocumentNumberSequence` 备注里“若采用 idp-platform-go 编号能力……待 ADR”所等的就是 `ADR-BR-NUM-001`。

## 02 每种单据的编号（默认值，公司可在界面里改） {#s2}

> [!warn] 这张表是默认值
> 前缀、位宽与重置周期是系统预置的**默认值**。负责人的要求是编号规则由用户在界面里自己定义和维护（第 05 章）：一家公司可以把 `QT` 换成自己的前缀、把按年换成按月、加校验位。不能改的只有第 05 章的不变量，例如哪个命令取号。默认模板由主导者定（2026-12-02）：按年的单据是 `前缀-{yyyy}-{seq:6}`，按月的单据是 `前缀-{yyyy}{mm}-{seq:5}`，时区取公司的时区。这 26 个默认模板两两不会形成同样的号码：按第 03 章 3.4 的发布规则逐对核对过（领域函数 `config.CanCollide`，325 对，0 对相撞；平台库也逐个接受这些模板与表里的重置周期），构建器每次构建再按同样的规则比一遍。

### 2.1 原则

{{num_principles}}

### 2.2 逐单据的表

{{num_types}}

合计 {{=numTypes}} 种单据，{{=numIssued}} 种都已经由设计指定的命令取号（待建 {{=numToBuild}} 种），都在 `main`（`S7-12` 的四批随拉取请求 #30—#33）。**类型登记了与有命令取它的号是两回事**：登记只是让公司可以为它发布编号规则；哪一种今天真的有命令取号，由单据类型目录的读取逐个说明，取自代码（第 05 章）。`order` 由两条命令取号：订单生效（设计指定的命令）与生成销售合同文件，哪个先就由哪个取，业务引用都是订单 ID，所以订单与它的销售合同是同一个号（第 06 章 6.4）。主导者的方案文件里写“共 27 种”，按这张表数是 {{=numTypes}} 种。

### 2.3 不编号的，与留到以后的

**副作用写下的记录不单独取号。** 一条命令在自己的事务里顺带写下的记录，引用的是那条命令的单据：出运确认时 FUL 经 StockAvailability（S8 起第 2 版）写的出库流水引用出运单与出运行（号在出运单上）；物料交接（`material.handover`）写的转移、消耗、退回、报废流水引用那次交接，委外发料单的编号留到以后（下表）。迁移 `stk/000002` 的守卫只让入库、出库、调增、调减四种流水带号。

**期初余额与冲销不取号。** 期初余额不是单据：`opening_balance.record` 写下的期初应收、应付（一份 `opening` 的对账单）与期初预收、预付（一条资金记录）不问 POL、不取号；迁移 `stl/000012` 的守卫拦着（期初对账单插入时不得带号；期初条目指向的资金记录在提交时不得带号）。`settlement.reverse` 与 `fund.reverse` 只把对账单或资金记录改为已冲销、另写一条冲销记录，不写新的对账单或资金记录，被冲销的单据保留它的号；冲销凭证的编号随财务凭证导出（`S7-08`）一起定（下表）。冲销释放出来的行再结一次，是一份新的对账单，取它自己的号。退款、退回的汇款与结汇不是冲销，是一个人凭银行证据登记的新的资金流动，按方向取号（3.7）。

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
- 单据类型的封闭名单从数据库的 `CHECK` 里移到 `internal/contexts/pol/api/api.go` 的 `documentTypes`；数据库只约束类型代码的形式。自 `S7-11` 起登记一个类型是 `pol/api` 里的三行（常量、`documentTypes`、目录的一行），一个测试让目录与本文件的数据逐行相等；26 个类型现在都已登记（后 19 个随 `S7-11` 的后端、拉取请求 #29 在 `main`）。
- 事件 `idp-brant.pol.document_number_issued.v1` 保留 `year`，增加 `period`。
- `NumberIssue v1` 的命令、回执与权限没有变；TRD、PUR、FUL 没有一个文件改动。没有新增错误码：模板被拒是 `TEMPLATE_INVALID`（`/args/data/template`），`reset` 或 `check_algorithm` 不对是 `INVALID_KNOWN_VALUE`，会相撞的规则与跳号超限是 `BUSINESS_KEY_CONFLICT`，未登记的类型是 `REFERENCE_INVALID`。
- 前缀＋位宽写法的 `config.save_draft` 的请求哈希与 `main` 上相同（评审轮修正），已发布修订的内容哈希不变。
- Q01 的工具清单与五个钉住值没有动。

> [!warn] 升级须知（给运维）：迁移 `pol/000010`
> 这是仓库里第一次给列改名。**应用这个迁移时 `brant-api` 与全部 `brant-worker` 必须停着。** 迁移之前的二进制读写 `year`，在新结构上发不出号；带着迁移的二进制读写 `period`，在旧结构上也发不出号：两者不能混用，要一起部署。迁移之后如果要把二进制退回去，只能恢复数据库。两张表在 `ACCESS EXCLUSIVE` 锁下重写。迁移工具不设 `lock_timeout`，仓库里也没有一份写明“先停服务”的部署流程，所以写在这里和迁移文件的开头。

### 3.6 它是怎么验证的

{{num_gates}}

证明“旧号不变”的两项：2,430 个由改动前的代码写出的号码向量，平台库逐字节形成同样的号；一份由改动前的代码写入、原样导出的数据（3 个序列、13 个号，两个租户三家公司）经迁移后，13 个号按业务引用都找得回，下一个号接着发。评审轮的测试证明：会相撞的规则不予发布（含同时发布的两份）；早先已相撞的规则继续发号并在事件里记下跳过的数；迁移等待正在进行的发号。合并前的本机记录在 [20_S7_NUMBERING_EVIDENCE](../09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE/README.md)，#28 与推送运行的记录在 [21_S7_NUMBERING_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/21_S7_NUMBERING_READS_EVIDENCE/README.md)。

### 3.7 按单据类型取号（S7-12 第 1 批）

这一节说的随 `S7-12` 第 1 批建成，随拉取请求 #30 在 `main`。`number.issue` 的请求（`NumberIssue v1`）现在可以只说单据类型（`document_type`），不指定序列：

- 业务引用已有这个类型的号：取回原号，不论当初是哪一个序列发的——规则可能已经出了新修订、被退役或被另一条取代。
- 没有：由这个类型在用的那一条规则发号。“在用”的判定就是单据类型目录读取的判定，所以页面说在效的那一条就是发号的那一条，页面说的下一个号就是发出的号（测试证明）。
- 没有在用的规则：`CONFIG_NOT_ACTIVE`；两条以上在用（只可能是 5.5 那条规则之前就有的公司）：`BUSINESS_KEY_CONFLICT`，理由里写出它们；规则的号用完：`SEQUENCE_EXHAUSTED`。都指向 `/args/document_type`，理由先写该做什么、在哪里做（设置 › 单据编号）。不发号、不占号，**什么都不顶替**：标准模板、只是草稿的规则、已退役的规则、别的类型的规则都不行。
- 同时指定序列与单据类型：业务引用已有该类型的号就取回；没有就由该序列发号，而它必须是这个类型的序列（否则 `REFERENCE_INVALID`，`/args/sequence`），调用方因此拿不到别种单据的号。只指定序列的请求照旧判定（同一个序列，否则 `BUSINESS_KEY_CONFLICT`），`document_type` 为空时不计入请求哈希，老请求还是原来的请求。

进程内的回执 `NumberReceipt` 另给出发号的序列修订，取自发号记录（取回的号给的是当初发它的修订）；要记下号码来自哪一个序列的调用方记这个。HTTP 路由 `number.issue` 接受 `document_type`，回执不变，哪一个序列发的号在已发号码的列表里。新增进程内读取 `CheckNumberIssue`（审计里的命令名 `number.check`，权限 `pol.read`，读取目录里是 `pol.number.check`）：用命令判定所用的函数回答这次取号会得到什么号或什么拒绝，不发号；TRD 的 `order.check` 用它说明订单生效会不会因取号被拒（`OrderCheck` 增加 `reason`）。

**取号的人要有 `number.issue`。** POL 以执行命令的人的身份发号，所以执行按类型取号的命令的人还要持有 `number.issue`（采购、销售经办等九个岗位模板持有它）。自第 2 批（随 #31 在 `main`）起，没有它的人在指向单据的成员上得到 `PERMISSION_DENIED`，理由是“Taking this document's number needs the permission number.issue too; ask an administrator to grant it”（`polapi.AtDocument`）；第 1 批的 `rfq.confirm_scope`、`order.activate`、`order.amendment.apply` 与 `order.document.generate` 也改为这样回答，此前它们在 `/` 上答一个不带理由的 `PERMISSION_DENIED`。第 3 批（随 #32 在 `main`）的七条命令、第 4 批（随 #33 在 `main`）的五条命令也这样回答。以命名序列取号的 `quote.activate`、`quote.replace`、`purchase.commitment.issue`、`shipment_document.prepare` 没有改，仍在 `/` 上答。

**单据决定类型**（第 4 批，随 #33 在 `main`）。有两条命令各为两种单据取号；用哪种类型，由命令在判定里建出的单据定，不由命令的成员定：

- `settlement.confirm`：准备阶段用事务自己的判定函数建出对账单——由 FUL 的出运行建出的是销售对账单，取 `sales_statement`（客户对账单）；由 PUR 的交付行建出的是采购对账单，取 `purchase_statement`（供应商对账单）。
- `fund.record`：由钱的方向定。钱进来——收款（`receipt`）、非货款收款（`non_goods`）、结汇（`fx_conversion`）、退回的付款——取 `fund_receipt`（收款单）；钱出去——付款（`payment`）、退款（`refund`）、退回的收款——取 `fund_payment`（付款单）。退回的汇款看它退回的是哪一种（所引记录的种类不会变，准备阶段不加锁地读）。**六种资金记录都编号**，结汇取收款单号：这是主导者在评审轮定的（设计原来只写了收款单与付款单）。

处理器记着它为哪一种单据取的号；事务只在没有取号时重新准备。准备阶段取的号是另一种单据的号，是不变量被破坏，答内部错误（今天不会发生）。所以缺了付款单的规则，收款照样登记、退款被拒；缺了供应商对账单的规则，销售对账单照样确认、采购对账单被拒（测试证明）。

### 3.8 取号的时机：准备阶段只判断本上下文

这是主导者在 `S7-12` 第 2 批评审之后定的设计规则。第 2 批的命令，以及第 1 批的 `order.activate` 与 `order.amendment.apply`，已照此建成并随 #31 在 `main`；第 3 批的七条命令照此建成并随 #32 在 `main`；第 4 批的五条命令照此建成并随 #33 在 `main`：

- **一条命令在问 POL 要号之前，准备阶段只判断它自己上下文的行与可见性**：谁看得见单据，单据的状态与期望版本，本上下文自己的事实。读别的上下文只用不加锁的 api 读取。
- **上游守卫只在事务里运行。** 守卫以 `FOR SHARE` 锁别的上下文的行；准备阶段不运行任何守卫，所以一条命令不会一边等着别的上下文的行锁、一边占着取号。测试证明：别的上下文的一行被另一个事务以 `FOR UPDATE` 占着时，POL 照样发号，命令随后在自己的事务里等。
- **代价是空号可能多一些。** 命令可能在 POL 发号之后被事务里的上游守卫拒绝；号留给那个业务引用（单据的标识），这份单据下一次成功的命令取同一个号。只有从未成功的单据才留下空号，与正式化回滚、合同变更已经接受的空号是同一种。
- **上游守卫与 POL 都会拒绝时，命令先答 POL 的拒绝**，因为号在守卫之前。`order.check` 仍先答守卫的拒绝，所以只有两者之一会拒绝时，它说的才与 `order.activate` 的回答一致。
- **准备阶段判断不通过时**，客户询价的确认与订单的生效在准备阶段就答拒绝；合同变更与第 2 批的命令不占号、也不在准备阶段拒绝，由事务照旧判定、照旧拒绝。事务会成功却没有准备好的号时（例如决定与应用同时到达），命令重新准备，最多三次，然后答 `VERSION_CONFLICT`。
- **争用之下，号会取给最终没有写下的单据。** 准备阶段在读到的状态上判断能通过就问 POL，而锁只在事务里；几条命令同时争同一份余额时，每一条都可能已经取了号，事务却只让其中几条写下。评审者观察到：余额 10，同时五条 `stock.issue`，取了 5 个出库单号、写下 3 条流水。这是本节接受的空号；按月重置的入库与出库序列在负载下会出现空号。
- 第 3 批的命令按第 2 批的做法：判断不通过时不取号、由事务照旧拒绝（改动之前就在准备阶段回答的拒绝，例如 CLM 从 FUL 读出运行时的拒绝，仍在那里回答）；QLT、CNX、STK 的重新准备有专门的测试证明（把重试次数设为 0 时它们失败）。FUL 的 OrderGuard 只在事务里，号在它之后检查；CNX 的许可证在准备阶段不加锁地读、在事务里 `FOR SHARE`。
- 第 4 批的五条命令同样：STL 自己的行不加锁地判断，`fund.record` 的 POL ConfigGuard（币种、银行账户）只在事务里（测试证明：银行账户的修订被占着时，收款单的号照样发出）。这五条命令的重新准备都可能走到（撤销核销会让余量变大，分摊会让版本前进，冲销会释放行），五个循环测试证明它（重试上限设为 1 时它们失败）；`credit.confirm` 与 `payable_adjustment.confirm` 新加了准备阶段。
- 不在 `S7-12` 之内、没有改：`quote.formalize`（`S3-04`）的准备阶段仍在事务之前的查找里运行上游守卫（6.9）。

## 04 平台库的问题（要反馈给维护者） {#s4}

版本 v0.1.0-rc.1；Brant 没有复制也没有修改它，依赖检查只允许 POL 的 `adapters/docnumber` 一个包引用它。第 1 项是缺陷，Brant 因此不提供财年重置；其余是缺失或宽松，由 POL 的规则补上，补在哪里见第 03 章。

{{num_library}}

## 05 由用户在界面里定义和维护 {#s5}

这一章是负责人的要求（原话第 5 句）；清单与页面的做法由主导者拟定。页面需要的后端**在 `main`**：分支 `s7/11-numbering-config` 的提交 `c5198f8`（两轮，第二轮在页面第一次实际使用之后）随拉取请求 #29 合并，合并提交 `fecde75`。页面本身在前端仓库，不是本档案的证据。第 1 批给页面添的几样（草稿发布会不会因该类型已有规则而被拒、`rule_of_type`、目录的 `sequences[].draft`、`numbers_at_local`）随 #30 在 `main`，见 5.5。不变量里“两份规则不能形成同样的号码”一条在 `main`（第 03 章 3.4），用户在页面上最常遇到的拒绝会是它，预览现在能在发布之前指出来。

### 5.1 能改的与不能改的

{{num_ui_rules}}

### 5.2 工作台“单据编号”页面要做到的

页面放在工作台的“设置”组里（那里的“基础配置”现在是待建项）。

{{num_ui_page}}

### 5.3 页面需要的读取与命令

{{num_ui_backend}}

### 5.4 这些读取怎么用

这四条与按编号读取配置都是 `GET`，权限 `pol.read`，只答调用方所在公司的数据，都记入审计；没有一条会发号、动计数或写事件。访问上有两点要知道，各写在它所属的读取下面。

- **一次目录读取就够总览表用**：26 行，每行的中文名、类型代码、设计指定的取号命令、**今天实际取号的命令**（`numbered_by`；没有就是还没有任何命令取这个类型的号）、默认模板与重置周期，以及本公司这个类型的每一个序列。序列带 `state`：`in_force`（在效）、`active`（已发布，此刻不在有效期内）、`draft`（草稿）、`ended`（已退役，或草稿已丢弃）；所以“有一行序列”不等于“有规则”。在效的序列另带 `current`：平台库读出的规则、所在周期、已发到几号、下一个号。没有在效、已发布或草稿序列的类型带 `standard_draft`。代码单元实测：这一次读取 8 条 SQL，原先页面为同一张表要读 28 次、251 条。
- **采用标准方案不是一条新命令。** `standard_draft` 就是 `config.save_draft` 的完整参数（配置编号、期望版本、生效时刻、公司时区下的默认模板），页面原样提交，得到的是草稿，仍由第二人发布。公司档案里没有时区时目录不给 `standard_draft`。
- **预览**对任何已存的修订（草稿、现行的、已结束的）回答：平台库怎么读这份规则、下一个号、计数到几号、本期最后一个号、下一期何时开始与第一个号。`numbers_at` 说这些号是哪个时刻的：有效期还没开始的修订，给的是它有效期第一刻的号（十二月预览一份明年三月生效的规则，看到的是三月的第一个号，测试证明三月发出的就是它）；不会再发号的修订没有 `numbers_at`，也没有这些成员。跳过的号由 `skipped_for` 指出被哪一份规则占着。
- **预览里的三种拒绝**分开给：这个修订今天能不能发号（`sequence_refusal`）、还有没有号（`next_refusal`）、草稿发布时会不会被拒（`publication_refusal`）。发布的拒绝是 `config.publish` 会答的第一个，凡是不看发布人就能知道的都在：内容不合今天的规则、有效期不含此刻（`CONFIG_EXPIRED`）、引用、与另一份规则相撞（`BUSINESS_KEY_CONFLICT`）。预览无从知道的只有四样：发布人无权、发布人就是编制人、期望版本不符、所引的证据。草稿会相撞时 `collides_with` 总是给出，即使今天先答的是有效期。**预览不自己判断**：用的就是 `number.issue` 与 `config.publish` 调用的函数，测试逐个成员比较预览与命令的回答。下一期的起点也是向平台库问出来的。
- **一份配置的经过**由按编号读取配置给出（对每一种配置都有，不只编号规则）：`history[]` 是谁在何时保存、发布、退役、丢弃，以及发布与结束时写的理由；每个修订另有 `publish_reason`、`ended_by`、`end_reason`。它取自 POL 的审计记录，没有新表。**访问上要知道的一点：这些理由原先只有持 `pol.audit` 的人读得到，现在随配置一起向每一个持有 `pol.read` 的人显示。** 这条读取现在也有 200 响应的 schema。
- **计数**按单据类型与周期列出已发到几号。
- **已发号码**按号码、单据类型、业务引用（须同时给单据类型）、周期或序列查。**访问上要知道的另一点：持有 `pol.read` 的人在这里看到的是全公司的业务引用（单据标识），不按他的数据范围收窄。** 发号记录属于公司，这是 POL 一贯的立场（重放 `number.issue` 本来就看得到）；这个列表让人第一次直接看见它。由谁持有 `pol.read` 是分配岗位的人要考虑的事，这里不改。

代码单元在 `c5198f8` 上执行的本机门禁（档案单元没有重跑；这是合并前的记录，#29 的远程运行见 [22_S7_SALES_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/22_S7_SALES_NUMBERS_EVIDENCE/03_github_actions.md)）：

{{num_reads_gates}}

### 5.5 用哪条规则：一种单据类型一条规则，不回退

负责人 2026-12-02 说：“**用哪条编号规则是确定的，不能回退**”（原话第 6 句，`ADR-BR-NUM-006`，战术模型 `POL-INV-008`）。落成的样子由主导者照这句话定，随 `S7-12` 第 1 批建成，随拉取请求 #30 在 `main`；第 2 批的四种单据照此随 #31 在 `main`；第 3 批的七种照此随 #32 在 `main`；第 4 批的七种照此随 #33 在 `main`：

- **一种单据类型在一家公司里只有一条在用的编号规则。** `config.publish` 发布一份 `number_sequence` 时，如果另一份配置已有同一单据类型的已发布修订（在效的，或已发布而此刻不在有效期内的），就拒绝：`BUSINESS_KEY_CONFLICT`，指向 `/args/data/document_type`，理由写出占着的那条规则（例：“Document type rfq has one numbering rule; change it by a new revision of it, or retire it first: it is numbered by rfq.legacy revision 1”）。判定在同一公司编号规则发布本来就排队的那把锁里做，两份同时发布只有一份成功。规则要改，就发布它自己的新修订（计数接着发）；要换，就先退役再发布另一条。
- **事先告诉人。** 草稿的预览与目录里有草稿的那一行都给出这个拒绝，并用 `rule_of_type` 指出占着的规则，就像 `collides_with` 指出相撞的规则；即使先答的是另一个拒绝，也照样给出。目录的每个有草稿的序列带 `draft`（修订号、`publication_refusal`、`rule_of_type`、`collides_with`），用的是预览的同一个函数，页面不必逐个草稿问预览。预览另有 `numbers_at_local`（`numbers_at` 在规则时区里的写法）；没有 `numbers_at` 时也没有 `last_value`。
- **取号的命令不选规则。** `rfq.confirm_scope`、`order.activate`、`order.amendment.apply`，与第 2 批的 `supplier_rfq.save_draft`、`supplier_rfq.record_issued`、`purchase.commitment.change.apply`、`supplier_delivery.verify`、`subcontract_order.issue`，第 3 批的 `inspection.record`、`shipment.prepare`、`declaration_case.confirm`、`stock.receive`、`stock.issue`、`stock.adjust`、`claim.open`，第 4 批的 `settlement.confirm`、`fund.record`、`credit.confirm`、`charge.confirm`、`payable_adjustment.confirm` 不带 `sequence_ref`；经 HTTP 带了，像任何未知成员一样被拒（`SCHEMA_INVALID`，`/args/sequence_ref`）。它们按单据类型问 POL（3.7）。
- **没有规则就拒绝，不回退。** 公司没有这个类型在用的规则：`CONFIG_NOT_ACTIVE`，例如“This company has no numbering rule in force for 销售订单（销售合同） (document type order); publish one in 设置 › 单据编号”；单据不动，不占号，也没有任何东西顶替——订单的来源报价号也不行。两条都在用（只可能是这条规则之前就有的公司）：`BUSINESS_KEY_CONFLICT`，写出两条规则，直到退役到只剩一条，系统不替人选。两种拒绝都指向命令所说的那张单据（`/args/id`、`/args/order_id`、`/args/amendment_id`；第 2 批还有 `/args/change_id`、`/args/delivery_id`、`/args/subcontract_id`；第 3 批还有 `/args/inspection_id`、`/args/shipment_id`、`/args/declaration_id`、`/args/movement_id`、`/args/claim_id`；第 4 批还有 `/args/statement_id`、`/args/fund_record_id`、`/args/credit_note_id`、`/args/charge_id`、`/args/adjustment_id`），因为命令没有选规则的成员。
- **单据取到的号不随规则以后的变化而改变。** 规则出了新修订、被退役、被另一条取代，已取号的单据照旧，同一业务引用再问取回原号（测试逐一证明：新修订之前取号的询价；规则被退役并替换之后的订单；规则被退役、公司已没有规则时已取号的业务引用）。为此 `order.document.generate` 向 POL 说明单据类型：规则后来被退役或替换的订单再生成销售合同，得到的仍是它原来的号。

**此前已取号的五条命令不变**：`quote.activate`、`quote.replace`、`purchase.commitment.issue`、`shipment_document.prepare`、`order.document.generate` 仍带它们的 `sequence_ref`（第 06 章 6.9）。S8 第二轮起，采购订单的号也可以由生成采购订单单证的命令（`purchase.commitment.document.generate`）先取：它不带 `sequence_ref`，按单据类型问 POL；业务引用同为承诺 ID，所以下达与单证同号，两条命令哪个先都一样。有了第一条规则，它们指定的序列只能是该类型的那条规则；唯一的例外是已有两条在用规则的老公司，在那里指定其中一条仍能发号。

### 5.6 页面怎样对待取号的拒绝

按单据类型取号的命令把取号的拒绝放在指向单据的成员上（`/args/id`、`/args/order_id`、`/args/amendment_id`、`/args/change_id`、`/args/delivery_id`、`/args/subcontract_id`、`/args/inspection_id`、`/args/shipment_id`、`/args/declaration_id`、`/args/movement_id`、`/args/claim_id`、`/args/statement_id`、`/args/fund_record_id`、`/args/credit_note_id`、`/args/charge_id`、`/args/adjustment_id`），理由是服务端写好的，并写明缺的是哪一种类型的规则（例如退款缺的是付款单的规则）。工作台照下面做（主导者定，第 3 批评审之后；后端没有为此改动）：

| 在单据的成员上收到 | 页面做什么 |
|---|---|
| `CONFIG_NOT_ACTIVE`（没有在用的规则）、`SEQUENCE_EXHAUSTED`（规则的号用完了） | 显示理由，并链接到该单据类型的编号规则（设置 › 单据编号） |
| `BUSINESS_KEY_CONFLICT` | 显示服务端的理由，**不链接到任何地方**：它可能是 POL 的“这个类型有两条在用的规则”（理由里写了该怎么做），也可能是“这个标识已经属于另一个请求”（例如重复点击）。代码单元给前端的第一版契约把它也链接到设置，评审轮改正了 |
| `PERMISSION_DENIED`，理由写明 `number.issue` | 请管理员授权（见运维须知里重新分配岗位的那一条） |

## 06 给开发者：每种单据要建什么、配套工作与顺序 {#s6}

### 6.1 逐单据

已在取号的单据有两种做法。此前的五条命令（报价的两条、采购订单、商业发票与装箱单、形式发票与销售合同文件）带一个 `sequence_ref`，事务里把号码连同序列修订存下，并用 ConfigGuard v1 复查修订。`S7-12` 四批的命令都不带，按单据类型问 POL（3.7、5.5），事务里只存号码，不为序列做 ConfigGuard。两种做法共同的是：处理器在 `Prepare` 里先在读到的单据上做完本上下文的检查（被拒绝的请求不占号；按类型取号的命令只判断本上下文，3.8），在自己的事务之前以操作人的身份调用 `IssueNumber`，幂等键由命令名与命令的键算出，业务引用是单据自己的标识；下游回滚，号码仍然留给那个业务引用。**四批都照这个做法，取号的时机按 3.8；26 种单据都已有命令取号。**

“现在有什么”“要建什么”两栏来自代码单元对代码的只读调查（它核对了命令名、允许清单、角色与各处理器有没有 `Prepare`）；岗位两栏由构建器对照岗位模板文件校验。五个岗位的取号权限已随 #29 在 `main` 上补齐，所以“其中没有 number.issue 的”一栏现在是空的。

{{num_dev}}

每个单元共同要做的：类型已经登记，不用再登记，但要把目录里该类型“今天取号的命令”一栏（`pol/api/numbering.go` 的 `NumberedBy`）改成真的；命令不带 `sequence_ref`，按单据类型取号（`ADR-BR-NUM-006`；这里原先写的是“命令加可选的 `sequence_ref`”，已被负责人 2026-12-02 的决定取代）；号码列与唯一性规则；本上下文目录里的迁移，写入方式是 UPDATE 的还要在 `deploy/postgres/10_app_grants.sql` 加列授权；读取与列表视图；重新生成 OpenAPI。

### 6.2 配套工作

{{num_companion}}

### 6.3 顺序

{{num_steps}}

每批做完，工作台的列表与详情页同步显示正式编号。这些工作在实施总计划里是 `S7-10`（第 0 批，`DONE_CI`）、`S7-11`（第 1 批，后端在 `main`；页面在前端仓库，V1.39 起 `DONE_LOCAL`）与 `S7-12`（第 2 至 5 批，也就是 `S7-12` 自己的第 1 至 4 批；“销售链”随 #30、“采购与生产”随 #31、“质检、出运、报关、库存、索赔”随 #32 在 `main`，“结算”随 #33 都在 `main`；之后 MFG、STK、CLM 的读取随 #34 在 `main`，6.8；`S7-12` 为 `DONE_CI`），见[实施总计划的 S7 一节](../09_IMPLEMENTATION_PLAN/01_IDP_Brant_Implementation_Master_Plan_Go_V0.1.html#s9b)。


### 6.4 S7-12 第 1 批：客户询价、销售订单、合同变更（在 `main`）

**在 `main`**：本机分支 `s7/12a-sales-numbers` 的五个提交 `048536e`、`a93cc41`、`8011dc5`、`33e8861`、`197324f`（基于 `fecde75`）连同档案 V1.21 随拉取请求 #30（头提交 `9ee12b8`，32 项检查全部成功）于 2026-12-03T05:03:40Z 合并，合并提交 `17ec313`，`main` 上的推送运行 47039801178 结论成功，16 项作业全部成功。 经一个独立代理的只读评审（不是人的评审），它提出的九个问题在一轮修改（`33e8861`）里都已处理，随后补全了运维须知（`197324f`）。

> [!warn] 运维须知（发布 S7-12 第 1 批，迁移 `inq/000008` 与 `trd/000017`）
> 1. **发布之前，每家公司都要为客户询价（`rfq`）、销售订单（`order`）、合同变更（`order_amendment`）发布编号规则**（设置 › 单据编号，或对每个类型的 `number_sequence` 执行 `config.save_draft` 与 `config.publish`），**否则询价不能确认范围、订单不能生效、变更不能应用**：`rfq.confirm_scope`、`order.activate`、`order.amendment.apply` 被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪条规则；别的都照常。命令只从类型在用的规则取号，没有别的来源（负责人 2026-12-02 的决定，不回退）。某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条；没有迁移替它修。
> 2. **应用 `trd/000017` 时 `brant-api` 与全部 `brant-worker` 停着**，二进制与迁移一起部署。迁移之前的二进制在迁移之后的结构上跑不了（新的守卫拒绝不写 `order_number` 的生效、没有订单号的订单的销售合同文件、不写号码的变更应用）；带着迁移的二进制在迁移之前的结构上也跑不了（缺列）。**迁移之后要退回旧二进制只能恢复数据库。**
> 3. 这个迁移从第一条语句到提交，对 `sales_order`、`sales_order_amendment`、`sales_order_document` 持 `ACCESS EXCLUSIVE` 锁：抄合同号与建两个索引的整段时间，长短取决于公司的订单量；`brant-migrate` 不设 `lock_timeout`。
> 4. `brant-migrate` 之后**再执行一次 `deploy/postgres/10_app_grants.sql`**：应用角色需要 `sales_order` 的 `UPDATE (order_number)` 与 `sales_order_amendment` 的 `UPDATE (number)`；没有它们，变更的每一次更新（提交、决定、应用、撤回）和每一次生效都会失败。
> 5. 如果有订单的几份销售合同文件号码不同，迁移停下、什么都不应用，消息里写出那张订单（POL 每张订单只发一个号，预计不会有）。
> 6. 发布时还在途中的命令可以用原来的幂等键再发：`order.document.generate` 从这一版起用自己的键问 POL，重发得到订单已有的号，不会是 `IDEMPOTENCY_PAYLOAD_CONFLICT`。
>
> `inq/000008` 与它一起发布；单就它而言，迁移之前的二进制不写这一列（读语句得出，没有运行过），带着它的二进制在它之前的结构上跑不了。同样的步骤写在 `migrations/trd/000017_trd_order_numbers.sql` 的开头与仓库根目录的 `README.md`。

**三种单据在哪里取号、存在哪里。**

| 单据 | 类型 | 何时取号 | 存在 | 读取、过滤与事件 |
|---|---|---|---|---|
| 客户询价 | `rfq` | `rfq.confirm_scope` | `brant_inq.customer_rfq.number`（`inq/000008`） | `GET /inq/rfqs/{id}` 与 `GET /inq/rfqs` 的 `number`；过滤 `?number=`（精确）；`rfq_scope_confirmed.v1` 的 `number` |
| 销售订单（销售合同） | `order` | `order.activate`，或生成销售合同文件（`order.document.generate`），哪个先就由哪个取 | `brant_trd.sales_order.order_number`（`trd/000017`） | `GET /trd/orders/{id}` 与 `GET /trd/orders` 的 `order_number`、`quote_number`；过滤 `?order_number=`（精确，订单自己的号）；`order_activated.v1` 的 `order_number` |
| 合同变更 | `order_amendment` | `order.amendment.apply` | `brant_trd.sales_order_amendment.number`（`trd/000017`） | `GET /trd/orders/{id}` 的 `amendments[].number`；`order_amended.v1` 的 `amendment_number` |

号码由 POL 在处理器的准备阶段、本上下文的事务之前发出（`NumberIssue v1`），以操作人的身份（他要持有 `number.issue`），幂等键由命令的键导出，同一业务引用再问得到同一个号。存一次，公司内唯一（唯一索引），不可改（触发器）。单据没有号时，读取里没有这个成员。询价的确认先在一个单独的事务里把自己事务的每一项检查在读到的单据上做完，再问 POL，会被拒绝的命令不占号。订单的生效与变更的应用，第 1 批建成时（`main` 上，V1.21 所记）在准备阶段也运行上游守卫；第 2 批的评审轮把它们改为准备阶段只判断 TRD 自己的行与可见性（3.8，随第 2 批与 #31 在 `main`）：生效在谁看得见、草稿与期望版本、来源、正式化审批与订单复核都通过之后取号，变更的应用在应用人看得见订单、变更在期望版本已获批、订单在效且变更没有过期之后取号；上游守卫、风险确认，以及变更的出运、信用、样衣批准都在事务里判定。事务之后仍被拒的，号留给订单或这份变更的下一次，从未成功的留下空号——与正式化回滚留下的空号一样。变更的业务引用由两个标识组成（`trdapi.AmendmentRef`：“订单 ID 的长度:订单 ID:变更 ID”，超过 64 个字符时是 `amd.` 加 60 位摘要），任何两对标识都不会共用一个引用。

**销售订单的号。** 订单有它自己的号 `order_number`，就是它的销售合同号，与它转换的报价的号是两个号。

- 生效与生成销售合同用同一个业务引用（订单 ID），所以哪个先就由哪个取，另一个拿到同一个号：先生效的，之后生成的合同带这个号、不再发号；先生成合同的（通常的顺序：先签合同，再确认订单），草稿立刻显示 `order_number`，生效时拿到同一个号。数据库也守着：销售合同文件只能带着订单的号存下，草稿只有带号才能生效。
- 成员 `number` 与事件 `order_prepared.v1`、`order_activated.v1` 里的 `number` **仍是来源报价的号**，含义不变；`quote_number` 是它名副其实的名字。一份报价分批下的几张订单各有各的 `order_number`，共用一个 `quote_number`。
- **改动之前的订单不补号**，只有一种例外：已经生成过销售合同文件的订单，POL 当时已为订单 ID 发过号，迁移把那份合同的号抄到订单上——没有发新号。没有销售合同、已生效或已结束的订单没有 `order_number`，读取里没有这个成员，过滤也找不到它；它的变更照常取号；之后生成合同时，它才取到号。改动之前的询价与已应用的变更也没有号。

**工作台要改的**（页面在前端仓库，这里只记后端给了什么）：订单列表的“订单号”读 `order_number`（今天它读的 `number` 其实是报价单号，同一报价的两张订单会显示同一个“订单号”），详情页的“报价单号”读 `quote_number`；三条命令不再发 `sequence_ref`，遇到 `CONFIG_NOT_ACTIVE` 或 `BUSINESS_KEY_CONFLICT` 时显示理由并链接到 设置 › 单据编号；编号页面显示草稿的 `rule_of_type` 与目录的 `draft`。生成销售合同的页面仍发 `sequence_ref`，就是该类型在用的规则。

在 `197324f` 上执行的门禁（主导者执行，档案单元没有重跑；这是合并前的记录，#30 的远程运行见 [23_S7_PURCHASE_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/23_S7_PURCHASE_NUMBERS_EVIDENCE/03_github_actions.md)）：

{{num_sales_gates}}

合并前没有执行：`make race`、`make ai-eval-live`、`make eer-live`、GitHub Actions。另外，主导者用 `scripts/pg-prepare.sh` 把 `inq/000008` 与 `trd/000017` 应用到负责人演示数据库的一份副本上：第一次“2 applied, 140 already recorded”，再执行一次“0 applied, 142 already recorded”；演示里六张已生效的订单都没有拿到订单号（它们都没有销售合同文件）。这是在真实演示数据上的一次运行，不是测试。

### 6.5 S7-12 第 2 批：供应商询价、采购订单变更、供应商交货单、委外加工单（在 `main`）

**在 `main`**：本机分支 `s7/12b-purchase-numbers` 的十三个提交（`1ab2fd1` 至 `a01629d`，基于 `17ec313`）连同档案 V1.22 随拉取请求 #31（头提交 `f1e0e07`，32 项检查全部成功）于 2026-12-09T07:22:32Z 合并，合并提交 `d3ab79f`，`main` 上的推送运行 48251467305 结论成功，16 项作业全部成功。分支上的推送运行与拉取请求运行第一次各在静态检查失败：GitHub 的运行器从 `gopkg.in` 取 Go 模块（`yaml.v3` 与它要的 `check.v1`）时得到 502，是外部故障；重跑那一项后成功。 经一个独立代理的只读评审（不是人的评审），它提出的六个问题在一轮修改里都已处理；之后按主导者的决定做了第二轮（`c1b38ea`：订单生效的准备阶段也不再锁别的上下文）。最后一个提交 `a01629d` 修正单据类型目录：`supplier_rfq` 的 `numbered_by` 原先只列 `supplier_rfq.save_draft`，而评审轮以来 `supplier_rfq.record_issued` 发出一份还没有编号的草稿时也取号；现在两条都列出（设计指定的命令仍是 `save_draft` 一条），把目录与代码对照的测试也换成逐条命令读取代码里每一次取号请求的一条（13 个请求，8 个按类型、5 个指定序列；其余 25 行与代码一致）。

> [!warn] 运维须知（发布 S7-12 第 2 批，迁移 `sup/000004`、`pur/000008`、`mfg/000002`）
> 1. **发布之前，每家公司都要为供应商询价（`supplier_rfq`）、采购订单变更（`purchase_order_change`）、供应商交货单（`supplier_delivery`）、委外加工单（`subcontract_order`）发布编号规则**（设置 › 单据编号，或对每个类型的 `number_sequence` 执行 `config.save_draft` 与 `config.publish`）。命令只从类型在用的规则取号，没有别的来源（负责人 2026-12-02 的决定，不回退）。没有规则时，`supplier_rfq.save_draft`（新询价，以及还没有编号的草稿）、`supplier_rfq.record_issued`（还没有编号的草稿）、`purchase.commitment.change.apply`、`supplier_delivery.verify`（还没有编号的交付）与 `subcontract_order.issue` 被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪条规则。某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条；没有迁移替它修。
> 2. **执行这些命令的人还要持有 `number.issue`**：POL 以执行命令的人的身份发号。采购岗位模板持有它；直接被授予其中某条命令、却不是经由持有 `number.issue` 的岗位得到它的人，在指向单据的成员（`/args/id`、`/args/change_id`、`/args/delivery_id`、`/args/subcontract_id`）上被拒 `PERMISSION_DENIED`，理由写明 `number.issue`——同样的调用在发布之前是能通过的。**发布之前给这样的人授予 `number.issue`。** 自第 1 批起，`rfq.confirm_scope`、`order.activate`、`order.amendment.apply` 与 `order.document.generate` 也是如此，从这一版起同样这样回答（之前它们在 `/` 上答 `PERMISSION_DENIED`）。
> 3. **应用这三个文件时 `brant-api` 与全部 `brant-worker` 停着**，二进制与文件一起部署。迁移之前的二进制在迁移之后的结构上跑不了：守卫拒绝它插入供应商询价、保存与发出没有编号的草稿（`sup/000004`）、应用变更（变更只有带号才能应用）、核实没有编号的交付（在提交时）与插入委外加工单（`mfg/000002`）；带着迁移的二进制在迁移之前的结构上也跑不了（缺列）。**迁移之后要退回旧二进制只能恢复数据库。**（两个方向都实际运行过：旧二进制的测试在迁移后的数据库上一直跑到这些命令才停下；新二进制的测试在没有迁移的数据库上第一次读改过的表就停下。）
> 4. 锁，每把从它的语句持有到文件提交（`brant-migrate` 不设 `lock_timeout`）：文件改动的每张表——`purchase_commitment_change` 与 `supplier_delivery`（`pur/000008`）、`supplier_rfq`（`sup/000004`）、`subcontract_order`（`mfg/000002`）——持 `ACCESS EXCLUSIVE`，期间扫描一遍表检查新列带来的约束，再扫描一遍建它的唯一索引；另外 `supplier_delivery_version` 持 `SHARE ROW EXCLUSIVE`（约束触发器 `supplier_delivery_zz_numbered` 建在它上面）：文件提交之前，不能记录也不能决定任何交付声明。表里的行都没有编号，扫描不会拒绝什么；时长取决于表的大小。
> 5. `brant-migrate` 之后**再执行一次 `deploy/postgres/10_app_grants.sql`**：应用角色需要 `supplier_rfq`、`purchase_commitment_change`、`supplier_delivery` 的 `UPDATE (number)`；没有它们，供应商询价的每一次保存、发出与关闭，变更的每一次决定与应用，交付的每一次更正记录与决定都会失败（每条都写到这一列）。`subcontract_order` 不需要新授权（号随插入写入）。
> 6. 发布时还在途中的命令可以用原来的幂等键再发：这四条命令在发布之前不问 POL，请求哈希不变，它们问 POL 用的键由它们自己的键导出。
> 7. 不为过去发号：改动之前的单据没有号。改动之前的供应商询价草稿在下一次保存时取号，不再保存就在发出时取号；改动之前已核实的交付，只有在发布之后核实它的更正时才取号；改动之前已应用的变更与已下达的委外单没有号。
>
> 同样的步骤写在 `migrations/pur/000008_pur_change_delivery_numbers.sql` 的开头与仓库根目录的 `README.md`；`sup/000004` 与 `mfg/000002` 的开头是各自的简本。

**四种单据在哪里取号、存在哪里。**

| 单据 | 类型 | 何时取号 | 存在 | 读取、过滤与事件 |
|---|---|---|---|---|
| 供应商询价 | `supplier_rfq` | 保存一份还没有编号的询价（`supplier_rfq.save_draft`：新询价的第一次保存，或改动之前保存的草稿的下一次保存）；这样的草稿不再保存而直接登记发出时，在发出时（`supplier_rfq.record_issued`） | `brant_sup.supplier_rfq.number`（`sup/000004`） | `GET /sup/supplier_rfqs/{id}`（200 响应的 schema）与 `GET /sup/supplier_rfqs` 的 `number`；过滤 `?number=`（精确）；`supplier_rfq_issued.v1` 的 `number` |
| 采购订单变更 | `purchase_order_change` | `purchase.commitment.change.apply`；取消不编号 | `brant_pur.purchase_commitment_change.number`（`pur/000008`） | `GET /pur/purchase_commitment_changes/{id}` 的 `number`；`GET /pur/purchase_commitments/{id}` 的 `revisions[].change_number`；承诺的变更列表的 `[].number`；`purchase_commitment_changed.v1` 的 `change_number`（`po_number` 仍是采购订单的号） |
| 供应商交货单 | `supplier_delivery` | `supplier_delivery.verify` 核实一份还没有编号的交付（它的第一次核实）；驳回不取号，之后核实的更正保留原号 | `brant_pur.supplier_delivery.number`（交付的根，`pur/000008`） | `GET /pur/supplier_deliveries/{id}` 与承诺的交付列表的 `number`；`supplier_delivery_verified.v1` 的 `number`；供应商自己的号仍是 `versions[].supplier_reference` |
| 委外加工单 | `subcontract_order` | `subcontract_order.issue`（创建委外单时） | `brant_mfg.subcontract_order.number`（`mfg/000002`） | 只有进程内的 `mfgapi.SubcontractView.Number` 与 `subcontract_order_issued.v1` 的 `number`；HTTP 读取 `GET /mfg/subcontracts/{id}` 与列表（按 `?number=` 过滤）见 6.8（随 #34 在 `main`） |

号码由 POL 在处理器的准备阶段、本上下文的事务之前发出，以执行人的身份，不指定序列（公司该类型在用的规则），幂等键由命令名与命令的键导出，业务引用就是单据自己的标识（每个都是公司内唯一的主键，POL 原样接受，测试覆盖了标识的边界）。存一次，公司内唯一（部分唯一索引），不可改（触发器）；数据库也守着：供应商询价只能带号插入，没有号的草稿不能保存也不能发出，变更只有带号才能应用，交付只有带号才能提交核实，委外单只能带号插入。命令没有新成员，请求哈希不变，回执里没有号码；单据没有号时读取里没有这个成员。PUR 没有变更与交付的分页列表，所以没有按号过滤；按号找这两种单据与委外单，用 `GET /pol/issued_numbers?number=`，它给出的业务引用就是单据的标识。（档案 V1.28 起交付有全公司的列表，可按号过滤；变更仍没有。）Context Map 新增 R90 POL → MFG（OHS／Published Language，`NumberIssue v1`，不加锁），关系共 90 条；R07 POL → SUP 与 R48 POL → PUR 的事实与契约写明取号。四条命令都不是 Q01 的工具，AI 的工具清单与执行包的钉住值没有动。

**准备阶段与事务**（3.8）：四条命令都在准备阶段用事务自己的判定函数在读到的状态上判断（先判断可见性），通过且单据还没有号时才问 POL；不通过时不取号、也不在准备阶段拒绝，由事务照旧判定、照旧拒绝，所以这些命令的每一种拒绝的代码与指向都与改动之前相同。变更的应用在准备阶段不锁别的上下文：六个上游守卫只在事务里；它判断谁看得见变更、变更的状态与版本、PUR 自己已核实的交付、按此前查得的上游事实重新准备的修订，以及分配的移动。其余三条命令本来就不运行上游守卫。事务在取号之后拒绝的变更保留这个号（例如同一修订的两份变更同时应用时输掉的那一份，从此过期，留下空号）。

**评审轮也改了第 1 批的命令**（随这一批与 #31 在 `main`）：`rfq.confirm_scope`、`order.activate`、`order.amendment.apply`、`order.document.generate` 的执行人缺 `number.issue` 时，在指向单据的成员上答 `PERMISSION_DENIED`，理由写明 `number.issue`（此前在 `/` 上）；`order.activate` 与 `order.amendment.apply` 的准备阶段不再锁别的上下文，被上游守卫拒绝的生效或应用把号留给下一次（6.4、3.8）。第 1 批的测试不改仍通过；新测试证明别的上下文的一行被占着时，订单生效与变更应用的号照样发出。

**工作台要改的**（页面在前端仓库，这里只记后端给了什么）：供应商询价列表的“编号”读 `supplier_rfqs[].number`，搜索用 `?number=`；保存的回执不带号，第一次保存之后要重读。采购订单变更的详情显示 `number`（变更单号）与承诺的 `po_number`；承诺详情显示 `revisions[].change_number`。交付详情与承诺的交付列表显示 `number`（我方交货单号），`versions[].supplier_reference` 仍标为供应商自己的号。委外加工单的读取见 6.8（随 #34 在 `main`）。四条命令不发 `sequence_ref`；遇到 `CONFIG_NOT_ACTIVE`、`BUSINESS_KEY_CONFLICT` 或 `SEQUENCE_EXHAUSTED` 时显示理由并链接到 设置 › 单据编号，遇到写明 `number.issue` 的 `PERMISSION_DENIED` 时请管理员授权。

合并前的门禁（代码单元执行，`make check` 主导者另跑：`c1b38ea` 上一次，合并后的文档分支 `a46d1a1` 上一次，都退出 0；档案单元没有重跑；#31 的远程运行见 [24_S7_FULFILMENT_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/24_S7_FULFILMENT_NUMBERS_EVIDENCE/03_github_actions.md)）。`c1b38ea` 上是完整的门禁；`a01629d` 只改目录的数据与测试，它的门禁是定向的，完整的集成与脚本化评测没有重跑：

{{num_purchase_gates}}

没有执行：`make race`、`make ai-eval-live`、`make eer-live`、负载、GitHub Actions（没有推送）。代码单元还把两个方向的二进制都实际跑过：`main` `17ec313` 的测试在迁移后的数据库上各自停在取号的那条命令（“a supplier RFQ is saved with its number”等，SQLSTATE 23000），本分支的测试在没有迁移的数据库上停在第一次读改过的表（42703），迁移后两边的行都在、旧行没有号。主导者用 `scripts/pg-prepare.sh` 把三个迁移应用到负责人演示数据库的一份副本上：第一次 3 个已应用，再执行一次 0 个。这是在真实演示数据上的一次运行，不是测试。

### 6.6 S7-12 第 3 批：验货报告、出运单、报关资料、入库单、出库单、库存调整单、索赔（在 `main`）

**在 `main`**：本机分支 `s7/12c-fulfilment-numbers` 的十个提交（`234fc68` 至 `27fc6b6`，基于 `d3ab79f`）连同档案 V1.23 随拉取请求 #32（头提交 `91ebc90`，32 项检查全部成功）于 2026-12-09T12:06:52Z 合并，合并提交 `d0be7dd`，`main` 上的推送运行 48298253742 结论成功，16 项作业全部成功。 经一个独立代理的只读评审（不是人的评审）：代码里没有高或中等严重度的缺陷；它对运维须知、给前端的契约与两个循环测试的意见在一轮修改（`c73a105`、`1373ea6`）里都已处理。测试共用的辅助函数 `waiters()` 原先数数据库里所有在等锁的会话，现在只数在等测试自己持有的那一行的会话；第 1、2 批的测试也用它。

> [!warn] 运维须知（发布 S7-12 第 3 批，迁移 `qlt/000005`、`ful/000015`、`cnx/000011`、`stk/000002`、`clm/000002`）
> 1. **发布之前，每家公司都要为验货报告（`inspection`）、出运单（`shipment`）、报关资料（`export_declaration`）、入库单（`stock_receipt`）、出库单（`stock_issue`）、库存调整单（`stock_adjustment`）、索赔（`claim`）发布编号规则**（设置 › 单据编号，或对每个类型的 `number_sequence` 执行 `config.save_draft` 与 `config.publish`）。命令只从类型在用的规则取号，没有别的来源（负责人 2026-12-02 的决定，不回退）。没有规则时，`inspection.record`、`shipment.prepare`（新出运）、`declaration_case.confirm`、`stock.receive`、`stock.issue`、`stock.adjust` 与 `claim.open` 在指向单据的成员（`/args/inspection_id`、`/args/shipment_id`、`/args/declaration_id`、`/args/movement_id`、`/args/claim_id`）上被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪条规则。某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条；没有迁移替它修。没有启用 STK 的公司照旧被拒（`DEPENDENCY_NOT_SUPPORTED`），启用 STK 之前不需要库存单据的规则。
> 2. **执行这些命令的人还要持有 `number.issue`，并且发布之前要重新分配岗位**：POL 以执行命令的人的身份发号。持有这些命令的岗位模板（`quality_inspector`、`merchandiser`、`documentation`、`purchaser`、`administrator`、`sales_clerk`）都持有它，但岗位模板的权限是在分配岗位时复制进操作者的授权的，而 `quality_inspector` 与 `merchandiser` 自 2026-12-02（`4a6dcdb`）才持有 `number.issue`。在那之前分配、之后没有重新分配的质检或跟单，持有 `inspection.record`、`shipment.prepare` 或 `claim.open` 却没有 `number.issue`，**从这一版起被拒**——同样的调用在发布之前是能通过的（在单据的成员上答 `PERMISSION_DENIED`，理由写明 `number.issue`；对质检，是第一条需要它的质检命令）。**发布之前，用这一版的二进制把每一个持有岗位模板的操作者重新分配一次**（`brant-admin assign`；由模板组成的租户岗位用 `brant-admin role`），并给每一个直接被授予其中某条命令、不是经由这样的岗位得到它的人加上 `number.issue`。
> 3. **应用这五个文件时 `brant-api` 与全部 `brant-worker` 停着**，二进制与文件一起部署。迁移之前的二进制在迁移之后的结构上跑不了：守卫拒绝它插入检验、出运、入库／出库／调整流水与索赔，以及确认报关案（都没有号）；带着迁移的二进制在迁移之前的结构上也跑不了（缺列）。**迁移之后要退回旧二进制只能恢复数据库。**（两个方向都实际运行过。）
> 4. 锁，每把从它的语句持有到文件提交（`brant-migrate` 不设 `lock_timeout`）：`inspection`（`qlt/000005`）、`shipment`（`ful/000015`）、`declaration_case`（`cnx/000011`）、`stock_movement`（`stk/000002`）、`claim_case`（`clm/000002`）持 `ACCESS EXCLUSIVE`，期间扫描一遍表检查新列带来的约束、再扫描一遍建唯一索引。表里的行都没有编号，扫描不会拒绝什么，时长取决于表的大小。`stk/000002` 提交之前，库存不能收、发、调整、交接，也不能从库存出运。
> 5. `brant-migrate` 之后**再执行一次 `deploy/postgres/10_app_grants.sql`**：应用角色需要 `brant_cnx.declaration_case` 的 `UPDATE (number)`；没有它，报关案的每一次修订、确认、提交与回执都会失败（每次更新都写到这一列）。其余四张表不需要新授权（号随插入写入）。
> 6. 发布时还在途中的命令，**等它的第一次尝试结束之后**，可以用原来的幂等键再发：这七条命令在发布之前不问 POL，请求哈希不变，问 POL 用的键由它们自己的键导出。第一次尝试还在运行时重发，可能被拒而不是得到回答（STK 在 `/args/movement_id` 上答 `BUSINESS_KEY_CONFLICT`，发布之前就是这样）；等第一次尝试结束再发。
> 7. 不为过去发号：改动之前的检验、出运、库存流水与索赔没有号，改动之前确认的报关案也没有；改动之前编制、发布之后确认的报关案在确认时取号。出运确认与物料交接写的库存流水永远不单独取号。
>
> 同样的步骤写在 `migrations/ful/000015_ful_shipment_number.sql` 的开头与仓库根目录的 `README.md`；其余四个文件的开头是各自的部分。

**七种单据在哪里取号、存在哪里。**

| 单据 | 类型 | 何时取号 | 存在 | 读取与事件 |
|---|---|---|---|---|
| 验货报告 | `inspection` | 每一次 `inspection.record`；复检或更正是新的检验（新 ID），取自己的号，被取代的保留它的号 | `brant_qlt.inspection.number`（`qlt/000005`） | `GET /qlt/inspections/{id}` 的 `number`；受检对象读取的 `inspections[].number`（只对读者看得见的检验）；`inspection_recorded.v1` 的 `number` |
| 出运单 | `shipment` | 一个出运 ID 第一次 `shipment.prepare`；再次编制由已存的出运回答，不再问 POL；号随装箱、确认、取消保留 | `brant_ful.shipment.number`（`ful/000015`） | `GET /ful/shipments/{id}` 的 `number`；订单履约读取的 `shipments[].number`；`shipment_confirmed.v1` 的 `number` |
| 报关资料（我方） | `export_declaration` | `declaration_case.confirm`（只能从草稿确认一次）；被退回的报关案留着它的号，下一次报关是新的报关案 | `brant_cnx.declaration_case.number`（`cnx/000011`）；海关的报关单号仍是 `declaration_number` | `GET /cnx/declaration_cases/{id}` 与列表的 `number`，与 `declaration_number` 并列；`declaration_receipt_recorded.v1` 的 `number`；确认本身不发事件 |
| 入库单 | `stock_receipt` | `stock.receive` | `brant_stk.stock_movement.number`（种类 `receive`，`stk/000002`） | 只有进程内的 `stkapi.MovementView.Number` 与 `stock_received.v1` 的 `number`；HTTP 读取 `GET /stk/movements/{id}` 与列表（按 `?document_type=`、`?number=` 过滤）见 6.8（随 #34 在 `main`） |
| 出库单 | `stock_issue` | `stock.issue` | 同表，种类 `issue` | 同上；`stock_issued.v1` 的 `number`（交接写的出库没有） |
| 库存调整单 | `stock_adjustment` | `stock.adjust`（调增或调减） | 同表，种类 `adjust_in`、`adjust_out` | 同上；`stock_adjusted.v1` 的 `number` |
| 索赔 | `claim` | `claim.open`；没有重新开案，结案是终态 | `brant_clm.claim_case.number`（`clm/000002`） | 只有进程内的 `clmapi.ClaimView.Number` 与 `claim_opened.v1` 的 `number`；HTTP 读取 `GET /clm/claims/{id}` 与列表（按 `?number=` 过滤）见 6.8（随 #34 在 `main`） |

号码由 POL 在处理器的准备阶段、本上下文的事务之前发出，以执行人的身份，不指定序列，幂等键由命令名与命令的键导出，业务引用就是单据自己的标识（检验、出运、报关案、库存流水、索赔的 ID）。存一次，公司内唯一（部分唯一索引），不可改（触发器）；单据没有号时读取里没有这个成员。命令没有新成员，请求哈希不变，回执里没有号码。这五个上下文都没有这些单据的分页列表，所以没有按号过滤；按号找用 `GET /pol/issued_numbers?number=`，它给出的业务引用就是单据的标识。（此后：STK、CLM 的列表随 #34，检验与出运的随 #37，报关案的列表自档案 V1.29 起分页、可按号过滤；见工程契约 7.1、7.2。）OpenAPI 文件没有变（这些读取没有 200 响应的 schema）。Context Map 新增 R91 POL → QLT、R92 POL → STK、R93 POL → CLM（OHS／Published Language，`NumberIssue v1`，不加锁），关系共 93 条；R49 POL → FUL 与 R50 POL → CNX 写明取号。七条命令都不是 Q01 的工具，AI 的工具清单与执行包的钉住值没有动；没有系统身份执行这七条命令。

**谁执行，岗位要什么。** `inspection.record`：质检（`quality_inspector`）；`shipment.prepare`：跟单（`merchandiser`）；`declaration_case.confirm`：单证（`documentation`）；`stock.receive`、`stock.issue`：采购（`purchaser`）；`stock.adjust`：管理员（`administrator`）；`claim.open`：销售经办与跟单。这些模板都持有 `number.issue`，岗位模板没有改；运维须知第 2 条说的是已分配岗位的人。

**副作用记录**（2.3）不取号；**争用之下的空号**见 3.8；**MFG、STK、CLM 的读取**见 `ADR-BR-NUM-007`。

**工作台要改的**（页面在前端仓库，这里只记后端给了什么）：检验详情的 `number`（验货报告号）、受检对象的 `inspections[].number`；出运详情的 `number`（出运单号）、订单履约的 `shipments[].number`；报关案详情与列表的 `number`（我方报关资料编号）与 `declaration_number`（海关报关单号），两者要分别标明。STK 与 CLM 的读取见 6.8（随 #34 在 `main`）。七条命令不发 `sequence_ref`，回执里没有号码，命令之后重读；拒绝怎么显示见 5.6。

**CI 修正。** CI 修正 `27fc6b6`：拉取请求 #32 在 GitHub 上的第 6 片（普通与竞态）失败——`TestWaitersCountsOnlyTheTestsOwnSessions` 每次轮询都新开一个迁移角色连接池、到测试结束才关，把 CI 的 PostgreSQL（默认 100 个连接）用尽（“remaining connection slots are reserved for roles with the SUPERUSER attribute”）；本机容器给了 300 个连接，所以本机的门禁通过了。修正后每个测试只开一个迁移角色连接池，这个测试的峰值从 92 降到 5；同一提交把一个偶发失败的 QLT 竞态测试挪到它自己的受检对象上。本档案 V1.23 的第一稿随拉取请求 #32 推送后，分支上的两次运行都在第 6 片（普通与竞态）因此失败；两次运行的静态检查还都遇到外部故障（GitHub 的运行器从 `gopkg.in` 取 `yaml.v3` 得到 502）。修正之后在一个 `max_connections` 为 100 的容器上照 CI 的切法跑了第 6 片，也跑了完整的集成。修正之后的树（`91ebc90`）在分支上的推送运行 48294576071 一次成功；拉取请求运行 48294589642 第一次在“bootstrap race 6/6”失败：`TestWorkerAgentTraceIsOptInAndHoldsNoCredential` 的结束记录是 `verifying`／`INTERNAL`——一个早已存在、与 `S7-12` 无关的偶发测试，拉取请求 #22 的运行里见过同样的现象；重跑那一项后成功。它的原因后来查明并修正（档案 V1.26，6.9）。

门禁（代码单元执行；`make check` 主导者另跑：`1373ea6` 上一次，合并后的文档分支 `df95321` 上一次，都退出 0；档案单元没有重跑；`1373ea6` 上是完整的门禁，`27fc6b6` 上是 CI 修正的运行，脚本化评测没有在它上面重跑）：

{{num_fulfil_gates}}

合并前没有执行：`make race`、`make ai-eval-live`、`make eer-live`、负载。代码单元还把两个方向的二进制都实际跑过：本分支的测试在没有迁移的数据库上停在第一次读写改过的表（42703）；`main` `d3ab79f` 的测试在迁移后的数据库上停在它们碰到的第一条取号命令（检验与入库的守卫，23000），迁移后旧行都在、都没有号。主导者用 `scripts/pg-prepare.sh` 把五个迁移应用到负责人演示数据库的一份副本上：第一次 5 个已应用，再执行一次 0 个。这是在真实演示数据上的一次运行，不是测试。

### 6.7 S7-12 第 4 批：客户对账单、供应商对账单、贷项通知、收款单、付款单、费用单、应付调整（在 `main`）

**在 `main`**：本机分支 `s7/12d-settlement-numbers` 的尖端 `bbeba5e`（五个提交 `1d6cde6` 至 `f4a90fc`，主导者合并 `main` `d0be7dd` 的 `8008bbc`，评审轮的三个提交）连同档案 V1.24 随拉取请求 #33（头提交 `8d07c4b`，32 项检查全部成功，第一次运行即成功）于 2026-12-10T02:54:04Z 合并，合并提交 `9f5984a`，`main` 上的推送运行 48460184507 结论成功，16 项作业全部成功。 经一个独立代理的只读评审（不是人的评审）：一个中等缺陷——为一项已经结清的索赔补救退款时取了付款单号——与一个合并后的问题（没有测试再走到下面那个 QLT 修正），以及三个低级问题，在一轮修改（`4f424ef`、`77cbdcf`、`bbeba5e`）里都已处理。**从这一批起，门禁在一个与 CI 一样只有 100 个连接的容器上跑**（`BRANT_PG_MAX_CONNECTIONS=100`）。**有了这一批，26 种单据都有命令取号。**

> [!warn] 运维须知（发布 S7-12 第 4 批，迁移 `stl/000012`）
> 1. **发布之前，每家公司都要为客户对账单（`sales_statement`）、供应商对账单（`purchase_statement`）、贷项通知（`credit_note`）、收款单（`fund_receipt`）、付款单（`fund_payment`）、费用单（`charge`）、应付调整（`payable_adjustment`）发布编号规则**（设置 › 单据编号，或对每个类型的 `number_sequence` 执行 `config.save_draft` 与 `config.publish`）。命令只从类型在用的规则取号，没有别的来源（负责人 2026-12-02 的决定，不回退）。没有规则时，`settlement.confirm`、`fund.record`、`credit.confirm`（确认；驳回不需要规则）、`charge.confirm` 与 `payable_adjustment.confirm`（确认）在指向单据的成员（`/args/statement_id`、`/args/fund_record_id`、`/args/credit_note_id`、`/args/charge_id`、`/args/adjustment_id`）上被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪条规则：销售对账单要 `sales_statement` 的规则，采购对账单要 `purchase_statement` 的规则，钱进来要 `fund_receipt` 的规则，钱出去（付款、退款、退回的收款）要 `fund_payment` 的规则。某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条；没有迁移替它修。
> 2. **执行这些命令的人还要持有 `number.issue`，并且发布之前要重新分配岗位**：POL 以执行命令的人的身份发号。持有这些命令的岗位模板——资金（`treasury`：`settlement.confirm`、`fund.record`、`charge.confirm`）与信用经理（`credit_manager`：`credit.confirm`、`payable_adjustment.confirm`）——都持有它，但岗位模板的权限是在分配岗位时复制进操作者的授权的，而这两个模板自 2026-12-02（`4a6dcdb`）才持有 `number.issue`。在那之前分配、之后没有重新分配的资金或信用经理，持有这些命令却没有 `number.issue`，**从这一版起被拒**——同样的调用在发布之前是能通过的（在单据的成员上答 `PERMISSION_DENIED`，理由写明 `number.issue`）。**发布之前，用这一版的二进制把每一个持有岗位模板的操作者重新分配一次**（`brant-admin assign`；由模板组成的租户岗位用 `brant-admin role`），并给每一个直接被授予其中某条命令、不是经由这样的岗位得到它的人加上 `number.issue`。
> 3. **应用 `stl/000012` 时 `brant-api` 与全部 `brant-worker` 停着**，二进制与文件一起部署。迁移之前的二进制在迁移之后的结构上跑不了：守卫拒绝它插入没有号的对账单（插入时）与资金记录（提交时），以及确认没有号的贷项、应付调整与费用；带着迁移的二进制在迁移之前的结构上也跑不了（缺列）。**迁移之后要退回旧二进制只能恢复数据库。**（两个方向都实际运行过。）
> 4. 锁，每把从它的语句持有到文件提交（`brant-migrate` 不设 `lock_timeout`）：`settlement_statement`、`fund_record`、`credit_note`、`payable_adjustment`、`charge` 持 `ACCESS EXCLUSIVE`，期间扫描一遍表检查新列带来的约束、再扫描一遍建唯一索引；`opening_balance` 从在它上面建约束触发器起持 `SHARE ROW EXCLUSIVE`。文件运行期间，对账单、资金记录、贷项、调整、费用与期初条目都不能写、不能锁：STL 的结算、资金、信用、费用、核销与期初命令都不能运行，任何锁对账单或资金记录的操作（核销、撤销核销、付款人核实）也不能。表里的行都没有编号，扫描不会拒绝什么，时长取决于表的大小。
> 5. `brant-migrate` 之后**再执行一次 `deploy/postgres/10_app_grants.sql`**：应用角色需要 `credit_note`、`payable_adjustment` 与 `charge` 的 `UPDATE (number)`；没有它，贷项与应付调整的每一次决定、费用的每一次开票、确认与分摊都会失败（每次更新都写到这一列）。`settlement_statement` 与 `fund_record` 不需要新授权（号随插入写入）。
> 6. 发布时还在途中的命令，**等它的第一次尝试结束之后**，可以用原来的幂等键再发：这五条命令在发布之前不问 POL，请求哈希不变，问 POL 用的键由它们自己的键导出。
> 7. 不为过去发号：改动之前的对账单、资金记录，以及改动之前确认的贷项、调整与费用没有号；改动之前申请、发布之后确认的贷项与调整，改动之前登记、发布之后确认的费用，在确认时取号。期初余额与冲销永远不取号。
>
> 同样的步骤写在 `migrations/stl/000012_stl_settlement_numbers.sql` 的开头与仓库根目录的 `README.md`。

**七种单据在哪里取号、存在哪里。**

| 单据 | 类型 | 何时取号 | 存在 | 读取与事件 |
|---|---|---|---|---|
| 客户对账单 | `sales_statement` | `settlement.confirm` 确认一份销售对账单 | `brant_stl.settlement_statement.number`（`stl/000012`） | `GET /stl/settlement_statements/{id}`、`GET /stl/receivables/{id}` 的 `number`；订单结算位置的 `receivables[].number`；`settlement_confirmed.v1` 的 `number` |
| 供应商对账单 | `purchase_statement` | `settlement.confirm` 确认一份采购对账单 | 同一列 | 对账单读取、`GET /stl/payables/{id}` 的 `number`；订单结算位置的 `payables[].number`；同一事件 |
| 贷项通知 | `credit_note` | `credit.confirm` 确认（驳回不取号） | `brant_stl.credit_note.number` | `GET /stl/credit_notes/{id}` 的 `number`；对账单的 `credit_notes[].number`；CreditNoteRef v1 的 `Number`；`credit_confirmed.v1` 的 `credit_note_number` |
| 收款单 | `fund_receipt` | `fund.record` 登记钱进来的资金记录 | `brant_stl.fund_record.number` | `GET /stl/fund_records/{id}` 的 `number`；FundRecordRef v1 的 `Number`；`fund_recorded.v1` 的 `number` |
| 付款单 | `fund_payment` | `fund.record` 登记钱出去的资金记录 | 同一列 | 同上 |
| 费用单 | `charge` | `charge.confirm` | `brant_stl.charge.number` | `GET /stl/charges/{id}` 的 `number`；`charge_allocated.v1` 在费用有号时带 `number`（`charge.confirm` 不发事件） |
| 应付调整 | `payable_adjustment` | `payable_adjustment.confirm` 确认（驳回不取号） | `brant_stl.payable_adjustment.number` | 写入时没有按 ID 的读取（档案 V1.30 起有 `GET /stl/payable_adjustments/{id}`，随 #39 在 `main`）；应付与对账单的 `adjustments[].number`；`payable_adjustment_confirmed.v1` 的 `adjustment_number` |

号码由 POL 在处理器的准备阶段、STL 的事务之前发出，以执行人的身份，不指定序列，幂等键由命令名与命令的键导出，业务引用就是单据自己的标识。存一次，公司内唯一（每张表一个部分唯一索引），不可改（触发器）；单据没有号时读取里没有这个成员。命令没有新成员，请求哈希不变，回执里没有号码，OpenAPI 文件没有变（STL 的读取没有 200 响应的 schema）。STL 没有这些单据的分页列表，所以没有按号过滤；按号找用 `GET /pol/issued_numbers?number=`。（档案 V1.29 起有了，按调用者的数据范围，见工程契约 7.2。）贷项与调整的事件用 `credit_note_number`、`adjustment_number`，因为这两个事件的聚合是对账单，单写 `number` 会读成对账单的号；订单经营结果的来源与冲销事件仍只用 ID 指单据（封存快照的内容有哈希，加成员会改变新快照的哈希）。Context Map 的 R33 POL → STL 加了 `NumberIssue v1`；关系仍是 93 条。五条命令都是人工专属，AI 碰不到；STL 的系统消费方不执行这五条命令。

**谁执行。** `settlement.confirm`、`fund.record`、`charge.confirm`：资金（`treasury`）；`credit.confirm`、`payable_adjustment.confirm`：信用经理（`credit_manager`）。没有别的模板持有它们；岗位模板没有改，运维须知第 2 条说的是已分配岗位的人。

**评审轮修正的中等缺陷**：为一项已经结清的索赔补救退款，原来在准备阶段取了付款单号、事务才拒绝；现在准备阶段不加锁地读 STL 自己的补救结清记录，答同样的拒绝（`CLAIM_REMEDY_ALREADY_SETTLED`，`/args/remedy_id`），不取号。测试：第一次退款结清补救（PV-1），之后三次被拒，POL 一共只发了一个付款单号。

**范围之外的一处修正（`f4a90fc`，QLT）**：同一份新检验的两次记录（同一请求、两个键）同时到达，第一份提交而第二份在等受检对象的锁时，第二份在锁住受检对象之后再找一次这份检验，由它回答，不再被判 `INSPECTION_QUANTITY_EXCEEDED`。它取代了 `27fc6b6` 的权宜做法（把竞态测试挪到一个空的受检对象上）：竞态测试回到原来的受检对象上，并且被做成确定的。V1.23 记下的这一未决项因此关闭（6.9）。

**工作台要改的**（页面在前端仓库，这里只记后端给了什么）：对账单详情的 `number`——`kind: sales` 时是客户对账单号、`kind: purchase` 时是供应商对账单号——与它的 `credit_notes[].number`、`adjustments[].number`；应收与应付的 `number`（对账单的）与 `adjustments[].number`；订单结算位置的 `receivables[].number`、`payables[].number`；资金记录的 `number`——`direction: in` 时是收款单号、`out` 时是付款单号，`bank_reference` 仍标为银行的号；贷项的 `number`（申请中与驳回后没有）；费用的 `number`（确认之前没有），`source.reference` 仍标为开票方的号。五条命令不发 `sequence_ref`，回执里没有号码，命令之后重读；拒绝怎么显示见 5.6。编号页面上没有“没有命令取号”的类型了。

合并前在 `bbeba5e` 上执行的门禁（代码单元执行，容器以 100 个连接新建；`make check` 主导者另跑一次；档案单元没有重跑；#33 的远程运行见 [26_S7_DOCUMENT_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/26_S7_DOCUMENT_READS_EVIDENCE/03_github_actions.md)）：

{{num_settle_gates}}

合并前没有执行：`make race`、`make ai-eval-live`、`make eer-live`、负载。代码单元还把两个方向的二进制都实际跑过：本分支的测试在没有迁移的数据库上停在第一次读写改过的表（42703）；`4ae5dc6` 的测试在迁移后的数据库上停在它们碰到的第一条取号命令（对账单的确认与资金记录的登记，23000），迁移后旧行都在、都没有号。主导者用 `scripts/pg-prepare.sh` 把 `stl/000012` 应用到负责人演示数据库的一份副本上：第一次 1 个已应用，再执行一次 0 个；那里的单据类型目录报告 26 种单据都有命令取号。这是在真实演示数据上的一次运行，不是测试。

### 6.8 S7-12 的后续：MFG、STK、CLM 的 HTTP 读取，与本机测试容器的 100 个连接（在 `main`）

**在 `main`**：本机分支 `s7/12e-reads` 的十一个提交（`e8a3b36` 至 `1f770a4`，基于 `main` `9f5984a`）连同档案 V1.25 随拉取请求 #34（头提交 `bca670b`，32 项检查第一次运行即全部成功）于 2026-12-10T06:36:08Z 合并，合并提交 `1dfac74`，`main` 上的推送运行 48488684792 结论成功，16 项作业全部成功。有了它，`S7-12` 的验收（列表与详情读取显示正式编号）对全部 26 种单据成立，`S7-12` 为 `DONE_CI`。 这是 `ADR-BR-NUM-007` 那个单元，负责人 2026-12-09 说：“同意改成100，然后做三个模块的读取接口”。经一个独立代理的只读评审（不是人的评审）：没有高严重度的问题；它的意见在一轮修改（`b50fe29`、`9259a51`、`55e99d9`）里都已处理；库存流水的可见性按负责人 2026-12-10 的决定改（`1f770a4`，`ADR-BR-NUM-008`）。

**本机测试容器用 CI 的 100 个连接。** `scripts/dev-postgres.sh` 新建的容器默认 `max_connections` 100——GitHub 的服务容器用的就是镜像的默认值 100；本机比 CI 多给连接（原来是 300）两次掩盖了 CI 的失败（S4 执行报告的 `S4-D36`；拉取请求 #32）。`BRANT_PG_MAX_CONNECTIONS` 仍可覆盖；已有的容器保留它自己的设置。本机 `make integration SHARDS=4` 让四片与其余的包共用这一台服务器，CI 则每片一台：本机略严于 CI，对单个测试一样严。V1.23 起列为未决的这一项因此关闭。

**八条读取**（都记入审计；权限是各自上下文已有的读取权限 `mfg.read`、`stk.read`、`clm.read`，人、AI 与系统身份都可以读；只在上下文装配了时才有路由；读取目录共 165 条）：

| 读取 | 路由 | 给出什么 | 谁看得见 |
|---|---|---|---|
| `mfg.subcontract_order.list` | `GET /api/brant/v1/mfg/subcontracts` | 委外加工单一页，按签发时间倒序；过滤：状态、协作计划、外厂、订单、采购承诺、号码（精确）、`q`（ID 或号码） | 与按 ID 读取相同：签发人（所有人）与签发时的团队在调用者的数据范围之内 |
| `mfg.subcontract_order.get` | `GET /api/brant/v1/mfg/subcontracts/{id}` | 委外加工单，含号码、外厂、SKU 与规格修订、订单修订、签发人与时间、外厂的进度声明（S8 起也含料的交接 `handovers[]`：调用者看得见登记人的那些，另说明有没有被扣下的） | 同上 |
| `mfg.collaboration_plan.get` | `GET /api/brant/v1/mfg/collaboration_plans/{id}` | 协作计划：状态、外厂、备注、工序、物料责任 | 计划的所有人 |
| `stk.stock_movement.list` | `GET /api/brant/v1/stk/movements` | 库存流水一页，按流水的时间倒序；过滤：种类、单据类型（`stock_receipt`、`stock_issue`、`stock_adjustment`）、号码、结存的键、来源、时间段、`q` | 流水自己的所有人（`ADR-BR-NUM-008`） |
| `stk.stock_movement.get` | `GET /api/brant/v1/stk/movements/{id}` | 一条流水，含号码与成本：入库的成本层（含剩余量），出库的逐层分配与合计 | 同上 |
| `stk.stock_balance.get` | `GET /api/brant/v1/stk/balances/{sku_id}/{location_id}/{batch_id}/{custody_kind}` | 一份结存的数量（在手、占用、可用），不给流水 | 结存的所有人 |
| `clm.claim.list` | `GET /api/brant/v1/clm/claims` | 索赔一页，按立案时间倒序；过滤：状态、订单、客户、出运、号码、`q` | 立案人（所有人） |
| `clm.claim.get` | `GET /api/brant/v1/clm/claims/{id}` | 索赔，含号码、订单行、SKU 与规格修订、证据、退货、补救、结案 | 同上 |

看不见的对象与不存在的对象答得一样（`NOT_FOUND`，整份回答相同；索赔与 STL 引用索赔的命令都答在 `/claim_id`）。三个列表都没有“最近改动”的顺序（这些行不存改动时间），翻页按不变的键，所以稳定。迁移 `mfg/000003`、`stk/000003`、`clm/000003` 只建索引。

**号码在哪里看得见，已发号码通往哪里。** 委外加工单的号在 `GET /mfg/subcontracts/{id}` 与列表里，入库单、出库单、库存调整单的号在 `GET /stk/movements/{id}` 与列表里（`?document_type=` 选出哪一种单据），索赔的号在 `GET /clm/claims/{id}` 与列表里；三个列表都能按号精确过滤。已发号码的业务引用就是单据的标识，所以已发号码的一行可以打开：`subcontract_order` → `GET /mfg/subcontracts/{业务引用}`，`stock_receipt`、`stock_issue`、`stock_adjustment` → `GET /stk/movements/{业务引用}`，`claim` → `GET /clm/claims/{业务引用}`。已发号码的列表按公司（持有 `pol.read` 就看得见），单据的读取按单据自己的数据范围，所以链接对看不见那份单据的人答 404。

**库存流水的可见性（负责人 2026-12-10 的决定，`ADR-BR-NUM-008`）。** 读取单元的第一版让“看得见流水的所有人，或看得见它所在结存的所有人”的人看见一条流水；这样看得见一份结存的人会看到别人记的流水、它们的成本，以及 FUL 的出运行与 MFG 交接的各段。主导者建议、负责人同意（“同意，按你的建议改”）改成与其他单据一样：

- 一条库存流水，谁看得见它自己的所有人（记录它的人），谁就看得见它；按 ID 读取、列表、进程内的“一份结存的流水”都按这一条。看得见一份结存，不等于看得见它上面的流水；结存的读取只给数量。
- 自己的出库流水的分配（成本层 ID、数量、金额、币种、最小单位）与合计是这条流水自己的事实，照样可见；所取的那个成本层只作为引用——给出层 ID，开出这个层的入库流水 ID（`layer_movement_id`）只在调用者看得见那条入库流水时才给，不给那个层的单价、剩余量与入库时间。入库流水自己的成本层（含剩余量）照样给看得见它的人。
- 主导者另外定的（记录在案）：FUL 的出运读取与 STL 的订单经营结果在它们自己的单据里给出出运出库流水的 ID 与总成本——那是出运自己的成本——按那些单据的可见性，维持原样。

**运维须知。** 这一单元没有新的命令、权限、岗位与授权。三个迁移只建索引，用的是 `CREATE INDEX`（不是 `CONCURRENTLY`）：`brant-migrate` 在一个事务里执行一个文件，所以 `brant_mfg.subcontract_order`、`brant_stk.stock_movement`、`brant_clm.claim_case` 各从文件里第一个建索引的语句起持 `SHARE` 锁，直到文件提交（`brant-migrate` 不设 `lock_timeout`）。那段时间这三张表都不能写——写它们的命令（包括出运确认与物料交接写下库存流水）都等着——读不受影响；表越大，时间越长。三个文件都不改列，授权文件 `deploy/postgres/10_app_grants.sql` 没有变。主导者另外说明：在演示数据里，只有持有包含 `mfg.read`、`stk.read`、`clm.read` 的岗位模板的操作者能用这些读取（十五个人工岗位模板都持有这三项权限）；演示里手工授权的操作者不能。

合并前在 `1f770a4` 上执行的门禁（代码单元执行，容器由改过的脚本以默认的 100 个连接新建；`make check` 主导者另跑一次；档案单元没有重跑；#34 的远程运行见 [27_AI_RUNNER_STOP_EVIDENCE](../09_IMPLEMENTATION_PLAN/27_AI_RUNNER_STOP_EVIDENCE/03_github_actions.md)）：

{{num_reads_unit_gates}}

合并前没有执行：`make race`、`make load`、`make drill`、`make ai-eval-live`、`make eer-live`。主导者用 `scripts/pg-prepare.sh` 把三个迁移应用到负责人演示数据库的一份副本上：第一次 3 个已应用，再执行一次 0 个。这是在真实演示数据上的一次运行，不是测试。

### 6.9 还开着的

- **此前已取号的五条命令保留 `sequence_ref`。** `quote.activate`、`quote.replace` 的序列是报价商业文档的一部分，冻结时封存、进入业务哈希，也是 Q01 工具 `quote.save_draft` 的成员：改成可选会改变工具的 schema，Q01 的钉住值会移动，而且规则要在冻结时而不是生效时解析。`purchase.commitment.issue`、`shipment_document.prepare`、`order.document.generate` 绑定它们指定的序列（事务里的 ConfigGuard、单据的绑定、提交证据）；第 1 批已让 POL 的进程内回执说出发号的序列修订（`NumberReceipt`），剩下的是这三个处理器改用它，以及三份 OpenAPI schema 去掉一个必填成员。没有定、没有建。
- 已有两条在用规则的老公司里，这五条命令指定其中一条仍能发号；那里要不要也拒绝，没有定。
- 订单读取里的 `number` 保持为报价的号（事件不能跟着改义）；迁移把已有销售合同的号抄到订单上。代码单元把这两点交主导者定夺；写本文件时代码就是这样。
- **`quote.formalize` 的准备阶段**（`S3-04`，2026-11-11）仍在事务之前的查找里运行上游守卫（CAT、CST、POL 等，`FOR SHARE`），正是 3.8 从 `S7-12` 的命令里去掉的那种做法。它不在 `S7-12` 之内，没有改；要不要单列一项，没有定。
- **评测族 `an06` 偶尔丢一次试次。** 代码单元的分析：评测框架为每个 `an06` 试次的 `brant-api` 先向内核要一个空闲端口、立即关掉，再把端口号交给 `brant-api`；`brant-api` 要在打开数据库连接池、校验签发方之后才绑定，这段时间里这个临时端口可能被别的连接或监听占去（“address already in use”）。`an06` 是唯一自己启动 `brant-api`（每个试次两次）的评测族，所以只有它会这样。`c1b38ea` 之前的两次运行各丢了一次 `an06` 试次（84／85），`c1b38ea` 上第一次运行 85／85。框架没有改；可选的改法（失败后换端口重试、在临时端口范围之外选端口、让 `brant-api` 自己绑定并报出地址）都还没有定。
- 改动之前已核实的交付在发布之后核实它的更正时取号（代码单元的选择；另一种是永不取号，需要标记改动之前的交付）。代码单元把它交主导者定夺。
- **STK 对同一个键的并发重发答 `BUSINESS_KEY_CONFLICT`，而不是重放第一次的回答**（发布之前就是这样）：账本的重放检查在锁余额之前做，而 STK 不论键是什么都拒绝已被占用的流水 ID。运维须知第 6 条据此要求等第一次尝试结束再重发。没有改，没有定。
- **已关闭**：QLT 对一份新检验的并发重复记录被拒而不是得到回答——V1.23 记下的这一项由 `f4a90fc` 修正（6.7），随第 4 批进入 `main`。
- **已关闭（档案 V1.26）**：偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential`（拉取请求 #22 与 #32 的运行里各失败一次，结束记录 `verifying`／`INTERNAL`）。原因查明是 AI 运行器的一处竞争，与 `S7-12` 无关：`brant-worker` 收到 SIGTERM 时取消了一轮里每个调用所用的上下文，停止恰好落在 `goal.verify` 提交之后时，接下来的读取以 `context canceled` 失败、记为 `INTERNAL`。修正改了运行器的停止：做完进行中的写入、不再开始新的（S4 执行报告第 15 节）。修正随拉取请求 #35 在 `main`（合并提交 `6084795`）；证据见 [27_AI_RUNNER_STOP_EVIDENCE](../09_IMPLEMENTATION_PLAN/27_AI_RUNNER_STOP_EVIDENCE/README.md)。
- **已定**：本机的测试容器用 CI 的 100 个连接（负责人 2026-12-09；6.8）。MFG、STK、CLM 的 HTTP 读取也已建成，随 #34 在 `main`（6.8）。
- **`S7-12` 为 `DONE_CI`**：四批（#30—#33）与读取（#34）都在 `main`，每一次合并都有成功的远程运行。不属于 `S7-12` 的：`S7-11` 的工作台“单据编号”页面（在前端仓库；V1.39 起由只在本机跑的浏览器回归验收，`S7-11` 是 `DONE_LOCAL`）。
- 读取单元留下的：没有结存的列表（只有按键读取一份结存）；委外加工单的读取当时不含物料交接（它们有自己的所有人；S8 起按登记人的可见性给出，看不见的只说有）；三个列表都没有“最近改动”的顺序。

## 07 证据与关联 {#s7}

- 机制的代码与测试：在 `main`，拉取请求 #28（合并提交 `d5d9eec`）；合并前的本机门禁与当时的源码快照见 [20_S7_NUMBERING_EVIDENCE](../09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE/README.md)。
- 编号页面后端的代码与测试：在 `main`，拉取请求 #29（合并提交 `fecde75`）；合并前的本机门禁与当时的源码快照见 [21_S7_NUMBERING_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/21_S7_NUMBERING_READS_EVIDENCE/README.md)，#29 的远程运行见 [22_S7_SALES_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/22_S7_SALES_NUMBERS_EVIDENCE/03_github_actions.md)。
- S7-12 第 1 批的代码与测试：在 `main`，拉取请求 #30（合并提交 `17ec313`）；合并前的本机门禁、运维须知与当时的源码快照见 [22_S7_SALES_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/22_S7_SALES_NUMBERS_EVIDENCE/README.md)，#30 的远程运行见 [23_S7_PURCHASE_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/23_S7_PURCHASE_NUMBERS_EVIDENCE/03_github_actions.md)。
- S7-12 第 2 批的代码与测试：在 `main`，拉取请求 #31（合并提交 `d3ab79f`）；合并前的本机门禁、运维须知与当时的源码快照见 [23_S7_PURCHASE_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/23_S7_PURCHASE_NUMBERS_EVIDENCE/README.md)，#31 的运行见 [24_S7_FULFILMENT_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/24_S7_FULFILMENT_NUMBERS_EVIDENCE/03_github_actions.md)。
- S7-12 第 3 批的代码与测试：在 `main`，拉取请求 #32（合并提交 `d0be7dd`）；合并前的本机门禁、运维须知与当时的源码快照见 [24_S7_FULFILMENT_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/24_S7_FULFILMENT_NUMBERS_EVIDENCE/README.md)，#32 的运行见 [25_S7_SETTLEMENT_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/25_S7_SETTLEMENT_NUMBERS_EVIDENCE/03_github_actions.md)。
- S7-12 第 4 批的代码与测试：在 `main`，拉取请求 #33（合并提交 `9f5984a`）；合并前的本机门禁、运维须知与当时的源码快照见 [25_S7_SETTLEMENT_NUMBERS_EVIDENCE](../09_IMPLEMENTATION_PLAN/25_S7_SETTLEMENT_NUMBERS_EVIDENCE/README.md)，#33 的运行见 [26_S7_DOCUMENT_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/26_S7_DOCUMENT_READS_EVIDENCE/03_github_actions.md)。
- MFG、STK、CLM 读取的代码与测试：在 `main`，拉取请求 #34（合并提交 `1dfac74`）；合并前的本机门禁、脚本化评测的 `summary.md` 与 `report.json`、运维须知与当时的源码快照见 [26_S7_DOCUMENT_READS_EVIDENCE](../09_IMPLEMENTATION_PLAN/26_S7_DOCUMENT_READS_EVIDENCE/README.md)，#34 的运行见 [27_AI_RUNNER_STOP_EVIDENCE](../09_IMPLEMENTATION_PLAN/27_AI_RUNNER_STOP_EVIDENCE/03_github_actions.md)。
- 旧结论所在：[S4 执行报告](../09_IMPLEMENTATION_PLAN/10_IDP_Brant_S4_Execution_Report_V0.1.html)的 `IG-09` 一行与 `S4-D21`；[迁移就绪度](../08_ENGINEERING_READINESS/01_IDP_Brant_Go_Migration_Readiness_V0.1.html)的集成门禁表。
- 规则所在：战术模型的 `POL-AGG-DocumentNumberSequence`、`POL-INV-005` 与 `POL-INV-008`，以及 `INQ-AGG-CustomerRfq`、`TRD-AGG-SalesOrder`、`SUP-AGG-SupplierRfq`、`PUR-AGG-PurchaseCommitment`、`PUR-AGG-SupplierDelivery`、`MFG-AGG-SubcontractOrder`、`MFG-AGG-CollaborationPlan`、`QLT-AGG-Inspection`、`FUL-AGG-Shipment`、`CNX-AGG-DeclarationCase`、`STK-AGG-StockLedger`、`CLM-AGG-ClaimCase`、`STL-AGG-SettlementStatement`、`STL-AGG-FundRecord`、`STL-AGG-Charge` 的备注（[战术 DDD](01_IDP_Brant_DDD_Domain_Design_Master_V0.1.html)）；`ADR-BR-IMP-001` 的平台复用一条（[12 阶段](../12_GO_FIRST_ALIGNMENT/01_ADR_BR_IMP_001_Go_Backend_Baseline.md)）。
- 本文件的结构化数据：`00_START_HERE/tools/data/document_numbering_design.json`；构建器校验其中的类型登记、命令与岗位同代码和设计源一致。

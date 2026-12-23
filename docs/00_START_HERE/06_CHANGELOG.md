# IDP Brant 主档案变更记录

## V1.39 · 2026-12-23

- 新增《S7 与 S8 执行报告 V0.1》（09 阶段 40 号）、《G0—G5 签核包 V0.1》（42 号，没有替任何人签）、证据目录 41_S7_S8_EVIDENCE（拉取请求 #48—#67 的运行、本机门禁、演练、源码快照）。
- 登记 #51—#67 的工作：S7-05、S7-07、S7-08、S8-01、S8-02 为 DONE_CI；S7-06 与 S7-11 为 DONE_LOCAL（工作台在另一个仓库，浏览器回归在本机通过，见执行报告第 13 章）；S7-09、S8-03、S8-04 为 PARTIAL，缺的外部条件逐项写明。
- 第 19 个限界上下文 ICO（集团两家公司之间）进入上下文地图、战术模型、统一语言与图纸；它没有经过模拟评审，页面上写明。
- R1 支持矩阵、发布规格与产品手册按代码 1a49e26 修订；写明旧提交的实测原样保留。
- 服装插件设计文件第 11 章：NB-02、05、06、08、09、10 已建，NB-13 补上一半；S4 报告里 PDF 解压没有上限的残留风险已处理。
- 构建检查跟上代码：换行的编号目录、跨上下文的审计读取、任务系统身份的权限、随别的权限走的命令。
- 限制：真实模型上的评测停在 2026-11-23；没有真实客户、银行、保险公司、海关税务渠道、生产主机与真人签核；工作台的代码不在本仓库；数据都是合成的。

## V1.38 · 2026-12-22 · 采购条款的列表读取在 main

基于 `main` 的 `234b62b`。

### 一、决定
- 负责人 2026-12-22 的话：“然后给采购条款加列表接口”。此前采购条款只有按 ID 的读取，没有列表，页面列不出来供人选。

### 二、已建成，已在 main
- GET /sup/purchase_terms：调用者看得到的采购条款，最近改动的在前，可按 supplier_id 和最新修订的 status 过滤；每项给出来源报盘及其修订、有效期与有效方式、行数和现行修订（没有为 0），不给价格，价格在按 ID 的读取里；权限 sup.read，审计名 purchase_terms.list。
- 按 ID 的读取 GET /sup/purchase_terms/{id} 的 200 响应在 OpenAPI 候选里有了 schema，回答没有变。
- 可见范围没有放宽，列表和按 ID 的读取同一条规则；没有迁移、命令、权限或状态的变化。全文在工程契约 7.8；Context Map 的 SUP 查询多了一项。
- 它随拉取请求 #49（头提交 03ee11f，32 项检查全部成功）于 2026-12-22T10:28:16Z 进入 main（合并提交 234b62b，推送运行 51034181209 成功，16 项作业）。
- 门禁：代码 03ee11f 上 make check 0；集成 1096 个 bootstrap 测试（281＋270＋265＋280）与 222 个包退出 0（四个分片，墙钟 14m04s）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。

### 三、已在 main
- 档案 V1.37 随拉取请求 #48（头提交 4f52f68，32 项检查全部成功）于 2026-12-22T09:30:45Z 进入 main（合并提交 caeee13，推送运行 51022834239 成功，16 项作业）。

### 四、还开着的（记为未决，不是决定）
- 信用例外与额度申请的列表说不出调用者的审批档位够不够。
- 本版自己的提交写入时没有推送，没有远程运行。G0—G5 仍为 NO-GO。

## V1.37 · 2026-12-22 · 待审批事项的读取在 main；main 的一次失败与修正

基于 `main` 的 `31d0cd3`。本版没有自己的代码，没有迁移、契约、命令、权限或状态的变化。

### 一、已在 main
- 档案 V1.36 与待审批事项的读取随拉取请求 #46（头提交 eed4155，32 项检查全部成功）于 2026-12-22T08:09:12Z 进入 main（合并提交 5a22e53；推送运行 51007399380 失败，16 项作业成功 14 项：竞态作业里 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 失败，汇总作业随之失败）。
- 拉取请求 #47（头提交 20691fb，32 项检查全部成功）于 2026-12-22T08:59:01Z 进入 main（合并提交 31d0cd3，推送运行 51016602796 成功，16/16 项作业）。

### 二、那次失败
- 失败与 #46 的改动无关：这个测试的 HTTP/2 服务收到请求头就开始处理，连接在请求体中途断开时，把读到的一部分也算成“完整收到”，是否发生取决于时机。拉取请求 #43 修过同一个测试（写失败的布置时机），没有修到这一处。
- 现在只有请求体读完且没有错误才算完整收到；只改测试，模型适配器没有变。本机：修复前并行 6 组各 60 次的竞态运行有 3 组失败，修复后 6 组各 200 次全部通过，CI=true make check 退出 0；集成测试没有在本机为它重跑，由 CI 执行。

### 三、还开着的（记为未决，不是决定）
- 信用例外与额度申请的列表说不出调用者的审批档位够不够。
- 本版自己的提交写入时没有推送，没有远程运行。没有独立评审。G0—G5 仍为 NO-GO。

## V1.36 · 2026-12-22 · 待审批事项的读取（本机分支，不在 main）；出运单证的读取在 main

本机分支 `ui/pending-approvals`：一个代码提交 `ff33eab`（基于 `1b1b7db`）。

### 一、决定
- 负责人 2026-12-22 同意的方案：“好，先把待审批列表做全，审批按钮下一轮再加”。

### 二、已建成
- 五个新列表：订单变更 GET /trd/order_amendments、采购订单变更 GET /pur/purchase_commitment_changes、已交货物处置 GET /pur/purchase_commitment_dispositions、商业放行 GET /ful/commercial_releases（payment_blocked=true 只留被付款条件挡住的）、替代料 GET /cst/cost_bom_substitutions；报价和订单列表多了 awaiting_decision（哪次审核在等、谁提交、何时，报价还说是否只差毛利例外），采购承诺列表多了申请人；GET /auth/permissions 只回答调用者本人的权限。
- caller_involved 说调用者参与过这件事，决定命令会因独立性拒绝；能不能批仍由决定命令当时判定。
- 可见范围没有放宽，每个列表和它按 ID 的读取同一条规则；没有迁移、命令、权限或状态的变化。全文在工程契约 7.7；Context Map 的 TRD、PUR、FUL、CST 查询多了五项，授权底座（AUTH）登记为平台提供方，带一项查询；构建检查“读取权限是 <上下文>.read”只对这一项写明例外，因为它不对应任何权限。
- 门禁：代码 ff33eab 上 make check 0；集成 1095 个 bootstrap 测试（281＋270＋265＋279）与 222 个包退出 0（容器 brant-pg16-approvals，100 个连接，墙钟 12m35s）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。此前在修正前的代码上跑过一次全量集成（2026-12-22T07:17:24Z—07:31:26Z），1095 个测试中 1 个失败：TestGoodsFlowReadsAnswerWhatTheirSchemasSay，受限的采购承诺条目多给了 caller_involved。已修正，上面是修正后的结果。

### 三、已在 main
- 档案 V1.35 与出运单证的读取随拉取请求 #45（头提交 7b5b5f0，32 项检查全部成功）于 2026-12-22T06:43:17Z 进入 main（合并提交 1b1b7db，推送运行 50992983848 成功，16 项作业）。

### 四、还开着的（记为未决，不是决定）
- 审批按钮（下一轮，先做采购订单与采购订单变更）、批量审批与通知不在这一轮。
- 本版自己的提交写入时没有推送，没有远程运行。G0—G5 仍为 NO-GO。

## V1.35 · 2026-12-22 · 出运单证的读取（本机分支，不在 main）；报价列表的过滤在 main

本机分支 `ful/document-set-reads`：一个代码提交 `851d9ee`（基于 `d6d16d8`）。

### 一、决定
- 负责人 2026-12-22 同意的方案：“好，按方案做，看得到出运单就看得到单证”。

### 二、已建成
- 新读取 GET /ful/document_sets（ful.shipment_document_set.list）：每张出运单一个单证集，每项给出各单证的现行版本与号、签发次数；单证集、渲染正文、保险与 EVD 文件四条读取有了 200 响应 schema；单证集的视图多了状态、出运单号与状态、客户，以及提单与产地证登记的内容。
- 看得到出运单（或单证集）的人都读得到它的单证集、渲染正文与保险；命令的范围没有变，仍是单证集自己的责任人与团队；EVD 文件仍按 EVD 自己的规则。
- 列表按建立时间排，不说有没有差异（差异在读单证集时由服务端当场核对）；没有迁移、命令、权限或状态的变化。全文在工程契约 7.6；Context Map 的 FUL 查询多了 `ful.shipment_document_set.list`。
- 测试：`TestDocumentSetsAreSeenWithTheirShipment`、`TestDocumentSetReadsAnswerWhatTheirSchemasSay`。
- 门禁：代码 851d9ee 上 make check 0；集成 1090 个 bootstrap 测试（280＋268＋264＋278）与 222 个包退出 0（容器 brant-pg16-docs，100 个连接，墙钟 16m46s）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。

### 三、已在 main
- 档案 V1.34 与报价列表的过滤随拉取请求 #44（头提交 7c4cdd3，32 项检查全部成功）于 2026-12-22T05:45:46Z 进入 main（合并提交 d6d16d8，推送运行 50983896618 成功，16 项作业）。

### 四、还开着的（记为未决，不是决定）
- 正文是纯文本，没有 PDF 版式；页面上的编制、签发与放单不在这一轮。
- 本版自己的提交写入时没有推送，没有远程运行。G0—G5 仍为 NO-GO。

## V1.34 · 2026-12-22 · 报价列表只看已过期的过滤（本机分支，不在 main）；报价列表的有效期在 main

本机分支 `ui/quote-list-expired-filter`：一个代码提交 `af23e91`（基于 `093df72`），与 `main` `59fa40c` 合并为 `17a7d08`。

### 一、决定
- 负责人 2026-12-22：“给报价列表加上只看已过期的筛选”。

### 二、已建成
- 报价列表 GET /trd/quotes 多了过滤 active_expired=true：只留生效中的修订在这一页的 checked_at 已过有效期的报价，在查询里按判定每项 active_expired 的同一时刻过滤。与状态（最新修订的）、客户、询价、awaiting_response 和看见的规则同时起作用；true 以外的值答 422；每一页按自己的时刻判定；没有迁移、命令、权限或状态的变化。全文在工程契约 7.5。
- 测试：`TestQuoteListSaysWhetherTheActiveRevisionExpired` 增加过滤、翻页、合用与看见的规则。
- 门禁：代码 af23e91 上 make check 0；集成 1088 个 bootstrap 测试（280＋268＋262＋278）与 222 个包退出 0（容器 brant-pg16-qef，100 个连接，墙钟 13 分 29 秒）；与 main 合并后的 17a7d08 上 make check 0（与 af23e91 相比只多 #43 改的那个测试文件）；没有跑脚本化评测（没有改 AI 的产品代码）；没有独立评审。

### 三、已在 main
- 档案 V1.33 与报价列表的有效期随拉取请求 #42（头提交 8c4271f；推送运行 50975508433 第一次在“other packages”失败于一个与它无关的旧测试，只重跑失败的作业后 32 项检查全部成功）于 2026-12-22T05:05:06Z 进入 main（合并提交 093df72，推送运行 50977695347 成功，16 项作业）。
- 那个旧测试 TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent 的时序问题（写失败由另一个 goroutine 布置，整个请求可能先发完）随拉取请求 #43（只改测试，头提交 c3850b0，32 项检查全部成功）于 2026-12-22T05:25:22Z 进入 main（合并提交 59fa40c）。

### 四、还开着的（记为未决，不是决定）
- 还没有生效的修订过了有效期，读取不说，也过滤不出来。
- 本版自己的提交写入时没有推送，没有远程运行。G0—G5 仍为 NO-GO。

## V1.33 · 2026-12-21 · 报价列表说明生效修订是否过期（本机分支，不在 main）；五个页面的读取在 main

基于 `main` `84718eb`（拉取请求 #41 的合并）上的本机分支 `ui/quote-list-expiry`，一个代码提交 `f1bd94e`。

### 一、决定
- 负责人 2026-12-21 先说“好，给过期报价加上‘已过期’标记”（只改前端的报价详情页，用 quote.ready），再说“好，把报价列表也加上‘已过期’标记”。

### 二、已建成
- 报价列表 GET /trd/quotes（trd.quote.list）每项多了 active_expires_at（生效中的修订的有效期终点；没有生效修订时不出现）与 active_expired（在这一页的 checked_at 是否已到，checked_at ≥ 有效期终点，与 quote.ready 的 QUOTE_EXPIRED 同一规则），整页多了 checked_at。只说生效中的修订，不说后来的草稿，也不说还没有生效的已冻结、待审核修订；过滤、顺序、翻页与看见的规则不变；没有迁移、命令、权限或状态的变化。
- 对已有调用者只是多了成员。全文在工程契约 7.5。
- 测试 `TestQuoteListSaysWhetherTheActiveRevisionExpired`（PostgreSQL 16）。
- 门禁：make check 0；集成 1088 个 bootstrap 测试（280＋268＋262＋278）与 222 个包退出 0（容器 brant-pg16-qle，100 个连接，墙钟 11 分 15 秒）；没有跑脚本化评测（没有改 AI 的包）；没有独立评审。

### 三、V1.32 在 main
- 档案 V1.32 与五个页面的读取随拉取请求 #41（头提交 2add565，32 项检查第一次运行即全部成功）于 2026-12-21T12:46:03Z 进入 main（合并提交 84718eb，推送运行 50803718763 成功，16 项作业）；分支的推送运行 50800780787 与拉取请求运行 50800825930 都是第一次尝试即成功。

### 四、还开着的（记为未决，不是决定）
- 不能按是否过期过滤；还没有生效的修订过了有效期，读取不说。
- 本版自己的提交写入时没有推送，没有远程运行。G0—G5 仍为 NO-GO。

## V1.32 · 2026-12-21 · 贸易合规、出口许可、退税与进项发票、客户信用、订单损益页面的读取（本机分支，不在 main）；AI 执行器的修正在 main

基于 `main` `d29b41a`（拉取请求 #40 的合并）上的两条本机分支：`ui/ui-reads-c`，十个代码提交（第一轮 `d58617f`、`67b47b5`、`42a23dd`、`49e99bf`、`2c2d932`、`b2afeab`；评审轮 `d679c2f`、`c590cf8`、`29e081a`、`550649c`）；`ui/ui-reads-d`，十一个代码提交（第一轮 `f0f1069`、`8acaad9`、`0a8fece`、`9d9611b`、`b4fb9e4`、`817fdbc`、`5148875`、`0efdae5`；评审轮 `01c5797`、`627c261`；再评审后 `174507e`）。主导者把两者合并为 `9d06d01`（没有文本冲突，契约重新生成与合并的相同），本版在那之上。档案单元只改文档；代码是两个代码单元的，**没有推送、不在 `main`、没有远程运行**。

### 运维须知（随这部分代码发布时生效）
1. 迁移 `cnx/000013` 与 `stl/000014` **只建索引**，用的是 `CREATE INDEX`（不是 `CONCURRENTLY`）；一个文件在一个事务里执行。`cnx/000013` 在合规检查、许可证、采购发票、退税案（两个）与期初退税材料上建六个索引，`stl/000014` 在额度申请、占用（两个）、信用决定、经营结果与经营结果快照上建六个索引；一个文件涉及的表要到它的索引都建完、文件提交才能写。读不受影响。
2. 不改列，授权文件没有变；没有新的命令、权限或岗位。
3. `stl/000014` 在单元里原地改过两次；只有代码单元的容器应用过早先的版本；演示库（在 `d29b41a`）没有迁移到这些分支。
4. CNX 的许可证、采购发票、退税案、期初退税材料四条列表对已有调用者答一页（默认 50），未知或多余的查询参数答 422，采购发票一项的 `supplier_name` 改为 `supplier.name`。

### 一、决定
- 主导者 2026-12-16 收尾时的交接（建议先查 AI 并发问题的那一份）列的其他待办里有“客户信用、订单损益、出口许可、退税、贸易合规这几个页面（缺读取接口）”；负责人 2026-12-21：“做缺读取接口的那几个页面”。主导者分成两个后端单元同时做：`ui-reads-c`（CNX，PTY 筛查读取的 schema）与 `ui-reads-d`（STL）。
- 主导者对两个单元留下的问题的决定：发票一项的 `supplier_name` 改为 `supplier.name`（没有找到调用者）；旧列表有推出成员的地方保留（许可证的用量与状态、期初材料的视图）；合规检查一项给最新的评估与决定（`current_*_id` 说明是否当前）；发票金额是发票写明的十进制文本（带 `currency_code` 与 `minor_units`）。
- 主导者在 `ui-reads-d` 的评审之后的决定：TRD 发布 `OrderSightSetLookups.ReadableOrderSet`，STL 的 `order_result.list` 在 SQL 里按它过滤，没有它就失败；客户信用列表去掉同事信用命令的时刻，按最新额度版本的发布排序。

### 二、已建成（两个代码单元，合并为 `9d06d01`）
- 七条新读取登记进读取目录（由 178 条变为 185 条）：`cnx.trade_compliance.list`（`GET /cnx/trade_compliance_checks`）、`stl.customer_credit.list`、`stl.credit_limit_request.list`、`stl.credit_limit_request.get`、`stl.credit_reservation.list`、`stl.credit_decision.list`、`stl.order_result.list`。看见的规则从按 ID 读取读出：合规检查按开立人的数据范围；客户信用根对每个持有 `stl.read` 的人；额度申请、占用、信用决定按各自的所有人；经营结果按 TRD 对订单的可见性。全文见工程契约 7.4。
- CNX 的 `export_license.list`、`purchase_invoice.list`、`tax_refund_case.list`、`tax_opening.list` 名字不变，由一次给出全公司的全部改为分页（默认 50、最多 200，最后改动倒序，期初材料按记录时间倒序，有过滤，查询受检），仍是全公司的。
- CNX、PTY、STL 11 条已有读取有了 200 响应 schema（STL 的 `credit_decisions/{id}`、`orders/{id}/result`；CNX 的许可证、按出运的许可证、采购发票、退税案、期初材料的按 ID 读取与按法规、按名单的合规读取；PTY 的筛查与到期筛查）；现在只剩 STL 的付款计划复核、CNX 的证书适用性、PTY 的交易档案没有。档案单元对照 `d29b41a` 按 JSON 比较过 OpenAPI：620 条路径变为 627 条，多了 7 条，改了 15 条，没有删掉的，组件不变。
- TRD 的进程内查找 `OrderSightSetLookups`：Context Map 的 R32（TRD→STL）在 `OrderCommercialSnapshot v1` 旁登记它；STL 不再用 `OrderSightLookups`。`make allowlist` 只改了表头的哈希。
- 对已有调用者的变化（之前 → 之后）只在 CNX 的四条列表：全部 → 前 50 个与 `next`；按登记、导入、开立倒序或按截止正序 → 按最后改动（或记录）倒序；`"licenses": []` 等 → `{"ok": true}`；忽略查询 → 未知、重复或空的参数 422；项多了成员，发票的 `supplier_name` → `supplier.name`；一张快照 → 每页单独读取；契约不再写 404；进程内的 `Licenses` 等 → 返回一页的 `ListLicenses` 等。`GET /cnx/tax_refund_cases/{id}` 多了 `minor_units`（只在写明币种时）。STL 没有已有的回答改变。
- **评审**（两个独立代理只读，不是人的评审）：`ui-reads-c` 没有正确性或可见性缺陷，四个低级问题都改了——每项一次查询改为一页固定几条语句（约 3,000 行、首页 200 项的中位数：合规检查 96 → 26 ms、许可证 90 → 9 ms、期初材料 79 → 6 ms）、有效期边界的测试、`*_minor` 旁的最小单位（`29e081a` 让三个已有测试失败，`550649c` 改为只在写明币种时给出）、号码过滤的措辞；交接没有记载对这一修改轮的再评审。`ui-reads-d`：中等（经营结果列表在 SQL 之后才判定 TRD 的可见性，扫描到界限时游标点名调用者读不到的订单的结果）、低级（客户信用透露同事信用命令的时刻）与几处小问题，在 `01c5797`、`627c261` 里改了；再评审认为修正正确、没有泄露，补了一处测试缺口（`174507e`）。
- 门禁（**代码单元**与**主导者**；档案单元没有重跑）：`ui-reads-c` 在 `550649c` 上 `CI=true make check` 0、`CI=true make integration PG_PORT=56891 SHARDS=4` 0（1081 个 bootstrap 测试，277＋267＋259＋278，与 222 个包，墙钟 10 分 55 秒）；`ui-reads-d` 在 `627c261` 上 `make check` 0、集成 0（1079 个，278＋265＋259＋277，与 222 个包，墙钟 12 分 38 秒），在 `174507e` 上 `make check` 0 与它的六个集成测试通过；**主导者**在合并后的 `9d06d01` 上 `CI=true make check` 0（lint 0 issues，dependency-check 无违规，89 条上下文关系）、`CI=true make integration PG_PORT=58897 SHARDS=4` 0（容器 `brant-pg16-cd`，PostgreSQL 16.12，100 个连接：1087 个 bootstrap 测试，280＋267＋262＋278，与 222 个包，2026-12-21T11:06:40Z—11:18:10Z，墙钟 11 分 30 秒）。没有执行：`make ai-eval`（`internal/ai/` 没有变）、`make race`、真实模型与 EER 的套件、负载、GitHub Actions。

### 三、V1.31 在 main
- 档案 V1.31 与 AI 执行器的修正已随拉取请求 [#40](https://github.com/idp-xyz/idp-brantgo/pull/40)（头提交 `d7fb42e`，32 项检查全部成功；分支的推送运行 50760796855 与拉取请求运行 50760808211 都是第一次尝试即成功）于 2026-12-21T08:49:03Z 进入 `main`，合并提交 `d29b41a`，`main` 上的推送运行 [50763594679](https://github.com/idp-xyz/idp-brantgo/actions/runs/50763594679) 结论成功，16 项作业全部成功。主导者随后把演示环境升级到 `d29b41a`（没有迁移）。

### 四、还开着的（记为未决，不是决定）
- TRD 的可读订单集合每页重算，走顺序扫描：10 万张订单时每页 26—27 ms（报价的所有人上没有索引；以后的 TRD 迁移可以加，或在一次翻阅的几页之间缓存）。客户信用列表每页给公司的全部客户排序（2 万个约 10 ms，跨两张表，没有索引能用）。
- CNX 按不是列的值过滤（发票的供应商与开票日、检查最新评估的结论、法规与名单、退税案的税期、许可证的状态与有效期）与每个 `q` 要走公司的列表索引；没有表达式或部分索引，没有在大数据上量过。
- 还没有 schema 的读取：STL 的付款计划复核、CNX 的证书适用性、PTY 的交易档案；按法规、按名单与到期筛查三条按对象的列表不分页。
- 页面还显示不了的：名字（只有 ID）；跨主体的筛查结论列表；列表里发票逐个匹配的状态与逐行凭证余额、退税案的两个差额、客户的敞口与可用额度、订单的实时损益与关闭条件；没有结果行的订单；期初材料按期间、检查按现在的状态、许可证按持证人或最终用户、经营结果按客户或“已重开”的过滤；信用对象与经营结果没有单据号。
- V1.31 列的各项照旧；V1.29 列的“`orders/{id}/result`、`credit_decisions/{id}` 没有类型”与“CNX 的其他列表不分页、没有类型”由本版关闭。

### 五、文档改了哪里
- Context Map：CNX 与 STL 的 `queries` 加七条读取；R32 的契约加 `OrderSightSetLookups`。读取条目没有描述一栏，四条改为分页的 CNX 列表的条目不变。`make allowlist` 只改了表头的哈希。
- 工程契约页：新的 7.4；7.2 三处现在不对的话（还没有 schema 的读取、`orders/{id}/result` 与 `credit_decisions/{id}` 没有类型、CNX 的其他列表不分页）加了指向 7.4。
- 错误码目录：`SCHEMA_INVALID`（四条 CNX 列表检查查询）、`NOT_FOUND`（额度申请的按 ID 读取；四条列表不写 404）、`REFERENCE_INVALID`（合规检查列表不解封评估文件）。
- 战术模型：`CNX-AGG-TradeComplianceCheck`、`CNX-AGG-ExportLicense`、`CNX-AGG-PurchaseInvoice`、`CNX-AGG-TaxRefundCase`（含期初材料）、`PTY-AGG-PartyScreening`、`STL-AGG-CustomerCredit`、`STL-AGG-OrderResult`、`TRD-AGG-SalesOrder` 的备注；`TSK-AGG-ActionExecution` 里 V1.31 的备注改为在 `main`。
- 《单据编号设计 V0.1》：没有改——这些读取的对象都不取我方的单据号（合规筛查、退税案、信用决定本来就列在不取号的一栏；许可证与进项发票的号是签发方与开票方的），它说的没有因此变得不对。
- S4 执行报告：开头的后记与第 17 节写明 V1.31 随 #40 进入 `main`。
- 实施总计划（`S7` 一节的日期、V1.31 在 `main`、`S7-06` 的表加一行）、WBS（`S7-06` 的说明加 V1.32 一段，仍为 `PARTIAL`，没有新增 WBS 项）、两份 README（根目录 README 加了这两个迁移的升级须知）、本变更记录。

### 六、构建器与证据
- 构建器：版本 1.32；新增证据目录 33 的文件检查，源码快照先对照 33 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/33_UI_COMPLIANCE_CREDIT_READS_EVIDENCE`：#40 与它的运行、本版的源码快照（合并后的 `9d06d01` 的源码，1,812 个文件）、两个代码单元与主导者的门禁、两次评审与再评审；没有脚本化评测。32 号目录仍是 V1.31 当天的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.31 · 2026-12-21 · 两个 AI 运行器同时恢复同一任务时，发送之后用这次尝试自己的键对账（本机分支，不在 main）；STL 读取的后续在 main

基于 `main` `5530564`（拉取请求 #39 的合并）上的本机分支 `fix/ai-verify-after-send`：两个代码提交，`c7d7304`（修正与测试）与评审之后的 `3738a8c`（注释与一个对真实 TSK 的测试）。这一版没有代码单元与档案单元之分：代码、门禁与档案都由主导者执行，评审由一个独立代理只读进行。**没有推送、不在 `main`、没有远程运行。**

### 给运维
1. 没有迁移、配置、授权文件、命令、权限或岗位的变化；执行包、提示词与工具没有变（钉住值没有动）。
2. 只改了 AI 执行器（`brant-worker -agent` 与经执行入口的人工步骤都用它）：发送之后的对账不再可能拿到另一个运行器在途中得到的答案。
3. 发布之前已经停在这种状态的动作不会自己改正：任务的动作是 `not_committed` 而目标有提交（例如订单已建）时，由人执行 `action.reconcile`。

### 一、经过
- 主导者 2026-12-16 收尾时的交接建议先查 CI 里暴露的 AI 并发问题；负责人 2026-12-21 把这份交接原样交回，没有另加的话，主导者照建议去查。查明与修正之后负责人说：“好，提交、做档案 V1.31，开 PR”。
- `TestTwoRunnersResumingAtOnceSendOnce` 在拉取请求 #39 的运行 49801673983 第一次尝试里失败（“bootstrap race 6/6”），重跑成功；最近 100 次运行里只此一次。订单已建、审批凭证已用，TSK 的动作却是 `not_committed`。

### 二、原因与修正（S4 执行报告第 17 节）
- 原因：一个运行器的 `order.prepare` 还在途中，另一个运行器恢复同一任务、先对账未结动作（`Recover`，或发送已批准请求之前的 `Settled`），TRD 里这个键下还没有东西，TSK 记为 `not_committed`；命令随后提交，发送者自己的对账用的是同一把 TSK 幂等键（动作＋它记下的版本），TSK 把它当作重放、按动作现在的样子回答，没有去问 TRD。之后的回合只对账 `submitted` 与 `unknown` 的动作。
- 修正（`internal/ai/execution/executor.go`）：发送之后的对账用这次尝试自己的键（动作、尝试号与 `verify`），在发送答复之后去问目标；对账遇到别的执行器已结清的动作（TSK 答 `INVALID_STATE`）时按 TSK 的记录作答，动作仍开着时的拒绝照旧。
- 测试：`TestASendReconciledInFlightByAnotherRunnerIsVerified`（PostgreSQL 16，把那种先后顺序变成每次都出现）、`TestASendSettledByAnotherRunnerBeforeItsOwnReconciliationIsVerified`（PostgreSQL 16，相反的先后顺序，对真实 TSK 的 `INVALID_STATE`）、两个单元测试；单元测试的模拟 TSK 改成和 TSK 一样重放对账键、拒绝已结清的动作。第一个与两个单元测试在修正之前的代码上失败；第二个在修正之前的代码上通过，去掉对已结清动作的作答就失败。
- 评审（一个独立代理只读，不是人的评审）：原因与修正都对，没有发现回退；三点在 `3738a8c` 处理——注释写明在途中对账的也可能是 `Settled`；写明已发出的审批请求停在 `not_committed` 时要有人对账；加上对真实 TSK 的测试。
- 门禁（主导者，在 `3738a8c` 上）：`CI=true make check` 0；`CI=true make integration PG_PORT=56881 SHARDS=4` 0（容器 `brant-pg16-vas`，100 个连接：1074 个 bootstrap 测试，275＋265＋257＋277，与 222 个包，墙钟 10 分 58 秒）；`CI=true make ai-eval PG_PORT=56881` 0（运行 `20261221T082323Z`：85／85，485 次模型调用，448 次工具调用——an05 第 3、5 次在杀进程的时刻少记一次工具调用；只跑 an05 各 20 次，在 `3738a8c` 与 `main` 上都是每次 11 次，与修正无关）。在 `c7d7304` 上的集成用了原有的 300 个连接的 `brant-pg16`（1073 个测试，退出 0），不满足 100 个连接的规定，已在 `brant-pg16-vas` 上重跑。

### 三、V1.30 在 main
- 档案 V1.30 与 STL 读取的后续已随拉取请求 [#39](https://github.com/idp-xyz/idp-brantgo/pull/39)（头提交 `2ae5cc3`，32 项检查全部成功；拉取请求运行的第一次尝试失败于上面那个测试，重跑成功）于 2026-12-16T13:17:26Z 进入 `main`，合并提交 `5530564`，`main` 上的推送运行 [49805745894](https://github.com/idp-xyz/idp-brantgo/actions/runs/49805745894) 成功（16 项作业）。

### 四、还开着的（记为未决，不是决定）
- 另一个运行器在途中对账之后，发送者自己的对账又失败时，动作停在 `not_committed`：同一意图的下一次尝试会改正它；已发出的审批请求没有下一次尝试，要有人执行 `action.reconcile`；在那之前它建的报价根不会被绑定。要两个故障叠在一起才会发生；代码里没有处理（让每一轮都对账 `not_committed` 的动作会让它们每一轮都多一行日志）。
- 早已存在、没有变坏：在途中的对账仍会过早记下 `not_committed`，那段时间里 `TSK-INV-003` 的屏障把动作当作已结。
- V1.30 列的各项照旧。

### 五、文档改了哪里
- S4 执行报告：开头的后记、新的第 17 节；05 节 AN06 与“并发”两行加上新测试。
- 战术模型：`TSK-AGG-ActionExecution` 的备注（调用方的对账键）；`STL-AGG-SettlementStatement` 与 `STL-AGG-OrderAccount` 里 V1.30 的两条备注改为在 `main`。
- 工程契约页 7.3、错误码目录（`NOT_FOUND` 那一行）、《单据编号设计 V0.1》（应付调整那一行）：V1.30 改为随 #39 在 `main`。
- 实施总计划（`S7` 一节的日期、`S7-06` 表里 V1.30 那一行在 `main`、`S4-03` 的说明）、WBS（`S7-06` 的说明加 2026-12-21 一段；`S4-03` 仍为 `DONE_CI`，没有新增 WBS 项）、两份 README、本变更记录。

### 六、构建器与证据
- 构建器：版本 1.31；新增证据目录 32 的文件检查，源码快照先对照 32 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/32_AI_VERIFY_AFTER_SEND_EVIDENCE`：#39 与它的运行（含那次失败的测试与它记下的几行）、本版的源码快照（`3738a8c` 的源码）、主导者的门禁、脚本化评测的 `summary.md` 与 `report.json`。31 号目录仍是 V1.30 当天的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.30 · 2026-12-16 · STL 读取的后续：应付调整的按 ID 读取、期初余额分页、订单结算位置只答账户的读者并扣下看不见的合计（本机分支，不在 main）；结算与报关的列表在 main

基于 `main` `30c52be`（拉取请求 #38 的合并）上的本机分支 `fix/stl-read-followups`，尖端 `39cdbdd`：九个代码提交（第一轮 `887dbe8`、`393f0e6`、`2fcb130`、`e8f384b`、`836a4cc`；评审轮 `11f1a18`、`9e4c7f6`、`f238049`、`39cdbdd`）。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。

### 给运维与工作台
1. 没有迁移，没有授权文件的变化，没有新的命令、权限或岗位。
2. `GET /stl/opening_balances` 改为分页：工作台的期初页面要跟着 `next` 翻，保留第一页的 `totals`（以后的页没有）；以前不认识的参数现在答 422。
3. `GET /stl/orders/{id}/settlement` 对读不到订单账户的人答 404；读得到的人可能看到 `sums_withheld: true`，那时阶段的 `settled_minor`、`unsettled_minor` 与 `prepaid_minor` 不出现。

### 一、决定
- 负责人 2026-12-16：“继续全做”——主导者列出工作台结算页面单元记下而没有处理的后端问题，并问要不要给演示操作者授读取、补演示数据之后；主导者认为这句话也包括这些后续。
- 主导者的决定：对账单列表的 `commitment_id` 只留采购对账单（契约这样写，代码以前做得更多）；`GET /stl/orders/{id}/settlement` 只答读得到订单账户的人，**算进调用者看不见单据的合计扣下**（不出现、绝不是零，`sums_withheld: true`）——阶段的 `settled_minor`／`unsettled_minor` 要看得见每一张在效的销售对账单，阶段与位置的 `prepaid_minor` 要看得见每一笔阶段核销与它的资金记录或贷项，`paid_minor` 照给（账户的读取本来就给）；期初余额列表分页，**合计只随第一页**。

### 二、已建成（代码单元，`39cdbdd`）
- 新读取 `stl.payable_adjustment.get`（`GET /stl/payable_adjustments/{id}`，审计名 `payable_adjustment.get`），看见的规则同 `payable.get`；读取目录由 177 条变为 178 条。全文见工程契约 7.3。
- 对已有调用者的变化（之前 → 之后）：`commitment_id` 只留采购对账单；九条 STL、CNX 列表写明过滤的取值集合与格式（证书的 `market` 写明模式）；`stl.opening_balance.list` 分页（参数、按最后改动倒序、合计只在第一页、422；一项仍带推出的数字）；`stl.order_settlement.get` 对团队与本人范围的读者、对有采购对账单而没有账户的订单都答 404，合计可能扣下。档案单元对照 `30c52be` 按 JSON 比较过 OpenAPI：多了 1 条路径，改了 11 条（九条列表的参数，期初列表与订单结算位置的参数、响应与摘要），组件不变。
- **评审**（一个独立代理只读评审一轮，不是人的评审）：没有正确性缺陷；分页的期初列表的代价（857 项每页约 1 秒、50 一页读完约 16 秒）→ 合计只随第一页（之后：800 项时第一页 1.07—1.22 秒，以后一页 50 项 97—112 ms，50 一页读完 2.56—2.80 秒；没有批量）；人开的账户的读者看得到算进看不见单据的阶段合计（早于这个单元）→ 扣下；一处测试缺口补上。**修改轮由主导者读过，没有再经评审。**
- 门禁（**代码单元**，容器 `brant-pg16-srf`，评审轮由 `scripts/dev-postgres.sh` 重建、100 个连接，第一轮的报告没有写连接数；档案单元没有重跑）：在 `836a4cc` 上 `CI=true make check` 0、`CI=true make integration PG_PORT=56877 SHARDS=4` 0（1072 个 bootstrap 测试，275＋265＋256＋276，与 222 个包，墙钟 12 分 05 秒）；在 `39cdbdd` 上同样两项 0（1072 个测试，同样的分片，墙钟 12 分 25 秒）。**主导者**在 `836a4cc` 与 `39cdbdd` 上各跑一次 `make check`，都是 0。没有执行：`make ai-eval`（没有改 AI 的包）、`make race`、真实模型与 EER 的套件、负载、GitHub Actions。

### 三、V1.29 在 main
- 档案 V1.29 与结算、报关的列表读取已随拉取请求 [#38](https://github.com/idp-xyz/idp-brantgo/pull/38)（头提交 `b5421ab`——V1.29 的 `2c1c11b` 加主导者合并 `main` 的提交，内容没有变——32 项检查全部成功）于 2026-12-16T09:32:34Z 进入 `main`，合并提交 `30c52be`，`main` 上的推送运行 [49764959905](https://github.com/idp-xyz/idp-brantgo/actions/runs/49764959905) 结论成功，16 项作业全部成功。

### 四、还开着的（记为未决，不是决定）
- 期初列表的第一页仍要推出所选的每一项（不在本页的每一项约四次往返）；批量要按集合读的加载器，现在没有。
- 扣下的规则没有到 `order_account.get`（它给同一个读者看每个阶段的 `applied`）；`credited_minor` 与 `net_sales_minor` 算进看得见的对账单上别人的贷项（`settlement_statement.get` 给同样的数字）。
- 期初列表没有索引；订单结算位置没有对照 TRD 的订单可见性。
- V1.29 列的其他各项照旧，其中“期初余额不分页”与“没有按 ID 读一份应付调整”已由本版关闭。

### 五、文档改了哪里
- Context Map：STL 的 `queries` 加 `stl.payable_adjustment.get`；`make allowlist` 只改了表头的哈希。
- 工程契约页：新的 7.3；7.2 改为在 `main`，两处现在不对的话（期初余额不分页、没有应付调整的读取）加了指向 7.3。
- 错误码目录：`NOT_FOUND`（订单结算位置与应付调整的读取）；V1.29 那一行改为 #38。
- 战术模型：`STL-AGG-SettlementStatement`、`STL-AGG-OrderAccount` 的备注；V1.29 的六条备注改为在 `main`。
- 《单据编号设计 V0.1》：应付调整那一行写明有了按 ID 的读取；V1.29 的七行改为在 `main`。
- 实施总计划（`S7-06` 的表：V1.29 那一行在 `main`，加 V1.30 一行）、WBS（`S7-06` 的说明，仍为 `PARTIAL`）、两份 README、本变更记录。

### 六、构建器与证据
- 构建器：版本 1.30；新增证据目录 31 的文件检查，源码快照先对照 31 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/31_STL_READ_FOLLOWUPS_EVIDENCE`：#38 与它的运行、本版的源码快照（`39cdbdd` 的源码）、代码单元与主导者的门禁；没有脚本化评测，没有迁移。30 号目录仍是 V1.29 当天的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.29 · 2026-12-16 · 结算的六条列表读取与报关的三条分页列表，STL 与 CNX 18 条响应 schema（本机分支，不在 main）；采购、质检、出运的列表在 main

基于 `main` `7ad13a6` 的本机分支 `ui/ui-reads-b`，代码尖端 `1e69b7b`：九个代码提交（第一轮 `99bc2bd`、`2658fcc`、`6a9e129`、`e9f25a2`、`bf02350`；评审轮 `2ac66cf`、`3cc7425`、`7933c5d`；第二次评审后 `1e69b7b`）；主导者把档案 V1.28 的分支（`42cddbf`）合并进来为 `ae77c46`（传输层三张表的三处冲突两边都保留，契约重新生成没有差别），本版在那之上。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。

### 运维须知（随这部分代码发布时生效）
1. 迁移 `stl/000013` 与 `cnx/000012` **只建索引**，用的是 `CREATE INDEX`（不是 `CONCURRENTLY`）；一个文件在一个事务里执行。`stl/000013` 在六张表（对账单、对账单行、分期、资金记录、贷项、费用）上建八个索引，这六张表要到八个都建完、文件提交才能写；`cnx/000012` 在报关案、单证包、证书结果三张表上建五个索引，同样。读不受影响。从 `main` 发布时 V1.28 的 `pur/000009`、`qlt/000006`、`ful/000016` 也是这样。
2. 不改列，授权文件没有变；没有新的命令、权限或岗位。
3. `stl/000013` 在评审轮里原地改过；应用过它第一版的数据库（只有代码单元与评审者的容器）要重建；演示库没有迁移到这条分支。
4. CNX 的三条列表对已有调用者答一页（默认 50），未知或多余的查询参数答 422。

### 一、决定
- 负责人 2026-12-15 的话“先做结算、采购、发运、质检、报关的单据页面”的第二个后端单元（主导者的计划见 V1.28）。
- 主导者在第一轮评审之后定：**一行坏的证书永远不让列表不能用**——未通过核验的证书列为 `intact: false` 的一项。
- 主导者保留的（第一轮之前的决定）：金额是最小单位文本带 `currency` 与 `minor_units`；列表不给余额；CNX 的三类列表是全公司的；应收应付的一项带分期。
- 负责人 2026-12-16 知道、没有要求的：STL 的列表不给余额（STL 不存余额，S5 计划 D-3），没有“只看未结”的过滤与未结金额一栏。

### 二、已建成（代码单元，`1e69b7b`）
- STL 的六条列表（`stl.settlement_statement.list`、`stl.receivable.list`、`stl.payable.list`、`stl.fund_record.list`、`stl.credit_note.list`、`stl.charge.list`，审计名是 operationId 去掉 `stl.`），读取目录由 171 条变为 177 条；CNX 的 `cnx.declaration_case.list`、`cnx.document_bundle.list`、`cnx.certificate.list` 名字不变、改为分页。全文见工程契约 7.2。
- 看见的规则从按 ID 读取读出：STL 按单据自己的所有人（贷项按申请人，不论它的对账单是谁的）；CNX 全公司。
- 未通过核验的证书：`intact: false`、`not_intact_kind`（`no_revision`、`revision_mismatch`、`unreadable`）、前两种带 `not_intact_reason`；按修订的过滤不匹配它，页每批 200 行、最多 1,000 行继续读满；列表只核验当前修订（失去的信号：被改过的旧修订只有 `certificate.get` 发现）。“A certificate stands on no revision” 现在不是任何拒绝的理由；`reasons.txt` 逐字节不变。
- CNX 三条列表的已有调用者看到十项变化（工程契约 7.2）；STL 没有已有的回答改变。
- 200 响应 schema：STL 13 条、CNX 5 条读取，加九条列表。档案单元对照 V1.28 的 `b03ab10` 按 JSON 比较过 OpenAPI：多了 6 条路径，改了 17 条，没有删掉的，组件不变。
- 生成器的三条新规则：嵌入的结构就地描述（只接受按值嵌入）；`neverWritten`；`enum:"…"` 标签。档案此前没有写下响应 schema 的生成规则，7.2 一并写下。
- **评审**（一个独立代理只读评审两轮，不是人的评审）。第一轮：没有看见的规则或金额上的缺陷；`order_id`／`commitment_id` 过滤后面逐行的子查询（20 万张对账单上 693—982 ms，改后 0.2—1.1 ms）、两个单元都声明的辅助函数名、分不清贷项所有人与对账单所有人的测试、证书列表遇到坏行的行为——都改了。第二轮：修改轮是对的（261 种过滤组合与旧谓词结果相同）；证书列表的四个低级问题在 `1e69b7b` 改了，**`1e69b7b` 没有再经评审**。
- 门禁：**代码单元**在 `7933c5d` 上 `CI=true make check` 0、`CI=true make integration PG_PORT=56872 SHARDS=4` 0（1061 个 bootstrap 测试，273＋262＋251＋275，与 222 个包，墙钟 11 分 11 秒）；在 `1e69b7b` 上 `make check` 0、`go test -tags integration` 于 CNX 与 `httpapi` 13 个包 `ok`、`internal/bootstrap` 的 83 个相关测试通过。**主导者**在合并后的 `ae77c46` 上（自己的容器，100 个连接，事后删除）：`CI=true make check` 0；`CI=true make integration PG_PORT=56876 SHARDS=4` 0（1068 个 bootstrap 测试，274＋263＋255＋276，每个恰好一次，222 个包，墙钟 11 分 57 秒）。没有执行：`make ai-eval`（没有改 AI 的包）、`make race`、真实模型与 EER 的套件、负载、GitHub Actions。

### 三、V1.28 在 main
- 档案 V1.28 与采购、质检、出运的列表读取已随拉取请求 [#37](https://github.com/idp-xyz/idp-brantgo/pull/37)（头提交 `42cddbf`，32 项检查全部成功）于 2026-12-16T08:43:13Z 进入 `main`，合并提交 `2723c8a`，`main` 上的推送运行 [49756121069](https://github.com/idp-xyz/idp-brantgo/actions/runs/49756121069) 结论成功，16 项作业全部成功。

### 四、还开着的（记为未决，不是决定）
- STL 列表里的余额（要一个决定）；名字而不是 ID（对方、订单、SKU）。
- 没有核销、应付调整、订单账户、付款计划复核的列表；`orders/{id}/result`、`credit_decisions/{id}`、付款计划复核没有类型；期初余额不分页。
- CNX 的其他列表（许可证、采购发票、退税案、退税开立、合规）仍不分页、没有类型。
- `certificate.get` 对读不成修订的存档答 503（早于这个单元）。
- 一致性测试按结构的成员名集合认结构：STL 31、CNX 45 个 schema 成员没有回答持有。
- 不匹配的 `q` 走列表索引（37 ms，评审者 137 ms，20 万行）；`3cc7425` 单独构建是红的。

### 五、文档改了哪里
- Context Map：STL 的 `queries` 加六条（CNX 三条名字不变，所以不用改）；R19 的 `OrderSightLookups` 改为在 `main`；`make allowlist` 只改了表头的哈希。
- 工程契约页：新的 7.2（六条 STL 列表、CNX 三条列表的变化、看见的规则、不给余额、未通过核验的证书、对已有调用者的十项变化、schema、生成器的规则、迁移与运维须知、评审、仍开着）；7.1 改为在 `main`；早先几段“没有分页列表”的话加了指向。
- 错误码目录：`REFERENCE_INVALID`（证书列表不再因一张证书整个失败）；V1.28 的两行改为 #37。
- 战术模型：`STL-AGG-SettlementStatement`、`STL-AGG-FundRecord`、`STL-AGG-Charge`、`CNX-AGG-DeclarationCase`、`CNX-AGG-DocumentBundle`、`CNX-AGG-CertificateResult` 的备注；V1.28 的七条备注改为在 `main`。
- 《单据编号设计 V0.1》：采购订单、交货单、检验、出运（V1.28，在 `main`）与七种结算单据、报关资料（V1.29，本机分支）的行写明哪条列表给出号码、能按号过滤；第 6 章三段“没有分页列表”加了指向。
- 实施总计划（`S7-06` 的表：V1.28 那一行在 `main`，加 V1.29 一行）、WBS（`S7-06` 的说明，仍为 `PARTIAL`）、两份 README、本变更记录。

### 六、构建器与证据
- 构建器：版本 1.29；新增证据目录 30 的文件检查，源码快照先对照 30 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/30_UI_MONEY_CUSTOMS_READS_EVIDENCE`：#37 与它的运行、本版的源码快照（`ae77c46` 的源码）、代码单元与主导者的门禁、运维须知；没有脚本化评测。29 号目录仍是 V1.28 当天的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.28 · 2026-12-16 · 采购、质检、出运的六条列表读取与 18 条响应 schema（本机分支，不在 main）；结果不明的模型调用的规则在 main

基于 `main` `7ad13a6`（拉取请求 #36 的合并）上的本机分支 `ui/ui-reads-a`，尖端 `b03ab10`：27 个代码提交（第一轮 8 个，`52d628b` 至 `abe6b7d`；评审轮 13 个，至 `8c283a9`；第二遍 `9f847bf`、`15fef3c`；主导者的第三遍 `4dff004`、`57ee93e`、`7501799`、`b03ab10`）。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。

### 运维须知（随这部分代码发布时生效）
1. 迁移 `pur/000009`、`qlt/000006`、`ful/000016` **只建索引**，用的是 `CREATE INDEX`（不是 `CONCURRENTLY`）：每个文件在一个事务里执行，表从它的第一个建索引的语句起到文件提交都持 `SHARE` 锁，那段时间对采购草稿、采购承诺、供应商交货、检验、质量放行、出运的写都等着，读不受影响。
2. 不改列，授权文件没有变；没有新的命令、权限或岗位。
3. 新的列表在上游（TRD、SUP、EVD、PUR、MFG）问不到时答 `UNAVAILABLE`（可重试）；工作台应显示为加载失败并可重试，不是空列表。

### 一、决定
- 负责人 2026-12-15：“先做结算、采购、发运、质检、报关的单据页面”。主导者的计划（告知了负责人）：先做只读的列表与详情页；后端先做两个单元，`ui-reads-a`（PUR、QLT、FUL，本版）与 `ui-reads-b`（STL、CNX，下一版，等本版合并之后）。
- 主导者在第一轮评审之后定：**受限的行不匹配任何过滤条件**（过滤条件曾经能探查受限的行）。在第二轮评审之后定：**问不到不是拒绝**——上游明确的回答让行受限，问不到的上游让读取失败。在第三遍撤回把这条过滤规则推到 `cost_snapshot.list` 的改动：CST 自己的规则把快照的询价告诉看得见核价上下文的人，工作台的链路也靠它；`cost_snapshot.list` 与 `main` 相同。
- 负责人知道并没有要求改的：数据范围是团队、不在销售订单所有人团队里的采购，看自己团队的承诺是受限的（按 ID 读取本来就这样回答）。

### 二、已建成（代码单元与主导者的第三遍，本机分支 `b03ab10`）
- 六条列表读取（全文与过滤条件见工程契约 7.1）：`pur.purchase_draft.list`（`GET /pur/purchase_drafts`，审计名 `purchase.draft.list`）、`pur.purchase_commitment.page`（`GET /pur/purchase_commitments`，审计名沿用 `purchase.commitment.list`）、`pur.supplier_delivery.page`（`GET /pur/supplier_deliveries`，审计名沿用 `supplier_delivery.list`）、`qlt.inspection.list`、`qlt.quality_release.list`、`ful.shipment.list`。读取目录由 165 条变为 171 条。
- 18 条已有的按 ID 读取有了 200 响应 schema；档案单元对照 `7ad13a6` 按 JSON 比较过 OpenAPI：多 6 条路径，这 18 条只是 200 响应多了 schema，没有删掉的，组件不变。
- 列表的规则（`listquery.Scan`、`Run`）：列表从不给出按 ID 读取会藏起来的东西；受限的行只有 ID、`owner_actor_id` 与排序时间，不匹配任何过滤条件，有过滤时页由继续扫描补满，最多约 1,000 行（`listquery.ScanRows`）；一个明确的拒绝对所有行都成立时一轮就答空页；问不到让读取答 `UNAVAILABLE`；先问列表自己的权限。
- 对已有调用者：`inspection.get` 与 `quality_release.get` 先判定看不看得见（两个探查口关上；`PERMISSION_DENIED` 与 `DEPENDENCY_NOT_SUPPORTED` 现在在审计的读取里返回）；每个列表对不能解析的查询串（422，在 `/`）与年份不在 1—9999 之间的游标（422 `SCHEMA_INVALID`，在 `/after`）；TRD 新的进程内查找 `OrderSightLookups.ReadableOrders`（R19，与 ActiveOrderRef v1 并列；白名单不变）。没有改已有的路由、命令、权限或岗位模板；Q01 的钉住值不变。
- **评审**：一个独立代理只读评审了两轮（不是人的评审）。第一轮：没有给出被拒绝的行的完整一项、没有数据范围之外的行；过滤条件能探查受限的行（高）、一行判定不了就让整个 QLT 列表失败、`inspection.get` 的第二个探查口、页检查的代价——都改了。第二轮：修改轮守得住（308 个界限以下的差分回答，与那些受限的行不存在时的回答相同）；两条残余比说的大、一项待定，由主导者的第三遍处理（`57ee93e` 问不到不是拒绝；`4dff004` 撤回 CST 的改动），**第三遍主导者读过，没有经独立评审**。
- 门禁（**代码单元**在 `b03ab10` 上执行，容器 `brant-pg16-rda`，100 个连接；档案单元没有重跑）：`CI=true make check` 0（**主导者**另跑一次，0）；`CI=true make integration PG_PORT=56870 SHARDS=4` 0（1058 个 bootstrap 测试，272＋261＋251＋274，与 222 个包，墙钟 11 分 14 秒）。没有执行：`make ai-eval`（没有改 AI 的包）、`make race`、真实模型与 EER 的套件、负载、GitHub Actions。

### 三、V1.27 在 main
- 档案 V1.27 与结果不明的模型调用的规则已随拉取请求 [#36](https://github.com/idp-xyz/idp-brantgo/pull/36)（头提交 `970005d`，32 项检查全部成功）于 2026-12-11T01:20:39Z 进入 `main`，合并提交 `7ad13a6`，`main` 上的推送运行 [48689354551](https://github.com/idp-xyz/idp-brantgo/actions/runs/48689354551) 结论成功，16 项作业全部成功。

### 四、还开着的（记为未决，不是决定）
- 界限的残余：大约 1,001 − `limit` 行被拒的匹配行之后，把扫描起点移过一行被拒的行，可以从页的最后一项推出它是否匹配。时间的残余：匹配一行受限行的过滤要问上游，评审者在进程内量到 7.9 ms 对 5.2 ms（承诺）、11.7 ms 对 5.2 ms（检验）。两者都只涉及调用者自己数据范围之内的行；关掉要密封并绑定查询的游标与代价与行无关的判定。
- 六条 PUR 按 ID 读取先问 TRD 与 SUP 再判定看不看得见（今天到不了业务上的拒绝）。
- PUR 的 `InspectionSubject v1` 每份承诺 4 条语句：检验与放行列表在界限上约 4,000 条语句、1.2—1.3 秒。
- 没有全公司的承诺变更列表；分配复核、出运复核、单证套与保险还没有 schema（STL 与 CNX 是下一版）；不走索引的过滤要走全公司的行；受限的一项给出所有人与排序时间（主导者接受）。

### 五、文档改了哪里
- Context Map：PUR、QLT、FUL 的 `queries` 加六条；R19 的契约加 `OrderSightLookups`；`make allowlist` 只改了表头的哈希。
- 工程契约页：新的 7.1（六条列表、列表的规则、18 条 schema、对已有调用者的变化、迁移与运维须知、评审、仍开着）；V1.27 那一段改为在 `main`。
- 错误码目录：`SCHEMA_INVALID`（列表的查询串与游标）、`NOT_FOUND`（检验与放行先判定看不看得见）。
- 战术模型：`PUR-AGG-PurchaseDraft`、`PUR-AGG-PurchaseCommitment`、`PUR-AGG-SupplierDelivery`、`QLT-AGG-Inspection`、`QLT-AGG-QualityRelease`、`FUL-AGG-Shipment`、`TRD-AGG-SalesOrder` 的备注。
- 实施总计划（S7 的状态与 `S7-06` 的表）、WBS（`S7-06` 的说明，仍为 `PARTIAL`；状态说明）、两份 README、本变更记录。
- 三个迁移没有记进 `ADR-BR-IMP-003`：那一条只登记 `brant_ai` 的迁移；V1.25 的索引迁移也没有登记在任何 ADR 里。

### 六、构建器与证据
- 构建器：版本 1.28，日期 2026-12-16；新增证据目录 29 的文件检查，源码快照先对照 29 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/29_UI_GOODS_FLOW_READS_EVIDENCE`：#36 与它在分支和 `main` 上的运行、本版的源码快照（`b03ab10` 的源码）、代码单元与主导者的本机门禁、运维须知；没有脚本化评测。28 号目录仍是 V1.27 当天的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.27 · 2026-12-10 · 结果不明的模型调用由任务立即且永久承担，按假定计费（本机分支，不在 main）；AI 运行器的停止在 main

基于 `main` `6084795`（拉取请求 #35 的合并）上的本机分支 `fix/model-call-reconcile`，尖端 `4da770e`：十个代码提交（`386f6bf`、`77bf436`，第一轮评审后的 `93e6b9b`、`6f40e3f`、`0517aa8`、`a9b8d24`，第二轮评审后的 `e867ede`、`492883d`、`725fe92`，第三轮评审后的 `4da770e`）；主导者把它合并进档案分支（第二轮 `1c800c6`，第三轮 `da03fb6`），本版在那之上刷新；`AGENTS.md` 的一行是主导者的提交 `6bcd7d2`。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。

### 升级须知（给运维；随这部分代码发布时生效）
1. **停 `brant-worker -agent` 与 `brant-api`**：新的 API 读账本的新列，旧的 API 会继续读没有它们的表。
2. **应用 `ai/000007`**（`brant-migrate -apply`）：`brant_ai.model_call` 加 `unknown_cause`、`charge_basis`、`charge_rule`、`assumed_at` 与 `settle_by`；所有租户已有的 `unknown` 行记为原因 `not_recorded` 并按假定计费；守卫关闭从 `unknown` 转出。
3. **再执行一次 `deploy/postgres/10_app_grants.sql`。没有它，新二进制的每一次结算都失败**——模型调用与工具调用都一样，不只是 unknown 的。
4. **启动新的二进制。迁移后的结构上不要运行旧的 worker**：它记不下结果不明的调用，它的一轮失败，调用留在 `reserved`，之后每次扫描都为这个任务再发一次真实的模型调用，直到 `max_model_calls` 用完。
5. **各 worker 的时钟相差不能超过约 70 秒**（停止的宽限加一分钟的余量）；**`-model-timeout` 不能超过 23h58m50s**，更长的 worker 不启动：每次模型调用在预留时记下自己的结算期限 `settle_by`（预留时间 ＋ 模型超时 ＋ 10 秒 ＋ 1 分钟，默认 3 分 10 秒，最多一天），过了它而仍是 `reserved` 即记为中断，所以各 worker 可以用不同的超时；时钟相差更多时，进行中的调用会被当作中断，任务暂停（`conflict`，`INVALID_STATE: model call … was recorded as interrupted`），等所有人恢复。
6. 依赖重定向的模型基础地址不再可用（客户端不跟随 3xx，任务暂停）。暂停原因的新写法“…cost X settled, Y assumed for N calls of unknown outcome and Z open”；worker 日志多 `class=incomplete`、`msg="model call interrupted"` 与 `msg="model call settled late"`。200 以外的 2xx 计费一次、不重试，任务暂停。

同样的步骤在 `migrations/ai/000007_ai_model_call_unknown_charge.sql` 的开头、仓库根目录的 `README.md` 与 S4 执行报告第 16 节。

### 一、决定
- 负责人 2026-12-10：“合并后做那个模型调用对账”；然后对主导者提出的四点答“同意”：（1）结果系统无从得知的模型调用由任务立即且永久承担——占一次允许的模型调用、按预留计费，标明是假定；（2）被本方 worker 的停止切断的调用不退还调用次数；（3）由人按服务方的实际数字替换假定费用：原则上同意，接入有真实价格的服务方时再建；（4）请求已发出而回答没有读全的，同样是 `unknown`。
- 主导者落实时定（告知了负责人）：没有发出的请求——包括在写出任何东西之前就超时或被停止切断的——记为 `unavailable`、不计费；在更正命令建成之前账本拒绝任何从 `unknown` 转出，由建更正的迁移连同“谁更正、依据哪份对账单”一起打开；被死掉的进程留在 `reserved` 的模型调用，由运行器在之后一轮的开头记为 `unknown`、原因 `interrupted`。
- 规则标识 `ai.unknown_call_charge.v1`；它实现产品基线 17.4、17.2、18.2，三处没有改。

### 二、已建成（代码单元，本机分支 `4da770e`）
- 事后无从查明一次结果不明的调用：请求不带 ID 或幂等键，不读响应头，不用流式，模型端口没有查询。所以没有对账任务，规则在结算时执行。
- 迁移 `ai/000007`：计费的四列与 `settle_by`（每次模型调用自己的结算期限，由预留写，守卫拒绝改它）、检查（unknown 行必须写明四个计费列，别的行一列都不带）、守卫（只有 `reserved → unknown` 写它们；`unknown` 不能再转出）、回填。账本的花费分三部分：已结算、假定（连同调用数）、未结；三者之和不变，所以超时与被停止切断的调用预算数字不变，读到一半的回答以前计 0、现在占预留。
- 适配器报告请求有没有发出（`model.ErrNotSent`）：写失败只在确知是 HTTP/1 时算“没有发出”，HTTP/2 上要传输层报告写请求失败或一个字节都没写出，协议不知道或调用方的传输不报告尝试时算“可能已发出”；不跟随重定向；错误状态不论正文怎样都保持类别；没有读全的 200 是 `unknown`、`incomplete_answer`；200 以外的 2xx（`model.ErrNotAnAnswer`）同样计费，但只问一次、不重试，任务暂停。逐项对照在 S4 执行报告 16.3。
- 中断的调用：过了它自己的 `settle_by` 仍是 `reserved` 的模型调用，运行器在之后任何一轮的开头记为 `unknown`、`interrupted`（没有期限的旧预留按“两倍查看者的超时 ＋ 70 秒”）；迟到的结算被拒，费用只计一次，迟到的一轮不带错误结束，任务暂停 `conflict`，不再有调用。
- `ai.model_call.list` 多六个成员（`unknown_cause`、`assumed_charge`、`charge_basis`、`charge_rule`、`assumed_at`，以及模型调用的 `settle_by`），unknown 的调用没有 `cost`；OpenAPI 重新生成。评测报告的成本记录多可选的 `unknown_calls` 与 `assumed_cost`（逐族与合计），`summary.md` 多一行；没有结果不明的调用时都不出现；档案里的 29 份 `report.json` 重新写出与以前一样。
- **评审**（一个独立代理只读评审三轮，不是人的评审）。第一轮（`77bf436`）：预算的算术、迁移与运行器的下一步没有缺陷；八项意见里七项在一轮修改里改了（请求是否发出的判断、测试断言、中断的调用、账本的“永久”、部署说明、评测的合计），第八项是给 `AGENTS.md` 加一行，代码单元没有改，要负责人同意；负责人 2026-12-10 同意（答主导者的问题：“全部”），主导者在提交 `6bcd7d2` 加在 “Rules the reviewers enforce” 里，原文：“A model call whose request was sent, or may have been, and whose outcome is not learned is settled `unknown` and charged by rule `ai.unknown_call_charge.v1`: one model call and its reservation, by assumption, for good. A model adapter reports whether the request was sent (`model.ErrNotSent`: class kept, cost zero). Nothing settles a call out of `unknown` until the correction command exists.”第二轮（修改轮）：没有发出的请求不再计费（拨号与 TLS 超时、已死的复用连接、CONNECT 被拒、在几个位置失败的写、重定向、挂起的 429 都对），收紧的守卫与 `Settle` 守得住，评审者的八个变异都被抓住；三项发现在第二轮修改（`e867ede`、`492883d`、`725fe92`）里改了：HTTP/2 上请求发出之后的写失败把已发出的请求当作“没有发出”；各 worker 的超时或时钟不同时扫描拿走进行中的调用（迟到的回答被丢掉，一轮一次又一次失败为 `INTERNAL`）；调用方的传输不报告尝试时每一次失败都成了“没有发出”。第三轮只看第二轮的代码，**没有发现缺陷**（HTTP/2 上 ping 的探测计费、明文 HTTP/2 被识别、沉默的包装传输计费、每一种没有发出的情形仍是 `ErrNotSent`；`settle_by` 只在唯一的模型预留处写、应用角色改不了；时钟相差 12 分钟的两个运行器得到一个假定费用、暂停、不再有调用；停止被遵守；另一个租户的扫描碰 0 行）；两个低级问题在 `4da770e` 关掉：结算期限可以是 `infinity`（加检查 `model_call_settle_by_bound`，`Reserve` 拒绝超过一天，`-model-timeout` 上限 23h58m50s）；没有测试钉住只有迟到的结算才暂停（`TestAgentRunnerWhoseCallWasSettledOtherwiseFailsItsTurn`）。评审者要求写明的已知限制在 S4 执行报告 16.7。
- 门禁（**代码单元**执行，容器 100 个连接；档案单元没有重跑）：在 `4da770e` 上 `CI=true make check` 0、`go test -tags integration` 于 `cmd/brant-migrate` 与 `internal/ai` 20 个包 `ok`、`internal/bootstrap` 的 74 个 AI 测试 74／74；**主导者**在 `4da770e` 上跑了完整的 `CI=true make integration PG_PORT=56862 SHARDS=4`，退出 0（1052 个 bootstrap 测试，271＋260＋248＋273，与 222 个包，墙钟 12 分 38 秒；他自己的容器，100 个连接）；`make ai-eval` 最后一次在 `725fe92` 上。代码单元在 `725fe92` 上：`CI=true make integration PG_PORT=56860 SHARDS=4` 0（1051 个 bootstrap 测试，271＋259＋248＋273，与 222 个包，墙钟 11 分 23 秒）、`CI=true make ai-eval` 0（脚本化 85／85，运行 `20261210T145632Z`，逐族与合计与 `20261210T091004Z` 相同，485 次模型调用都带 `settle_by`，`summary.md` 与 `report.json` 收进证据目录）。**主导者**在合并提交 `da03fb6` 上的 `make check` 0（此前在 `1c800c6` 上也是 0）。第一轮之后的 `a9b8d24` 上三项门禁也都通过（集成 1049 个测试）。没有执行：全量 `make race`、`make ai-eval-live`、`make eer-live`、负载、GitHub Actions；没有用模型服务的密钥。

### 三、V1.26 在 main
- AI 运行器停止的修正与档案 V1.26 已随拉取请求 [#35](https://github.com/idp-xyz/idp-brantgo/pull/35)（头提交 `3cadc25`，32 项检查第一次运行即全部成功）于 2026-12-10T09:46:13Z 进入 `main`，合并提交 `6084795`，`main` 上的推送运行 [48517990997](https://github.com/idp-xyz/idp-brantgo/actions/runs/48517990997) 结论成功，16 项作业全部成功。

### 四、还开着的（记为未决，不是决定）
- 人的更正：负责人原则上同意，没有建。要一个重新打开从 `unknown` 转出的迁移（同时记下谁更正、授权代次、依据哪份对账单、这一行原来写的）、一条只给人的命令与它的权限和写路由、对高于预留的更正的决定，以及工作台的页面。
- 没有下一轮的任务留着一次在它最后一轮时还没过期限的 `reserved` 调用：要一个作业或一条运维命令调用 `Ledger.SettleInterrupted`，没有建。
- 被杀掉的进程留在 `reserved` 的**工具**调用不处理（脚本化运行里 `an05-1`、`an05-4` 各留下一次）。
- 启动时不检查结构与授权。
- 时钟相差超过约 70 秒的 worker：进行中的调用被当作中断，结果是任务暂停（`conflict`），不是循环。
- 评审者要求写明的已知限制（S4 执行报告 16.7）：停止与迟到的回答同时到达时，暂停留给下一轮，下一轮再问一次、再被拿走，两次假定费用；暂停时遇到 `VERSION_CONFLICT` 这一轮失败；已离开 `running` 的任务不暂停；被丢掉的迟到回答与它的令牌和费用在账本与 TSK 里都没有记；200 以外的 2xx 而正文中断的仍会重试；经 SOCKS 代理的明文 HTTP/2 会被当作 HTTP/1。
- 已关闭：`AGENTS.md` 的一行（负责人同意，主导者在 `6bcd7d2` 加上；本档案没有改 `AGENTS.md`）。
- 被切断的调用仍没有跟踪记录；此前各项照旧。

### 五、文档改了哪里
- S4 执行报告：新增第 16 节（决定、运维须知、为什么不能查明、规则、适配器逐项、读者看到什么、证据、仍开着、已知限制），开头一条后记；15.5 的第一项记为已关闭；“实现的缺口与限制”的“执行”一行；15.2 补 V1.27 的细分，并更正 V1.26 写错的一处（“400／401 是 `failed`”，401 在代码里一直是 `unavailable`）；第 15 节写明随 #35 在 `main`。
- 战术模型：`AI-INV-003`（规则、执行方式、反例、并发、状态）；`TSK-AGG-BusinessTask` 的备注（停止的修正在 `main`；那一未决项已关闭）。
- ADR 登记：`ADR-BR-IMP-003` 的迁移列表加 `ai/000006`（此前漏记）与 `ai/000007`。
- 错误码目录：`TOOL_UNAVAILABLE`。工程契约页：`ai.model_call.list` 的六个新成员。R1 发布规格：任务默认预算一行与 `brant-worker`（`-agent`）一行。产品说明：模型调用账本一行。《单据编号设计 V0.1》6.9：停止的修正在 `main`。
- 实施总计划（S7 的状态一节）、WBS 状态说明（`S4-03` 仍为 `DONE_CI`，没有新增项）、两份 README、本变更记录。

### 六、构建器与证据
- 构建器：版本 1.27；新增证据目录 28 的文件检查，源码快照先对照 28 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/28_AI_MODEL_CALL_CHARGE_EVIDENCE`：#35 与它在分支和 `main` 上的运行、本版的源码快照（`4da770e` 的源码；第一稿在 `a9b8d24` 上，第二轮与第三轮评审之后各刷新一次）、代码单元与主导者的本机门禁、脚本化评测的 `summary.md` 与 `report.json`、运维须知。27 号目录仍是 V1.26 当天的记录。
- 档案 V1.27 的提交在本提交之后由主导者推送；拉取请求与它的运行用 `gh` 读取，记在下一版。G0–G5 仍为 NO-GO。

## V1.26 · 2026-12-10 · AI 运行器的停止：做完进行中的写入、不再开始新的（偶发测试的原因与修正；本机分支，不在 main）；S7-12 DONE_CI

基于 `main` `1dfac74`（拉取请求 #34 的合并）上的本机分支 `fix/agent-trace-flake`，尖端 `300857a`：五个代码提交（`7cc4720`、`e987eca`，评审轮的 `a76d3b1`、`ecc23d4`、`300857a`）。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。

### 运维须知（随这部分代码发布时生效）
1. `brant-worker -agent` 收到第一个 SIGINT 或 SIGTERM 之后**不再开始新的一轮**；进行中的一轮做完正在进行的那次写入、不再开始新的，最多再跑 10 秒后结束。停止它时等这段时间；**第二个 SIGINT 或 SIGTERM 立即结束进程**（进行中的写入随进程结束，与进程崩溃相同）。
2. 停止时正在进行的模型调用被切断，记为 `unknown`。unknown 的模型调用不对账：每一次都永久占用任务的一次模型调用与它的预留，预算接近上限的任务可能因此更早暂停。
3. 没有迁移、配置、权限或参数的变化；跟踪格式、提示词、工具与执行包不变。

### 一、负责人的话与原因
- 负责人 2026-12-10：“先查那个偶发失败的AI测试”，然后“好，评审回来后直接修好合并”。
- 偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential` 在拉取请求 #22 的运行 45833306207（“bootstrap 6/6”）与 #32 的运行 48294589642（“bootstrap race 6/6”）里各失败一次，结束记录都是 `verifying`／`INTERNAL`。原因：`brant-worker` 的 SIGTERM 取消了一轮里每个调用所用的上下文，停止恰好落在 `goal.verify` 提交之后时，接下来的读取以 `context canceled` 失败、记为 `INTERNAL`。这是运行器里真实的竞争，不是数据库的暂时错误。证明：在旧代码上于 `goal.verify` 与它之后的读取之间强制等 1 秒，6／6 失败；不强制、`GOMAXPROCS=2` 时自然失败 1／60。

### 二、产品行为改了什么（代码单元，本机分支 `300857a`）
- 停止之后运行器不再开始新的一轮；进行中的一轮**做完正在进行的那次写入、不再开始新的**：工具调用与重试、已批准请求的发送与重试、`task.resume`、动作对账、`task.bind_object`、`task.verify` 与 `goal.verify`、暂停、停止屏障的三步、下一次模型调用之前都有停止点。这一轮不带错误结束，再读一次任务，`Skipped` 写明留给下一轮的事，下一轮按记录重新规划。
- 一轮的调用用一个停止不取消的上下文，停止之后最多再跑 10 秒。
- 正在进行的模型调用被切断；只有停止自己造成的取消才算切断（记为 `unknown`、码 `TOOL_UNAVAILABLE`，不重试、不记为 `model call failed`、不暂停任务）；停止之后真正的失败保持它的类别；停止之后不再发出模型调用（已预留的记为 `unavailable`，不计费）。
- 第二个 SIGINT 或 SIGTERM 立即结束进程（`cmd/brant-worker` 的 `stopOnSignal`；包说明与 `-agent` 的帮助写明）。
- 代价：停止之后才回来的模型拒绝在下一轮才暂停任务，多用一次模型调用。
- 没有变的：跟踪格式 `brant.agent.trace/1`、提示词、工具、执行包，钉住值；工具与命令仍全部经网关与执行器；锁的顺序；没有新增重试。
- **评审**（一个独立代理只读评审，不是人的评审）：确认第一轮的修正对、账本一致；一个中等问题（停止之后的一轮仍会开始新的写入）与四个低级问题（模型调用前的停止点没有测试；停止之后任何失败都被当作切断；停止之后仍可能发出一次模型调用；第二个信号不起作用）在一轮修改里都已处理，每一项都有一个在旧代码上失败的测试。
- 门禁（**代码单元**在 `300857a` 上执行，容器 100 个连接；档案单元没有重跑）：`CI=true make check` 0（**主导者**另跑一次，0）；`CI=true make integration PG_PORT=56850 SHARDS=4` 0（1042 个 bootstrap 测试，267＋257＋246＋272，与 222 个包，墙钟 17 分 09 秒）；`CI=true make ai-eval` 0（脚本化 85／85，运行 `20261210T091004Z`，485 次模型调用与 450 次工具调用与此前相同，`summary.md` 与 `report.json` 收进证据目录）；偶发测试 `GOMAXPROCS=2` 普通 100／100、竞态 50／50，强制等 1 秒 5／5（第一轮另有 281 次，0 次失败）。主导者另外告知：评审者在第一轮的尖端 `e987eca` 上跑了普通 100 次、竞态 40 次，全部通过。没有执行：全量 `make race`、`make ai-eval-live`、`make eer-live`、负载、GitHub Actions；没有用模型服务的密钥。

### 三、S7-12 DONE_CI
- MFG、STK、CLM 的读取与档案 V1.25 已随拉取请求 [#34](https://github.com/idp-xyz/idp-brantgo/pull/34)（头提交 `bca670b`，32 项检查第一次运行即全部成功）于 2026-12-10T06:36:08Z 进入 `main`，合并提交 `1dfac74`，`main` 上的推送运行 [48488684792](https://github.com/idp-xyz/idp-brantgo/actions/runs/48488684792) 结论成功，16 项作业全部成功。
- 四批（#30—#33）与读取（#34）都在 `main`，五次合并在 `main` 上的推送运行都成功（47039801178、48251467305、48298253742、48460184507、48488684792）；验收里“列表与详情读取显示正式编号”对全部 26 种单据成立。`S7-12` 由 `PARTIAL` 改为 `DONE_CI`；`ADR-BR-NUM-007`、`-008` 建成在 `main`。`S7-11` 仍为 `PARTIAL`（页面在前端仓库，已经建成并在使用，不是本档案的证据）。

### 四、还开着的（记为未决，不是决定）
- unknown 的模型调用永远不对账（早已存在）：没有代码从 `unknown` 调用 `Settle`；每一次超时或被停止切断的调用都永久占用任务的一次模型调用与它的预留。
- 被切断或没有发出的模型调用在跟踪里没有自己的记录（结束记录的 `model_calls` 计入它，`skipped` 写明原因）。
- 此前各项照旧。偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential` 从未决项里去掉（设计文件 6.9 记为已关闭）。

### 五、文档改了哪里
- S4 执行报告：新增第 15 节（原因、行为、理由、证据、仍开着），开头一条后记，“实现的缺口与限制”的“执行”一行，`S4-D36` 的后记改为在 `main`。
- R1 发布规格：`brant-worker`（`-agent`）一行写明停止的行为。
- 战术模型：`TSK-AGG-BusinessTask` 的备注（运行器的停止，与任务的 stopping 状态和停止屏障区分）；读取单元的五条备注改为随 #34 在 `main`。
- 错误码目录：`TOOL_UNAVAILABLE`（被切断的模型调用、unknown 不对账）；`NOT_FOUND` 的出处改为 #34。
- 《单据编号设计 V0.1》：封面、`ADR-BR-NUM-002`／`-007`／`-008`、第 02 章的行与工作台说明、6.8 在 `main`（合并前的门禁、#34 的运行）、6.9（偶发测试记为已关闭，`S7-12` 为 `DONE_CI`）、07；第 2 批两行里残留的“本机分支”去掉。
- 实施总计划（S7 的状态、`S7-12` 一行改为 `DONE_CI` 并列出五次推送运行）、WBS（`S7-12` 为 `DONE_CI`、状态说明）、工程契约页与战术页的读取出处、两份 README、本变更记录。

### 六、构建器与证据
- 构建器：版本 1.26；KPI 改为 #28—#34 在 `main` 与读取的合并提交；新增证据目录 27 的文件检查，源码快照先对照 27 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/27_AI_RUNNER_STOP_EVIDENCE`：#34 与它在分支和 `main` 上的运行、本版的源码快照（`300857a` 的源码）、代码单元与主导者的本机门禁与偶发测试的运行、脚本化评测的 `summary.md` 与 `report.json`、运维须知。26 号目录仍是 V1.25 当天的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.25 · 2026-12-10 · MFG、STK、CLM 的 HTTP 读取（本机分支，不在 main）；库存流水按它自己的所有人可见（负责人）；本机测试容器用 CI 的 100 个连接（负责人）；S7-12 第 4 批在 main

基于 `main` `9f5984a`（拉取请求 #33 的合并）上的本机分支 `s7/12e-reads`，尖端 `1f770a4`：十一个代码提交（`e8a3b36` 至 `a7b8cb2` 七个，评审轮的 `b50fe29`、`9259a51`、`55e99d9`、`1f770a4` 四个）。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。

### 运维须知（随这部分代码发布时生效）
1. 迁移 `mfg/000003`、`stk/000003`、`clm/000003` **只建索引**，用的是 `CREATE INDEX`（不是 `CONCURRENTLY`）。`brant-migrate` 在一个事务里执行一个文件，所以 `brant_mfg.subcontract_order`、`brant_stk.stock_movement`、`brant_clm.claim_case` 各从文件里第一个建索引的语句起持 `SHARE` 锁，直到文件提交（`brant-migrate` 不设 `lock_timeout`）：**那段时间不能写委外加工单、库存流水（包括出运确认与物料交接写下的）与索赔**，这些命令等着；读不受影响；表越大，时间越长。
2. 不改列，授权文件 `deploy/postgres/10_app_grants.sql` 没有变；没有新命令、权限、岗位与授权。
3. 读取的权限是各上下文已有的 `mfg.read`、`stk.read`、`clm.read`。主导者说明：在演示数据里，只有持有包含这三项权限的岗位模板的操作者能用这些读取（十五个人工岗位模板都持有）；手工授权的演示操作者不能。

### 一、负责人的决定
- **2026-12-09**，原话“同意改成100，然后做三个模块的读取接口”：本机的测试容器改用 CI 的 100 个连接——`scripts/dev-postgres.sh` 新建的容器默认 `max_connections` 100，`BRANT_PG_MAX_CONNECTIONS` 可以覆盖，已有的容器保留自己的设置；本机比 CI 多给连接（原来 300，`2da45f9`）两次掩盖了 CI 的失败（S4 执行报告的 `S4-D36`；拉取请求 #32）。V1.23 起列为未决的这一项关闭。然后做 MFG、STK、CLM 的 HTTP 读取（`ADR-BR-NUM-007` 从“已定、未开始”变为建成于本机分支）。
- **2026-12-10**，原话“同意，按你的建议改”（`ADR-BR-NUM-008`，规则由主导者建议）：**一条库存流水，谁看得见它自己的所有人（记录它的人），谁就看得见它**，与其他单据一样；按 ID 读取、列表与进程内的“一份结存的流水”都按这一条；看得见一份结存不等于看得见上面的流水，结存的读取只给数量。自己的出库流水的分配与合计照样可见；所取的成本层只作为引用——层 ID，开出它的入库流水 ID（`layer_movement_id`）只在调用者看得见那条入库流水时才给。理由：读取单元第一版的规则“流水的所有人或结存的所有人”会让看得见一份结存的人看到别人记的流水、它们的成本、FUL 的出运行与 MFG 交接的各段。
- 主导者的决定（记录在案）：FUL 的出运读取与 STL 的订单经营结果在它们自己的单据里给出出运出库流水的 ID 与总成本——出运自己的成本——按那些单据的可见性，维持原样。

### 二、已建成（代码单元，本机分支 `1f770a4`）
- **八条读取**（都记入审计；人、AI 与系统身份都可以读；只在上下文装配了时才有路由）：`mfg.subcontract_order.list`（`GET /mfg/subcontracts`）、`mfg.subcontract_order.get`（`GET /mfg/subcontracts/{id}`）、`mfg.collaboration_plan.get`（`GET /mfg/collaboration_plans/{id}`）；`stk.stock_movement.list`（`GET /stk/movements`，审计名 `stock.movement.list`）、`stk.stock_movement.get`（`GET /stk/movements/{id}`）、`stk.stock_balance.get`（`GET /stk/balances/{sku_id}/{location_id}/{batch_id}/{custody_kind}`）；`clm.claim.list`（`GET /clm/claims`）、`clm.claim.get`（`GET /clm/claims/{id}`）。读取目录由 157 条变为 165 条；CLM 第一次有条目。OpenAPI 文件只加了这八条路径，已有的路径与组件不变（档案单元对照 `9f5984a` 按 JSON 比较过）。
- **号码看得见了**：委外加工单、入库单、出库单、库存调整单与索赔的号在这些读取里；三个列表都能按号精确过滤，`q` 匹配 ID 或号码。已发号码的业务引用就是单据的标识：`subcontract_order` → `GET /mfg/subcontracts/{业务引用}`，`stock_receipt`、`stock_issue`、`stock_adjustment` → `GET /stk/movements/{业务引用}`，`claim` → `GET /clm/claims/{业务引用}`；已发号码的列表按公司，单据按它自己的数据范围，看不见的答 404。
- 三个列表按签发、立案或流水的时间倒序，按不变的键翻页；没有“最近改动”的顺序（这些行不存改动时间）。委外加工单的读取不含物料交接（它们有自己的所有人）。
- **评审轮**（一个独立代理只读评审，不是人的评审；没有高严重度的问题，一轮修改）：看不见的索赔与不存在的答得一样（`NOT_FOUND` 在 `/claim_id`），STL 引用索赔的命令（CreditRequest v1）也是这样，CLM 自己的命令仍都答在 `/args/claim_id`；流水时间段的零时刻与其他时刻一样界定时间段；可见性测试加了另一个租户、AI 与系统身份。
- 门禁（**代码单元**在 `1f770a4` 上执行，容器由改过的脚本以默认的 100 个连接新建；档案单元没有重跑）：`CI=true make check` 0（**主导者**另跑一次，0）；`CI=true make integration PG_PORT=56840 SHARDS=4` 0（1032 个 bootstrap 测试，262＋255＋245＋270，与 222 个包，墙钟 10 分 39 秒）；`CI=true make ai-eval` 0（脚本化 85／85，运行 `20261210T045345Z`，`summary.md` 与 `report.json` 收进证据目录）。**主导者**用 `scripts/pg-prepare.sh` 把三个迁移应用到负责人演示数据库的一份副本上：3 个已应用，再执行一次 0 个——演示数据上的一次运行，不是测试。没有执行：`make race`、`make load`、`make drill`、`make ai-eval-live`、`make eer-live`、GitHub Actions。

### 三、S7-12 第 4 批在 main
- 第 4 批与档案 V1.24 已随拉取请求 [#33](https://github.com/idp-xyz/idp-brantgo/pull/33)（头提交 `8d07c4b`，32 项检查第一次运行即全部成功）于 2026-12-10T02:54:04Z 进入 `main`，合并提交 `9f5984a`，`main` 上的推送运行 [48460184507](https://github.com/idp-xyz/idp-brantgo/actions/runs/48460184507) 结论成功，16 项作业全部成功。S7-12 的四批都在 `main`，26 种单据都有命令取号。
- `S7-12` 仍为 `PARTIAL`：验收里“列表与详情读取显示正式编号”对委外加工单、入库单、出库单、库存调整单与索赔要等这些读取进入 `main`。`S7-11` 仍为 `PARTIAL`（页面在前端仓库，已经建成并在使用，不是本档案的证据）。

### 四、还开着的（记为未决，不是决定）
- 没有结存的列表（只有按键读取一份结存）；委外加工单的读取不含物料交接。
- 偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential`（早已存在）：见过两次，都是重跑后成功；原因没有查明。
- 此前各项照旧（设计文件 6.9，原 6.8）。

### 五、文档改了哪里
- 《单据编号设计 V0.1》：封面（负责人的决定五项）、原话第 8、9 句、裁决八项；第 02 章的表（委外加工单、入库单、出库单、库存调整单、索赔的“今天”写明哪条读取显示号码）；3.7、3.8 与 6.7 的第 4 批改为在 `main`；6.5、6.6 的行写明读取；新的 6.8（读取、库存流水的可见性、运维须知、门禁）；6.9 还开着的（去掉 MFG、STK、CLM 的读取与本机连接数两项）；07。
- Context Map：MFG、STK、CLM 的 `queries` 加八条，`make allowlist` 重生成白名单（只有头部的哈希变了）。
- 错误码目录：`NOT_FOUND`（看不见的与不存在的答得一样；索赔的路径）。
- 战术模型：`MFG-AGG-SubcontractOrder`、`MFG-AGG-CollaborationPlan`、`STK-AGG-StockLedger`、`CLM-AGG-ClaimCase`、`POL-AGG-DocumentNumberSequence` 的备注；第 4 批的备注改为在 `main`；`POL-INV-008` 的状态。
- 工程契约页（读取 165 条）、战术页、实施总计划与 WBS（`S7-12` 的说明，仍为 `PARTIAL`）、S4 执行报告 `S4-D36` 的后记、仓库根目录 `README.md`（本机门禁一节写明 100 个连接与 `BRANT_PG_MAX_CONNECTIONS`；V1.23 段“本机容器有 300 个连接”改为当时如此；V1.25 段与三个迁移的升级段）。

### 六、构建器与证据
- 构建器：版本 1.25；“已在取号：本机分支”的标签不再带分支名（现在没有这种类型）；KPI 改为 #28—#33 在 `main` 与读取单元的提交；新增读取单元门禁表与证据目录 26 的文件检查，源码快照先对照 26 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/26_S7_DOCUMENT_READS_EVIDENCE`：#33 与它在分支和 `main` 上的运行、本版的源码快照（`1f770a4` 的源码）、代码单元与主导者的本机门禁、脚本化评测的 `summary.md` 与 `report.json`、运维须知。25 号目录仍是 V1.24 当天的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.24 · 2026-12-09 · S7-12 第 4 批：客户与供应商对账单、贷项通知、收款单、付款单、费用单、应付调整取正式编号——26 种单据都有命令取号（本机分支，不在 main）；第 3 批在 main

基于 `main` `d0be7dd`（拉取请求 #32 的合并）上的本机分支 `s7/12d-settlement-numbers`，尖端 `bbeba5e`：五个代码提交（`1d6cde6` 至 `f4a90fc`），主导者把 `main` 合并进来（`8008bbc`），再加评审轮的三个提交（`4f424ef`、`77cbdcf`、`bbeba5e`）。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。它经过一轮独立评审：评审者是一个独立的代理，只读，不是人；它提出一个中等缺陷（为一项已经结清的索赔补救退款时取了付款单号）、一个合并后的问题（没有测试再走到下面的 QLT 修正）与三个低级问题，都在一轮修改里处理了。**从这一批起，门禁在一个与 CI 一样只有 100 个连接的容器上跑。**

### 升级须知（给运维；随这部分代码发布时生效）
1. **发布之前，每家公司都要为客户对账单（`sales_statement`）、供应商对账单（`purchase_statement`）、贷项通知（`credit_note`）、收款单（`fund_receipt`）、付款单（`fund_payment`）、费用单（`charge`）、应付调整（`payable_adjustment`）发布编号规则**（设置 › 单据编号，或对每个类型的 `number_sequence` 执行 `config.save_draft` 与 `config.publish`）。命令只从类型在用的规则取号，没有别的来源（负责人 2026-12-02 的决定，不回退）。没有规则时，`settlement.confirm`、`fund.record`、`credit.confirm`（确认；驳回不需要规则）、`charge.confirm` 与 `payable_adjustment.confirm`（确认）在指向单据的成员（`/args/statement_id`、`/args/fund_record_id`、`/args/credit_note_id`、`/args/charge_id`、`/args/adjustment_id`）上被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪条规则：销售对账单要 `sales_statement` 的规则，采购对账单要 `purchase_statement` 的规则，钱进来要 `fund_receipt` 的规则，钱出去（付款、退款、退回的收款）要 `fund_payment` 的规则。某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条；没有迁移替它修。
2. **执行这些命令的人还要持有 `number.issue`，并且发布之前要重新分配岗位。** 持有这些命令的岗位模板——资金（`treasury`：`settlement.confirm`、`fund.record`、`charge.confirm`）与信用经理（`credit_manager`：`credit.confirm`、`payable_adjustment.confirm`）——都持有它，但岗位模板的权限是在分配岗位时复制进授权的，而这两个模板自 2026-12-02（`4a6dcdb`）才持有 `number.issue`。在那之前分配、之后没有重新分配的资金或信用经理**从这一版起被拒**（在单据的成员上答 `PERMISSION_DENIED`，理由写明 `number.issue`），同样的调用在发布之前是能通过的。**发布之前，用这一版的二进制把每一个持有岗位模板的操作者重新分配一次**（`brant-admin assign`；由模板组成的租户岗位用 `brant-admin role`），并给每一个直接被授予其中某条命令的人加上 `number.issue`。
3. **应用 `stl/000012` 时 `brant-api` 与全部 `brant-worker` 停着**，二进制与文件一起部署：迁移之前的二进制在新结构上被守卫拒绝（没有号的对账单在插入时、资金记录在提交时，以及没有号的贷项、应付调整与费用的确认），带着迁移的二进制在旧结构上缺列。**迁移之后要退回旧二进制只能恢复数据库。**（两个方向都实际运行过。）
4. 锁，每把从它的语句持有到文件提交（`brant-migrate` 不设 `lock_timeout`）：`settlement_statement`、`fund_record`、`credit_note`、`payable_adjustment`、`charge` 持 `ACCESS EXCLUSIVE`（检查新约束与建唯一索引，各扫描一遍表），`opening_balance` 从在它上面建约束触发器起持 `SHARE ROW EXCLUSIVE`。文件运行期间 STL 的结算、资金、信用、费用、核销与期初命令都不能运行，任何锁对账单或资金记录的操作也不能。表里的行都没有编号，扫描不会拒绝什么，时长取决于表的大小。
5. `brant-migrate` 之后**再执行一次 `deploy/postgres/10_app_grants.sql`**：应用角色需要 `credit_note`、`payable_adjustment` 与 `charge` 的 `UPDATE (number)`；没有它，贷项与应付调整的每一次决定、费用的每一次开票、确认与分摊都会失败。
6. 发布时还在途中的命令，**等它的第一次尝试结束之后**，可以用原来的幂等键再发。
7. 不为过去发号：改动之前的对账单、资金记录，以及改动之前确认的贷项、调整与费用没有号；改动之前申请或登记、发布之后确认的贷项、调整与费用在确认时取号。期初余额与冲销永远不取号。

同样的步骤在 `migrations/stl/000012_stl_settlement_numbers.sql` 的开头与仓库根目录的 `README.md`。

### 一、状态
- **26 种单据都有命令取号**（第 4 批在本机分支）。`S7-12` 仍为 `PARTIAL`：第 1—3 批在 `main`，第 4 批进入 `main` 并有成功的远程运行之前不改状态。之后还有两件不属于 `S7-12` 的：`S7-11` 的工作台“单据编号”页面（在前端仓库，已经建成并在使用，不是本档案的证据，`S7-11` 仍为 `PARTIAL`），以及 MFG、STK、CLM 的 HTTP 读取（`ADR-BR-NUM-007`，已定、未开始）。
- 第 3 批与档案 V1.23 已随拉取请求 [#32](https://github.com/idp-xyz/idp-brantgo/pull/32)（头提交 `91ebc90`，32 项检查全部成功）于 2026-12-09T12:06:52Z 进入 `main`，合并提交 `d0be7dd`，`main` 上的推送运行 [48298253742](https://github.com/idp-xyz/idp-brantgo/actions/runs/48298253742) 结论成功，16 项作业全部成功。修正之后的树在分支上的推送运行 48294576071 一次成功；拉取请求运行 48294589642 第一次在“bootstrap race 6/6”失败：`TestWorkerAgentTraceIsOptInAndHoldsNoCredential` 的结束记录是 `verifying`／`INTERNAL`；重跑那一项后成功。这个测试与 `S7-12` 无关，早已存在：拉取请求 #22 的运行 45833306207 第一次尝试的“bootstrap 6/6”是同样的现象。V1.23 写的“没有推送、不在 main”是它归档时的情况，V1.23 的条目（下）保持原样。

### 二、已建成（代码单元，本机分支 `bbeba5e`）
- **对账单**：`settlement.confirm` 确认对账单时取号，**类型由对账单定**——由 FUL 的出运行建出的销售对账单取 `sales_statement`（客户对账单），由 PUR 的交付行建出的采购对账单取 `purchase_statement`（供应商对账单），两者分开计数；号随贷项、调整、核销与冲销保留。
- **资金记录**：`fund.record` 登记时取号，**类型由钱的方向定**：钱进来——收款（`receipt`）、非货款收款（`non_goods`）、结汇（`fx_conversion`）、退回的付款——取 `fund_receipt`（收款单）；钱出去——付款（`payment`）、退款（`refund`）、退回的收款——取 `fund_payment`（付款单）。**六种资金记录都编号，结汇取收款单号**：这是主导者在评审轮定的（设计原来只写了收款单与付款单）。
- **贷项通知、费用单、应付调整**：在 `credit.confirm`、`charge.confirm`、`payable_adjustment.confirm` 确认时取号；贷项与调整被驳回时不取号，也不需要规则。`credit.confirm` 与 `payable_adjustment.confirm` 新加了准备阶段。
- **不取号的**：期初余额（期初应收、应付、预收、预付）不是单据，迁移的守卫拦着；`settlement.reverse` 与 `fund.reverse` 不写新的对账单或资金记录，被冲销的单据保留它的号，冲销凭证留给 `S7-08`。
- 号存在各自的表（迁移 `stl/000012`），公司内唯一、不可改；读取与事件带它（贷项与调整的事件用 `credit_note_number`、`adjustment_number`）；没有新读取，OpenAPI 文件没有变；没有分页列表，所以没有按号过滤。Context Map 的 R33 POL → STL 加 `NumberIssue v1`，关系仍是 93 条。
- **评审轮修正的中等缺陷**：为一项已经结清的索赔补救退款，原来在准备阶段取了付款单号；现在准备阶段就答 `CLAIM_REMEDY_ALREADY_SETTLED`，不取号。
- **范围之外（`f4a90fc`，QLT）**：同一份新检验的两次记录同时到达时，第二份现在由第一份回答，不再被判 `INSPECTION_QUANTITY_EXCEEDED`；它取代了 `27fc6b6` 挪开竞态测试的做法，竞态测试回到原来的受检对象上并被做成确定的。V1.23 记下的“QLT 对并发重复记录拒绝而不是回答”因此在本机分支上关闭。
- 门禁（**代码单元**在 `bbeba5e` 上执行，容器以 100 个连接新建；档案单元没有重跑）：`CI=true make check` 0（**主导者**另跑一次，0）；`CI=true make integration` 0（1028 个 bootstrap 测试，262＋254＋244＋268，与 222 个包，墙钟 628 秒）；`CI=true make ai-eval` 0（脚本化 85／85，`summary.md` 与 `report.json` 收进证据目录）。代码单元把两个方向的二进制都实际跑过。主导者另把 `stl/000012` 应用到负责人演示数据库的一份副本上（1 个已应用，再执行一次 0 个），那里的单据类型目录报告 26 种单据都有命令取号——这是演示数据上的一次运行，不是测试。没有执行 `make race`、负载、真实模型套件与 GitHub Actions。

### 三、还开着的（记为未决，不是决定）
- 偶发测试 `TestWorkerAgentTraceIsOptInAndHoldsNoCredential`（早已存在，与 `S7-12` 无关）：见过两次（#22 的“bootstrap 6/6”、#32 的“bootstrap race 6/6”），都是重跑后成功；原因没有查明。
- 本机测试容器要不要用 CI 的 100 个连接，仍由负责人定（代码单元从这一批起已经在 100 个连接上跑门禁）。
- 争用之下号会取给最终没有写下的单据（例如同一笔收款的两次退款同时到达，可能都取了付款单号而只写下一条）；按月的收付款单序列在负载下会有空号——设计文件 3.8 接受的空号。
- 此前各项照旧（设计文件 6.8，原 6.7）。

### 四、文档改了哪里
- 《单据编号设计 V0.1》：封面；第 02 章的表（第 3 批“已在取号”，第 4 批七种标着在本机分支；26 种都已取号）与 2.3（期初余额与冲销）；3.7 新增“单据决定类型”；3.8、5.5、5.6 补第 4 批；6.1、6.3；6.6 第 3 批在 `main`（含 #32 的运行）；新 6.7 第 4 批（含运维须知）；“还开着的”移为 6.8；第 07 章。
- 错误码目录：`PERMISSION_DENIED`、`BUSINESS_KEY_CONFLICT`、`CONFIG_NOT_ACTIVE`、`SEQUENCE_EXHAUSTED` 的说明（第 4 批的命令与指向）与所属上下文。
- 战术模型：`STL-AGG-SettlementStatement`（含贷项与应付调整）、`STL-AGG-FundRecord`、`STL-AGG-Charge` 的备注；`QLT-AGG-Inspection` 的备注（`f4a90fc`）；第 3 批的备注改为在 `main`；`POL-AGG-DocumentNumberSequence` 的备注与 `POL-INV-008` 的状态。
- Context Map：R33 的文字是代码单元写的，原样；生成页与哈希随之更新。
- 工程契约页（没有新读取，仍是 157 条）、战术页、实施总计划与 WBS（`S7-11`、`S7-12`）。

### 五、构建器与证据
- 构建器：版本 1.24；“已在取号：本机分支”的标签改为第 4 批的分支；新增证据目录 25 的文件检查，源码快照先对照 25 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/25_S7_SETTLEMENT_NUMBERS_EVIDENCE`：#32 与它在分支和 `main` 上的运行、本版的源码快照（`bbeba5e` 的源码）、代码单元与主导者的本机门禁、脚本化评测的 `summary.md` 与 `report.json`、运维须知。24 号目录仍是 V1.23 的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.23 · 2026-12-09 · S7-12 第 3 批：验货报告、出运单、报关资料、入库单、出库单、库存调整单、索赔取正式编号（本机分支，不在 main）；第 2 批在 main

基于 `main` `d3ab79f`（拉取请求 #31 的合并）加本机分支 `s7/12c-fulfilment-numbers` 的十个代码提交（`234fc68` 至 `27fc6b6`）。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。它经过一轮独立评审：评审者是一个独立的代理，只读，不是人；代码里没有高或中等严重度的缺陷，它对运维须知、给前端的契约与两个循环测试的意见在一轮修改（`c73a105`、`1373ea6`）里都已处理。

### 升级须知（给运维；随这部分代码发布时生效）
1. **发布之前，每家公司都要为验货报告（`inspection`）、出运单（`shipment`）、报关资料（`export_declaration`）、入库单（`stock_receipt`）、出库单（`stock_issue`）、库存调整单（`stock_adjustment`）、索赔（`claim`）发布编号规则**（设置 › 单据编号，或对每个类型的 `number_sequence` 执行 `config.save_draft` 与 `config.publish`）。命令只从类型在用的规则取号，没有别的来源（负责人 2026-12-02 的决定，不回退）。没有规则时，`inspection.record`、`shipment.prepare`（新出运）、`declaration_case.confirm`、`stock.receive`、`stock.issue`、`stock.adjust` 与 `claim.open` 在指向单据的成员（`/args/inspection_id`、`/args/shipment_id`、`/args/declaration_id`、`/args/movement_id`、`/args/claim_id`）上被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪条规则。某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条；没有迁移替它修。没有启用 STK 的公司照旧被拒（`DEPENDENCY_NOT_SUPPORTED`），启用之前不需要库存单据的规则。
2. **执行这些命令的人还要持有 `number.issue`，并且发布之前要重新分配岗位。** POL 以执行命令的人的身份发号。持有这些命令的岗位模板（`quality_inspector`、`merchandiser`、`documentation`、`purchaser`、`administrator`、`sales_clerk`）都持有它，但岗位模板的权限是在分配岗位时复制进操作者的授权的，而 `quality_inspector` 与 `merchandiser` 自 2026-12-02（`4a6dcdb`）才持有 `number.issue`。在那之前分配、之后没有重新分配的质检或跟单，持有 `inspection.record`、`shipment.prepare` 或 `claim.open` 却没有 `number.issue`，**从这一版起被拒**——同样的调用在发布之前是能通过的（在单据的成员上答 `PERMISSION_DENIED`，理由写明 `number.issue`；对质检，是第一条需要它的质检命令）。**发布之前，用这一版的二进制把每一个持有岗位模板的操作者重新分配一次**（`brant-admin assign`；由模板组成的租户岗位用 `brant-admin role`），并给每一个直接被授予其中某条命令、不是经由这样的岗位得到它的人加上 `number.issue`。
3. **应用 `qlt/000005`、`ful/000015`、`cnx/000011`、`stk/000002`、`clm/000002` 时 `brant-api` 与全部 `brant-worker` 停着**，二进制与文件一起部署。迁移之前的二进制在迁移之后的结构上跑不了：守卫拒绝它插入检验、出运、入库／出库／调整流水与索赔，以及确认报关案（都没有号）；带着迁移的二进制在迁移之前的结构上也跑不了（缺列）。**迁移之后要退回旧二进制只能恢复数据库。**（两个方向都实际运行过。）
4. 锁，每把从它的语句持有到文件提交（`brant-migrate` 不设 `lock_timeout`）：`inspection`、`shipment`、`declaration_case`、`stock_movement`、`claim_case` 持 `ACCESS EXCLUSIVE`，期间扫描一遍表检查新列带来的约束、再扫描一遍建唯一索引；表里的行都没有编号，扫描不会拒绝什么，时长取决于表的大小。`stk/000002` 提交之前，库存不能收、发、调整、交接，也不能从库存出运。
5. `brant-migrate` 之后**再执行一次 `deploy/postgres/10_app_grants.sql`**：应用角色需要 `brant_cnx.declaration_case` 的 `UPDATE (number)`；没有它，报关案的每一次修订、确认、提交与回执都会失败。其余四张表不需要新授权。
6. 发布时还在途中的命令，**等它的第一次尝试结束之后**，可以用原来的幂等键再发：这七条命令在发布之前不问 POL，请求哈希不变，问 POL 用的键由它们自己的键导出。第一次尝试还在运行时重发，可能被拒而不是得到回答（STK 在 `/args/movement_id` 上答 `BUSINESS_KEY_CONFLICT`，发布之前就是这样）。
7. 不为过去发号：改动之前的检验、出运、库存流水与索赔没有号，改动之前确认的报关案也没有；改动之前编制、发布之后确认的报关案在确认时取号。出运确认与物料交接写的库存流水永远不单独取号。

同样的步骤在 `migrations/ful/000015_ful_shipment_number.sql` 的开头与仓库根目录的 `README.md`。

### 一、负责人的决定（2026-12-09）
- “**同意，那三个模块的读取接口之后一起做**”（原话第 7 句，`ADR-BR-NUM-007`）：MFG（委外加工单）、STK（入库单、出库单、库存调整单）、CLM（索赔）的 HTTP 读取在 `S7-12` 之后作为一个单元一起做。已定、未开始；在那之前这些单据的号存下了、随事件发出，工作台看不到。WBS 没有为它新增一项。

### 二、状态
- `S7-12` 仍为 `PARTIAL`：四批中三批建成。第 2 批与档案 V1.22 已随拉取请求 [#31](https://github.com/idp-xyz/idp-brantgo/pull/31)（头提交 `f1e0e07`，32 项检查全部成功）于 2026-12-09T07:22:32Z 进入 `main`，合并提交 `d3ab79f`，`main` 上的推送运行 [48251467305](https://github.com/idp-xyz/idp-brantgo/actions/runs/48251467305) 结论成功，16 项作业全部成功。分支上的推送运行 48249266413 与拉取请求运行 48249276736 第一次都在静态检查失败（汇总作业 `brant-ci` 随之失败）：GitHub 的运行器从 `gopkg.in` 取 Go 模块时得到 502（`yaml.v3`，以及它要的 `check.v1`），是外部故障；重跑之后两次运行都是 16 项作业全部成功。V1.22 写的“没有推送、不在 main”是它归档时的情况，V1.22 的条目（下）保持原样。第 3 批建成于本机分支；第 4 批（结算，7 类单据）未开始。

### 三、已建成（代码单元，本机分支 `1373ea6`）
- **验货报告**在每一次 `inspection.record` 时取号（`inspection.number`，迁移 `qlt/000005`）；复检或更正是新的检验，取自己的号，被取代的保留它的号。检验读取、受检对象读取与 `inspection_recorded.v1` 带它。
- **出运单**在一个出运 ID 第一次 `shipment.prepare` 时取号（`shipment.number`，迁移 `ful/000015`），随装箱、确认、取消保留，取消的出运留下空号。出运读取、订单履约读取与 `shipment_confirmed.v1` 带它。
- **报关资料**在 `declaration_case.confirm` 时取我方的号（`declaration_case.number`，迁移 `cnx/000011`），与海关的 `declaration_number` 并列；报关案读取与列表、`declaration_receipt_recorded.v1` 带它，确认本身不发事件。
- **入库单、出库单、库存调整单**在 `stock.receive`、`stock.issue`、`stock.adjust` 时各给一条流水取号（`stock_movement.number`，迁移 `stk/000002`，按月重置）；**索赔**在 `claim.open` 时取号（`claim_case.number`，迁移 `clm/000002`）。这两处只在进程内读取与事件里有号：STK、CLM 没有 HTTP 读取（见一）。
- **副作用记录不单独取号**：出运确认时 FUL 经 StockAvailability v1 写的出库流水（引用出运单）与物料交接的流水（引用交接；委外发料单的编号留到以后）。
- **争用之下的空号**：准备阶段能通过就取号，锁只在事务里；评审者观察到余额 10、同时五条 `stock.issue`，取了 5 个号、写下 3 条流水。这是设计文件 3.8 接受的空号；按月的入库与出库序列在负载下会有空号。
- 七条命令都不带 `sequence_ref`，按单据类型、以执行人的身份、以单据自己的标识为业务引用取号；拒绝都在指向单据的成员上。没有新读取，已有读取只多了 `number` 成员，OpenAPI 文件没有变；没有分页列表，所以没有按号过滤。Context Map 新增 R91 POL → QLT、R92 POL → STK、R93 POL → CLM（共 93 条关系），R49、R50 写明取号。岗位模板没有改。
- **工作台对取号拒绝的做法**（设计文件新 5.6，主导者定）：`CONFIG_NOT_ACTIVE` 与 `SEQUENCE_EXHAUSTED` 链接到编号规则；`BUSINESS_KEY_CONFLICT` 只显示理由、不链接（它也可能是“这个标识已经属于另一个请求”，例如重复点击）；写明 `number.issue` 的 `PERMISSION_DENIED` 请管理员授权。
- 测试共用的辅助函数 `waiters()` 现在只数在等测试自己持有的那一行的会话，第 1、2 批的测试也用它；QLT、CNX、STK 的重新准备各有一个测试证明（重试次数设为 0 时它们失败）。
- 门禁（**代码单元**在 `1373ea6` 上执行，档案单元没有重跑）：`CI=true make check` 0（**主导者**另跑一次，0）；`CI=true make integration` 0（1009 个 bootstrap 测试，257＋252＋235＋265，与 222 个包，墙钟 602 秒）；`CI=true make ai-eval` 0（脚本化 85／85，`summary.md` 与 `report.json` 收进证据目录）。代码单元把两个方向的二进制都实际跑过。主导者另把五个迁移应用到负责人演示数据库的一份副本上（5 个已应用，再执行一次 0 个）。没有执行 `make race`、负载、真实模型套件与 GitHub Actions。

### CI 上的失败与修正
本版的第一稿（`4ae5dc6`）随拉取请求 #32 推送后，分支上的推送运行 48277608052 与拉取请求运行 48277621367 都失败了：作业“bootstrap 6/6”与“bootstrap race 6/6”在 `TestWaitersCountsOnlyTheTestsOwnSessions` 上报 “remaining connection slots are reserved for roles with the SUPERUSER attribute”——测试的辅助函数 `waiters()` 每次轮询都新开一个迁移角色连接池、到测试结束才关，这个测试有意轮询 5 秒，把 CI 的 PostgreSQL（默认 100 个连接）用尽；本机的测试容器给了 300 个连接，所以代码单元的本机门禁通过了。两次运行的静态检查还都遇到外部故障（运行器从 `gopkg.in` 取 `yaml.v3` 得到 502）。CI 修正 `27fc6b6` 让每个测试只开一个迁移角色连接池（这个测试的峰值从 92 降到 5），并把一个偶发失败的 QLT 竞态测试挪到它自己的受检对象上；代码单元在一个 `max_connections` 为 100 的容器上照 CI 的切法跑了第 6 片（普通与竞态各 183／183；同样的运行在 `1373ea6` 上失败），又跑了完整的集成（1009 个 bootstrap 测试与 222 个包），`make check` 0；主导者在合并后的 `df95321` 上 `make check` 0。脚本化评测没有重跑（只改了测试），修正还没有远程运行。

### 四、还开着的（记为未决，不是决定）
- STK 对同一个键的并发重发答 `BUSINESS_KEY_CONFLICT`，而不是重放第一次的回答（发布之前就是这样；运维须知第 6 条据此要求等第一次尝试结束再重发）。
- QLT 对一份新检验的并发重复记录（同一请求、另一个键），在受检对象放不下两份时被拒（`INSPECTION_QUANTITY_EXCEEDED`），而不是得到第一份的回答（发布之前就是这样，与上一条同一类；CI 修正时发现）。
- **本机的测试容器要不要用 CI 的 100 个连接，由负责人定。** 代码单元的分析：CI 每个作业一台服务器（100 个，97 个可用），本机四片与其余的包共用一台，所以本机整台设 100 比 CI 略严、对单个测试一样严；完全照 CI 的做法是服务器保持 300，每片的数据库设 `CONNECTION LIMIT 97`，其余的包用单独的数据库。修正之后整个本机运行的峰值约 38 个连接。现在没有改。
- 此前各项照旧：`quote.formalize` 的准备阶段（`S3-04`）；评测族 `an06` 的端口问题；改动之前核实的交付；此前已取号的五条命令的 `sequence_ref`；老公司里两条在用规则时这五条命令的做法；订单读取里的 `number`。见设计文件 6.7（原 6.6）。

### 五、文档改了哪里
- 《单据编号设计 V0.1》：封面；第 01 章负责人原话第 7 句与 `ADR-BR-NUM-007`（七项裁决）；第 02 章的表（第 2 批“已在取号”，第 3 批七种标着在本机分支）与 2.3 的副作用记录；3.7、3.8（第 3 批照此建成，争用之下的空号）；5.5 补第 3 批的命令与指向；新 5.6 页面怎样对待取号的拒绝；6.1、6.3；6.5 第 2 批在 `main`（含 #31 的运行）；新 6.6 第 3 批（含运维须知）；“还开着的”移为 6.7；第 07 章。
- 错误码目录：`PERMISSION_DENIED`、`BUSINESS_KEY_CONFLICT`、`CONFIG_NOT_ACTIVE`、`SEQUENCE_EXHAUSTED` 的说明与所属上下文。
- 战术模型：`QLT-AGG-Inspection`、`FUL-AGG-Shipment`、`CNX-AGG-DeclarationCase`、`STK-AGG-StockLedger`、`CLM-AGG-ClaimCase` 的备注；第 2 批的备注改为在 `main`；`POL-AGG-DocumentNumberSequence` 的备注与 `POL-INV-008` 的状态。
- Context Map：R91—R93 与 R49、R50 的文字是代码单元写的，原样；生成页与哈希随之更新。
- 工程契约页的读取目录说明（没有新读取，仍是 157 条）、战术页的单据编号一段、实施总计划与 WBS（`S7-12`）。

### 六、构建器与证据
- 构建器：版本 1.23；“已在取号：本机分支”的标签改为第 3 批的分支；负责人原话表的表头不再只写 2026-12-02；新增证据目录 24 的文件检查，源码快照先对照 24 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/24_S7_FULFILMENT_NUMBERS_EVIDENCE`：#31 与它在分支和 `main` 上的运行、本版的源码快照（`27fc6b6` 的源码）、代码单元与主导者的本机门禁、脚本化评测的 `summary.md` 与 `report.json`、运维须知。23 号目录仍是 V1.22 的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.22 · 2026-12-09 · S7-12 第 2 批：供应商询价、采购订单变更、供应商交货单、委外加工单取正式编号（本机分支，不在 main）；第 1 批在 main

基于 `main` `17ec313`（拉取请求 #30 的合并）加本机分支 `s7/12b-purchase-numbers` 的十三个代码提交（`1ab2fd1` 至 `a01629d`）。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。它经过一轮独立评审：评审者是一个独立的代理，只读，不是人；提出的六个问题在一轮修改（`c2c12bb` 至 `acdfd5c`）里都已处理；之后按主导者的决定做了第二轮（`c1b38ea`）。最后一个提交 `a01629d` 修正单据类型目录（见二）。

### 升级须知（给运维；随这部分代码发布时生效）
1. **发布之前，每家公司都要为供应商询价（`supplier_rfq`）、采购订单变更（`purchase_order_change`）、供应商交货单（`supplier_delivery`）、委外加工单（`subcontract_order`）发布编号规则**（设置 › 单据编号，或对每个类型的 `number_sequence` 执行 `config.save_draft` 与 `config.publish`）。命令只从类型在用的规则取号，没有别的来源（负责人 2026-12-02 的决定，不回退）。没有规则时，`supplier_rfq.save_draft`（新询价，以及还没有编号的草稿）、`supplier_rfq.record_issued`（还没有编号的草稿）、`purchase.commitment.change.apply`、`supplier_delivery.verify`（还没有编号的交付）与 `subcontract_order.issue` 被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪条规则。某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条；没有迁移替它修。
2. **执行这些命令的人还要持有 `number.issue`**：POL 以执行命令的人的身份发号。采购岗位模板持有它；直接被授予其中某条命令、却不是经由持有 `number.issue` 的岗位得到它的人，在指向单据的成员（`/args/id`、`/args/change_id`、`/args/delivery_id`、`/args/subcontract_id`）上被拒 `PERMISSION_DENIED`，理由写明 `number.issue`——同样的调用在发布之前是能通过的。**发布之前给这样的人授予 `number.issue`。** 自 `S7-12` 第 1 批起，`rfq.confirm_scope`、`order.activate`、`order.amendment.apply` 与 `order.document.generate` 也是如此，从这一版起同样这样回答（之前它们在 `/` 上答 `PERMISSION_DENIED`）。
3. **应用 `sup/000004`、`pur/000008`、`mfg/000002` 时 `brant-api` 与全部 `brant-worker` 停着**，二进制与文件一起部署。迁移之前的二进制在迁移之后的结构上跑不了：守卫拒绝它插入供应商询价、保存与发出没有编号的草稿、应用变更、核实没有编号的交付（在提交时）、插入委外加工单；带着迁移的二进制在迁移之前的结构上也跑不了（缺列）。**迁移之后要退回旧二进制只能恢复数据库。**（两个方向都实际运行过。）
4. 锁，每把从它的语句持有到文件提交（`brant-migrate` 不设 `lock_timeout`）：`purchase_commitment_change` 与 `supplier_delivery`（`pur/000008`）、`supplier_rfq`（`sup/000004`）、`subcontract_order`（`mfg/000002`）持 `ACCESS EXCLUSIVE`，期间扫描一遍表检查新列带来的约束、再扫描一遍建唯一索引；`supplier_delivery_version` 持 `SHARE ROW EXCLUSIVE`（约束触发器 `supplier_delivery_zz_numbered` 建在它上面）：文件提交之前不能记录也不能决定交付声明。表里的行都没有编号，扫描不会拒绝什么，时长取决于表的大小。
5. `brant-migrate` 之后**再执行一次 `deploy/postgres/10_app_grants.sql`**：应用角色需要 `supplier_rfq`、`purchase_commitment_change`、`supplier_delivery` 的 `UPDATE (number)`；没有它们，供应商询价的每一次保存、发出与关闭，变更的每一次决定与应用，交付的每一次更正记录与决定都会失败。`subcontract_order` 不需要新授权。
6. 发布时还在途中的命令可以用原来的幂等键再发：这四条命令在发布之前不问 POL，请求哈希不变，问 POL 用的键由它们自己的键导出。
7. 不为过去发号：改动之前的单据没有号。改动之前的供应商询价草稿在下一次保存时取号，不再保存就在发出时取号；改动之前已核实的交付，只有在发布之后核实它的更正时才取号；改动之前已应用的变更与已下达的委外单没有号。

同样的步骤在 `migrations/pur/000008_pur_change_delivery_numbers.sql` 的开头与仓库根目录的 `README.md`。

### 一、状态
- `S7-12` 仍为 `PARTIAL`：四批中两批建成。第 1 批与档案 V1.21 已随拉取请求 [#30](https://github.com/idp-xyz/idp-brantgo/pull/30)（头提交 `9ee12b8`，32 项检查全部成功）于 2026-12-03T05:03:40Z 进入 `main`，合并提交 `17ec313`，推送运行 [47039801178](https://github.com/idp-xyz/idp-brantgo/actions/runs/47039801178) 结论成功，16 项作业全部成功；V1.21 写的“没有推送、不在 main”是它归档时的情况，V1.21 的条目（下）保持原样。第 2 批建成于本机分支；第 3、4 批（14 类单据）未开始。

### 二、已建成（代码单元，本机分支 `c1b38ea`）
- **供应商询价**在保存一份还没有编号的询价时取号（新询价的第一次保存，或改动之前保存的草稿的下一次保存），这样的草稿不再保存而直接登记发出（`supplier_rfq.record_issued`）时在发出时取号（`supplier_rfq.number`，迁移 `sup/000004`）；按 ID 读取、列表（过滤 `?number=`）与事件 `supplier_rfq_issued.v1` 带它。目录的 `numbered_by` 列出这两条命令：`c1b38ea` 的目录只列了 `save_draft`，档案单元与前端的走查（`RFQ-2026-000002` 是在发出时取的号）都发现了，代码单元在 `a01629d` 里补上，并把目录与代码对照的测试换成逐条命令读取代码里每一次取号请求的一条（13 个请求，8 个按类型、5 个指定序列；其余 25 行与代码一致）。设计指定的命令仍是 `save_draft` 一条。
- **采购订单变更**在 `purchase.commitment.change.apply` 时取号（`purchase_commitment_change.number`，迁移 `pur/000008`），取消不编号；变更读取的 `number`、承诺读取的 `revisions[].change_number`、事件 `purchase_commitment_changed.v1` 的 `change_number`（`po_number` 仍是采购订单的号）。
- **供应商交货单**在交付第一次核实时取号（交付根上的 `supplier_delivery.number`），驳回不取号，之后核实的更正保留原号；交付读取、承诺的交付列表与 `supplier_delivery_verified.v1` 带它；供应商自己的号仍是 `versions[].supplier_reference`。
- **委外加工单**在 `subcontract_order.issue` 创建委外单时取号（`subcontract_order.number`，迁移 `mfg/000002`）；只有进程内读取与事件 `subcontract_order_issued.v1` 带它——MFG 没有 HTTP 读取。Context Map 新增 R90 POL → MFG（共 90 条关系），R07 与 R48 写明取号。
- 四条命令都不带 `sequence_ref`，按单据类型、以执行人的身份、以单据自己的标识为业务引用取号；没有新成员、请求哈希不变、回执里没有号码。PUR 没有变更与交付的分页列表，没有按号过滤；按号找用 `pol.issued_number.list`。
- **取号的时机**（设计文件新 3.8，主导者的决定）：准备阶段只判断本上下文的行与可见性，上游守卫只在事务里。评审轮把第 1 批的 `order.amendment.apply`、第二轮把 `order.activate` 也改成这样：被上游守卫拒绝的生效或应用把号留给下一次；上游守卫与 POL 都会拒绝时命令先答 POL 的拒绝，`order.check` 仍先答守卫的。
- **评审轮也改了第 1 批**：`rfq.confirm_scope`、`order.activate`、`order.amendment.apply`、`order.document.generate` 的执行人缺 `number.issue` 时，在单据的成员上答 `PERMISSION_DENIED`，理由写明 `number.issue`（`polapi.AtDocument`；此前在 `/` 上）。以命名序列取号的四条命令不变。
- 门禁（**代码单元**在 `c1b38ea` 上执行，档案单元没有重跑）：`CI=true make check` 0（**主导者**另跑一次，0）；`CI=true make integration` 0（973 个 bootstrap 测试，251＋233＋228＋261，与 222 个包，墙钟 10 分 13 秒）；`CI=true make ai-eval` 第一次运行 0（脚本化 85／85，`summary.md` 与 `report.json` 收进证据目录）。代码单元把两个方向的二进制都实际跑过。主导者另把三个迁移应用到负责人演示数据库的一份副本上（3 个已应用，再执行一次 0 个）。目录修正 `a01629d` 的门禁是定向的（它只改目录的数据与测试）：**代码单元**的 `CI=true make check` 0，目录与供应商询价的 19 个集成测试在两次定向运行里通过（16 个、3 个）；**主导者**在合并后的 `a46d1a1` 上 `CI=true make check` 0；完整的集成与脚本化评测没有在它上面重跑。没有执行 `make race`、负载、真实模型套件与 GitHub Actions。

### 三、还开着的（记为未决，不是决定）
- `quote.formalize` 的准备阶段（`S3-04`）仍在事务之前的查找里运行上游守卫，正是 3.8 从 `S7-12` 的命令里去掉的做法；不在 `S7-12` 之内，没有改。
- 评测族 `an06` 偶尔丢一次试次：评测框架为它的 `brant-api` 选的临时端口，在 `brant-api` 绑定之前可能被占去（代码单元的分析）；`acdfd5c` 上前两次运行各 84／85，`c1b38ea` 上第一次 85／85。框架没有改。
- 改动之前核实的交付在更正被核实时取号（代码单元的选择）；MFG 没有 HTTP 读取。代码单元把这两点交主导者定夺。见设计文件 6.6。

### 四、文档改了哪里
- 《单据编号设计 V0.1》：封面；第 02 章的表（第 1 批“已在取号”，第 2 批四种标着在本机分支）；3.7 补“取号的人要有 `number.issue`”；新 3.8 取号的时机；5.5 补第 2 批的命令与指向；6.1、6.3；6.4 第 1 批在 `main`，并写明它的准备阶段随第 2 批改了；新 6.5 第 2 批（含运维须知）；原 6.5“还开着的”移为 6.6 并补上第 2 批的未决项；第 07 章。
- Context Map：R07 的事实补上“登记发出时”（代码单元写的是“保存即取号”）；`make allowlist` 只改了允许清单表头里 Context Map 的哈希。R90 与 R48 是代码单元加的，原样。
- 错误码目录：`PERMISSION_DENIED`、`BUSINESS_KEY_CONFLICT`、`CONFIG_NOT_ACTIVE`、`SEQUENCE_EXHAUSTED` 的说明与所属上下文。
- 战术模型：`SUP-AGG-SupplierRfq`、`PUR-AGG-PurchaseCommitment`、`PUR-AGG-SupplierDelivery`、`MFG-AGG-SubcontractOrder` 的备注；`INQ-AGG-CustomerRfq`、`TRD-AGG-SalesOrder`、`POL-AGG-DocumentNumberSequence` 的备注与 `POL-INV-008` 的状态。
- 工程契约页的读取目录说明（没有新读取，目录仍是 157 条）、战术页的单据编号一段、实施总计划与 WBS（`S7-12`）。

### 五、构建器与证据
- 构建器：版本 1.22，归档日 2026-12-09；“已在取号：本机分支”的标签改为第 2 批的分支；读 `pol/api/numbering.go` 目录的表达式允许一行在“今天取号的命令”之后换行（gofmt 把第 2 批的四行折开了，原表达式读不到它们）；新增证据目录 23 的文件检查，源码快照先对照 23 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/23_S7_PURCHASE_NUMBERS_EVIDENCE`：#30 与推送运行、本版的源码快照（`a01629d` 的源码，1,710 个文件）、代码单元与主导者的本机门禁、脚本化评测的 `summary.md` 与 `report.json`、运维须知。22 号目录仍是 V1.21 的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.21 · 2026-12-02 · S7-12 第 1 批：客户询价、销售订单、合同变更取正式编号（本机分支，不在 main）；一种单据类型一条编号规则，不回退

基于 `main` `fecde75`（拉取请求 #29 的合并）加本机分支 `s7/12a-sales-numbers` 的五个代码提交（`048536e`、`a93cc41`、`8011dc5`、`33e8861`、`197324f`）。档案单元只改文档；代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。它经过一轮独立评审：评审者是一个独立的代理，只读，不是人；提出的九个问题在一轮修改（`33e8861`）里都已处理，随后补全了运维须知（`197324f`）。

### 升级须知（给运维；随这部分代码发布时生效）
- **发布之前，每家公司都要为客户询价（`rfq`）、销售订单（`order`）、合同变更（`order_amendment`）发布编号规则**（设置 › 单据编号，或对每个类型的 `number_sequence` 执行 `config.save_draft` 与 `config.publish`）。**否则询价不能确认范围、订单不能生效、变更不能应用**：`rfq.confirm_scope`、`order.activate`、`order.amendment.apply` 被拒（`CONFIG_NOT_ACTIVE`），理由写明缺哪条规则；别的都照常。命令只从类型在用的规则取号，没有别的来源（负责人 2026-12-02 的决定，不回退）。某个类型有两条在用规则的公司被拒（`BUSINESS_KEY_CONFLICT`），直到退役到只剩一条；没有迁移替它修。
- **应用 `trd/000017` 时 `brant-api` 与全部 `brant-worker` 停着**，二进制与迁移一起部署：迁移之前的二进制在新结构上被新的守卫拒绝（不写 `order_number` 的生效、没有订单号的订单的销售合同文件、不写号码的变更应用），带着迁移的二进制在旧结构上缺列。**迁移之后要退回旧二进制只能恢复数据库。**
- 这个迁移从第一条语句到提交对 `sales_order`、`sales_order_amendment`、`sales_order_document` 持 `ACCESS EXCLUSIVE` 锁（抄合同号与建两个索引），长短取决于订单量；`brant-migrate` 不设 `lock_timeout`。
- `brant-migrate` 之后**再执行一次 `deploy/postgres/10_app_grants.sql`**：没有新的列授权，变更的每一次更新（提交、决定、应用、撤回）和每一次生效都会失败。
- 如果有订单的几份销售合同号码不同，迁移停下、什么都不应用，消息里写出那张订单。
- 发布时还在途中的命令可以用原来的幂等键再发（`order.document.generate` 从这一版起用自己的键问 POL）。
- `inq/000008` 与它一起发布。同样的步骤在 `migrations/trd/000017_trd_order_numbers.sql` 的开头与仓库根目录的 `README.md`。

### 一、负责人的决定（2026-12-02）
- “**用哪条编号规则是确定的，不能回退**”（`ADR-BR-NUM-006`，战术模型 `POL-INV-008`）。代码单元的第一版让三条命令可以带一个可选的 `sequence_ref`；按这句话改了（`a93cc41`）。落成的样子由主导者照这句话定：
  - 一种单据类型在一家公司里只有一条在用的编号规则：`config.publish` 不发布第二条（`BUSINESS_KEY_CONFLICT`，`/args/data/document_type`，理由写出占着的规则）；规则用它自己的新修订来改，或先退役再换。草稿的预览与目录里草稿的一行事先给出这个拒绝，`rule_of_type` 指出那条规则。
  - 三条新取号的命令不带 `sequence_ref`，用类型在用的规则；没有就拒绝，不占号，什么都不顶替（标准模板、草稿、已退役的规则、别的类型的规则、订单的来源报价号都不行）；两条都在用的老公司被拒，直到退役到只剩一条，系统不替人选。
  - 单据取到的号不随规则以后的变化而改变。
- 此前已取号的五条命令（`quote.activate`、`quote.replace`、`purchase.commitment.issue`、`shipment_document.prepare`、`order.document.generate`）保留 `sequence_ref`：报价的序列封存在商业文档里，也是 Q01 工具的成员，改成可选会移动 Q01 的钉住值。列为未决（设计文件 6.5）。

### 二、状态
- `S7-12` 由 `NOT_STARTED` 改为 `PARTIAL`：四批中的第 1 批（销售链）建成于本机分支；其余三批（18 类单据）未开始。
- `S7-11` 仍为 `PARTIAL`：它的后端与档案 V1.20 已随拉取请求 [#29](https://github.com/idp-xyz/idp-brantgo/pull/29)（头提交 `0bb8b0c`，32 项检查全部成功）于 2026-12-02T13:16:24Z 进入 `main`，合并提交 `fecde75`，推送运行 [46889731588](https://github.com/idp-xyz/idp-brantgo/actions/runs/46889731588) 结论成功，16 项作业全部成功；页面在前端仓库，不是本档案的证据。V1.20 写的“没有推送、不在 main”是它归档时的情况；V1.20 的条目（下）保持原样。

### 三、已建成（代码单元，本机分支 `197324f`）
- **客户询价**在 `rfq.confirm_scope` 时取号（`customer_rfq.number`，迁移 `inq/000008`）；按 ID 读取、列表（过滤 `?number=`）与事件 `rfq_scope_confirmed.v1` 带它。
- **销售订单**有它自己的号 `order_number`（就是销售合同号），在 `order.activate` 或生成销售合同文件时取，哪个先就由哪个取，业务引用都是订单 ID，所以订单与它的销售合同同号（`sales_order.order_number`，迁移 `trd/000017`）；读取与列表的 `order_number`、`quote_number`，过滤 `?order_number=`，事件 `order_activated.v1` 的 `order_number`。**成员 `number` 与事件里的 `number` 仍是来源报价的号**，`quote_number` 是它名副其实的名字。一份报价分批下的订单各有各的号。
- **合同变更**在 `order.amendment.apply` 时取号（`sales_order_amendment.number`）；订单读取的 `amendments[].number`，事件 `order_amended.v1` 的 `amendment_number`。
- **改动之前的单据不补号**；只有已经生成过销售合同文件的订单，迁移把那份合同的号抄到订单上（没有发新号）。
- POL：`number.issue` 可以只说单据类型（`document_type`），业务引用已有的号原样取回，不论是哪一个序列发的；进程内回执 `NumberReceipt` 说出发号的序列修订；新增进程内读取 `pol.number.check`（`CheckNumberIssue`，权限 `pol.read`，记入审计），`trd.order.check` 用它说明生效会不会因取号被拒，`OrderCheck` 增加 `reason`。目录的 `sequences[].draft`，预览的 `rule_of_type` 与 `numbers_at_local`；没有 `numbers_at` 时也没有 `last_value`。
- 门禁（**主导者**在 `197324f` 上执行，档案单元没有重跑）：`CI=true make check` 0；`CI=true make integration` 0（937 个 bootstrap 测试，243＋225＋218＋251，与 222 个包，墙钟 9 分 25 秒）；`CI=true make ai-eval` 0（脚本化 85／85）。没有执行 `make race`、真实模型套件与 GitHub Actions。主导者另把两个迁移应用到负责人演示数据库的一份副本上（“2 applied, 140 already recorded”，再执行一次“0 applied, 142 already recorded”），演示里六张已生效的订单都没有拿到订单号（它们都没有销售合同文件）。

### 四、文档改了哪里
- 《单据编号设计 V0.1》：封面与第 01 章（负责人原话第 6 句、`ADR-BR-NUM-006`）；第 02 章的表（`rfq`、`order`、`order_amendment` 已在取号，标着在本机分支）；新 3.7 按单据类型取号；第 05 章写后端在 `main`，新 5.5 一种单据类型一条规则；第 05 章的不变量清单加两条；第 06 章的取号做法与共同要做的事（不带 `sequence_ref`），新 6.4 第 1 批（含运维须知）与 6.5 还开着的；第 07 章的证据。
- Context Map：POL 的读取目录加 `pol.number.check`（共 157 条）；R47 与 R15 的事实说明按类型取号；`make allowlist` 只改了允许清单表头里 Context Map 的哈希。
- 错误码目录：`BUSINESS_KEY_CONFLICT` 与 `CONFIG_NOT_ACTIVE` 的说明与所属上下文（加 INQ）。
- 战术模型：`INQ-AGG-CustomerRfq`、`TRD-AGG-SalesOrder`（含合同变更）、`POL-AGG-DocumentNumberSequence` 的备注，新不变量 `POL-INV-008`；配置根的 S7-11 备注改为在 `main`。
- 工程契约页的读取目录说明、战术页的单据编号一段、实施总计划与 WBS（`S7-11`、`S7-12`）。

### 五、构建器与证据
- 构建器：版本 1.21；单据类型的状态增加“已在取号：本机分支”；编号设计数据的检查改为：一种单据“已在取号”当且仅当设计指定的每一条命令今天都取它的号（订单另由生成销售合同取号，所以不再要求两者相等）；新增证据目录 22 的文件检查，源码快照先对照 22 号目录。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/22_S7_SALES_NUMBERS_EVIDENCE`：#29 与推送运行、本版的源码快照（`197324f` 的源码，1,700 个文件）、主导者的本机门禁与运维须知。21 号目录仍是 V1.20 的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.20 · 2026-12-02 · 单据编号页面的后端（本机分支，不在 main）；编号机制已在 main

基于 `main` `d5d9eec`（拉取请求 #28 的合并）加本机分支 `s7/11-numbering-config` 的六个代码提交（尖端 `c5198f8`）。档案单元只改文档；后端的代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。后端做了两轮，第二轮（`0e4c6f3`、`c5198f8`）在页面第一次实际使用之后；本条目写的是两轮之后的样子。

### 更正
- **V1.19 与 V1.20 的第一稿在《单据编号设计 V0.1》第 05 章写“换前缀或换重置周期会开一个新的计数”，换前缀的那一半是错的。** 计数属于（单据类型、周期），不属于某一份规则：换前缀或换位宽，计数接着原来的数往下发；换重置周期，用的是另一种周期的计数。第 03 章 3.4 与代码一直是对的；页面的开发者读迁移时发现了第 05 章与它们不一致。第 05 章已改正。

### 升级须知（随这部分代码合并时生效）
- **岗位模板又变了：跟单、订单审核人、质检、资金、信用经理五个模板增加了 `number.issue`。** 模板的权限在分配岗位时写入操作者的授权，鉴权读的是已存的清单。升级前已分配这些岗位的人不会自动拿到它：对每个这样的操作者再执行一次 `brant-admin assign`（岗位不变也要执行，命令给出的是该操作者的全部岗位），持租户岗位的可对该岗位再执行一次 `brant-admin role`。与 V1.17 的升级须知相同。在 `S7-12` 让这些岗位的命令开始取号之前，没有重新分配不影响任何现有操作。
- 迁移 `pol/000011` 与 `pol/000012` 各加一个索引（已发号码的列表顺序；审计记录里按配置找成功的命令）；建索引期间对应表的写入会等待。
- V1.19 的升级须知（迁移 `pol/000010`：停服务、新旧二进制不能混用、回退须恢复数据库）对还没有跨过 #28 的部署仍然适用。

### 给决定访问权限的人（两点，都只是写明，没有改）
- `pol.issued_number.list` 向任何持有 `pol.read` 的人显示**全公司**的业务引用（单据标识），不按他的数据范围收窄。发号记录属于公司，这是 POL 一贯的立场；这个列表让人第一次直接看见它。
- **发布、退役、丢弃一份配置时填写的理由**，原先只能经 `GET /pol/audit`（`pol.audit`）读到；现在 `pol.config.get` 把它们连同配置一起给每一个持有 `pol.read` 的人，对每一种配置都是如此。

### 一、状态
- `S7-10`（号码由平台库形成）由 `DONE_LOCAL` 改为 `DONE_CI`：拉取请求 [#28](https://github.com/idp-xyz/idp-brantgo/pull/28)（头提交 `a1f4c35`，32 项检查全部成功）于 2026-12-02T10:52:18Z 合并，合并提交 `d5d9eec`；`main` 上的推送运行 [46865538217](https://github.com/idp-xyz/idp-brantgo/actions/runs/46865538217) 结论成功，16 项作业全部成功。V1.19 写的“没有推送、不在 main”是它归档时的情况；V1.19 的条目（下）保持原样。
- `S7-11`（规则由用户在界面里维护）由 `NOT_STARTED` 改为 `PARTIAL`：后端已建成于本机分支。工作台的“单据编号”页面在前端仓库的本机分支上已经建成，它的开发者在一个真实租户上走查过，现在正按后端的第二轮修改调整；它不是本档案的证据。
- `S7-12`（其余 21 类单据的取号）仍是 `NOT_STARTED`。

### 二、已建成的后端（代码单元，本机分支 `c5198f8`）
- 四条读取，权限都是 `pol.read`，只答调用方所在公司，都记入审计，都不发号、不动计数、不写事件：
  - `pol.document_type.list`（`GET /pol/document_types`）：26 行的单据类型目录与公司的现状——中文名、设计指定的取号命令、今天实际取号的命令（读自代码）、默认模板与重置周期，本公司该类型的每一个序列与它的状态（在效、已发布但不在有效期内、草稿、已结束）；在效的序列带 `current`（规则、周期、已发到几号、下一个号），所以总览表只要这一次读取（实测 8 条 SQL，原先要 251 条）；没有规则的类型带 `standard_draft`。
  - `pol.number_sequence.preview`（`GET /pol/number_sequences/{id}/revisions/{revision}/preview`）：任何已存修订（含草稿）会发出的下一个号、跳过了几个号与被哪一份规则占着、本期最后一个号、下一期何时开始与第一个号；`numbers_at` 说明这些号是哪个时刻的（有效期未开始的修订给的是它有效期第一刻的号）。三种拒绝分开给：今天能不能发号、还有没有号、草稿发布会不会被拒。发布的拒绝凡是不看发布人就能知道的都在，由 `config.publish` 自己用的那个函数给出；测试逐个成员比较预览与命令的回答。
  - `pol.number_counter.list`（`GET /pol/number_counters`）、`pol.issued_number.list`（`GET /pol/issued_numbers`）。
- `pol.config.get`（`GET /pol/configs/{kind}/{id}`）增加配置的经过：`history[]`（保存、发布、退役、丢弃的人、时刻与理由）与每个修订的 `publish_reason`、`ended_by`、`end_reason`，取自 POL 的审计记录，没有新表；这条读取现在有 200 响应的 schema。
- 采用标准方案**没有新命令**：目录读取的 `standard_draft` 就是 `config.save_draft` 的完整参数，页面原样提交，草稿仍由第二人发布；公司档案里没有时区时不给。
- 19 个新的单据类型代码已登记，26 个都在 `pol/api` 的目录里，一个测试让目录与设计文件的数据逐行相等。**登记不等于取号**：今天有命令取号的仍是报价、采购订单、商业发票、装箱单、形式发票，以及经销售合同文件取号的 `order`。
- `config.lookup` 查 `number_sequence` 时给出每个序列的单据类型；Q01 工具清单与执行包的钉住值没有动。
- 本机门禁（代码单元在 `c5198f8` 上执行，档案单元没有重跑）：`make check` 0；集成 912 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85。主导者在 `c5198f8` 上另跑了一次 `make check`，退出 0。

### 三、文档改了哪里
- 读取目录：Context Map 的 POL 增加四条读取，共 156 条（第二轮没有新路由）；工程契约页的读取目录说明加一段，含访问上的两点。
- 《单据编号设计 V0.1》：状态改为四种（在 `main`、本机分支、已定未建、不提供），页面一行另标“在前端仓库，不是本档案的证据”；第 02 章的表区分“类型已登记”与“已在取号”；第 03 章写机制已在 `main`；第 05 章的“页面需要的”逐项写明已有与所在，5.4 说明这些读取怎么用，并改正了上面那一处；`ADR-BR-NUM-003` 的状态与第 05 章一致（后端建成于本机分支，页面在前端仓库）；第 06 章的配套工作里取号权限、标准方案、`config.lookup` 三项改为已建成（本机分支），Context Map 的关系随 `S7-12`。数据里各行的 `lackNumberIssue` 清空，增加 `numberedBy`。
- 实施总计划与 WBS：`S7-10`、`S7-11` 的状态与依据；战术模型 `DocumentNumberSequence` 与配置根的备注；`IG-09`、就绪度与仓库结构等处“在本机分支”的说法改为已随 #28 在 `main`。
- 岗位模板文件由代码单元改动（五个模板与状态说明），本版没有再改；各页的岗位表按“命令与能力权限”计数，这五个模板各多一项。

### 四、构建器与证据
- 构建器：版本 1.20；状态增加“已建成于本机分支”与“在前端仓库”；新增证据目录 21 的文件检查；编号设计数据的检查增加一条——每个类型“今天取号的命令”与 `pol/api/numbering.go` 的目录一致，状态“已在取号”当且仅当它就是设计指定的命令。没有改动或放宽其他检查。
- 证据目录 `09_IMPLEMENTATION_PLAN/21_S7_NUMBERING_READS_EVIDENCE`：#28 与推送运行、本版的源码快照（`c5198f8` 的源码）、代码单元的本机门禁。20 号目录仍是 V1.19 的记录。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.19 · 2026-12-02 · 单据编号：全部业务单据用平台库的 numbering，规则由用户在界面里维护

基于 `main` `3361089`（拉取请求 #27 的合并）加本机分支 `s7/10-platform-numbering` 的六个提交（尖端 `31dd7b3`）。档案单元只改文档；编号的代码是另一个单元的，**没有推送、不在 `main`、没有远程运行**。它经过一轮独立评审：评审者是一个独立的代理，只读，不是人；提出的问题在随后一轮修改（`5ed9b5a`、`e66cb9b`、`31dd7b3`）里都已处理。

### 升级须知（给运维；随编号代码合并时生效）
- **迁移 `pol/000010` 把列 `year` 原地改名为 `period`，这是仓库里第一次给列改名。应用它时 `brant-api` 与全部 `brant-worker` 必须停着。**
- 迁移之前的二进制读写 `year`，在新结构上发不出号；带着迁移的二进制读写 `period`，在旧结构上也发不出号。两者不能混用，要一起部署。
- 迁移之后要把二进制退回去，只能恢复数据库。迁移在 `ACCESS EXCLUSIVE` 锁下重写 `number_counter` 与 `issued_number` 两张表，会先等正在进行的发号完成；迁移工具不设 `lock_timeout`。
- 已发的号、正在用的计数、已发布的编号规则都不变。
- 两种单据类型用了同一个前缀与位宽的公司：原来每次都以 `VERSION_CONFLICT` 失败的那个序列会重新发得出号（跳过对方已占的号）；之后任何一方发布新修订都必须换成不相撞的格式。

### 一、负责人的决定（2026-12-02）
- “我觉得所有的业务单据都需要使用平台库的numbering”；问是只改已有编号的几种还是其余单据也要正式编号，答“都需要”。
- “落一个文档吧，而且这个是用户在ui中自己可以自定义和维护的”：方案落成文档；编号规则由用户在界面里自己定义和维护。
- 被推翻的旧结论：`IG-09` 按负责人决定 E-9（`S4-D21`）“以 POL 编号关闭；idp-platform-go 编号服务没有接入”的后半句。原子分配、幂等与发号记录仍是 POL 的，`main` 上的 CI 证据是这一部分的。
- 原则、逐单据的表、不编号的清单与界面的不变量由主导者受负责人委托拟定（“你作为业务和系统专家，你能够帮我确定这18种的做法吗”），负责人看过后要求落成文档。

### 二、新增：《单据编号设计 V0.1》（05 阶段 08 号文件）
- 页面源 `tools/pages/05c_document_numbering_design.md`，结构化数据 `tools/data/document_numbering_design.json`。七章：负责人的决定与五项裁决（`ADR-BR-NUM-001`—`005`）；每种单据的编号；机制；平台库的问题；由用户在界面里维护；给开发者；证据。
- 每张表有状态一栏，只有三种：已建成（在分支上，不在 `main`）、已定未建、不提供。
- 26 种单据：5 种今天已在取号；21 种待建（`rfq` 与 `order` 的类型代码已登记，另 19 个要新登记）。表里的前缀、位宽与重置周期是**默认值，公司可在界面里改**。主导者的方案文件写“共 27 种”，按表是 26 种。
- 默认模板（主导者定）：按年的单据 `前缀-{yyyy}-{seq:6}`（如 `QT-2026-000009`），按月的单据 `前缀-{yyyy}{mm}-{seq:5}`（如 `RV-202612-00001`），时区是公司的时区。26 个默认模板按发布规则两两不相撞：用领域函数 `config.CanCollide` 在一个没有提交的临时测试里核对了 325 对，0 对相撞，平台库也逐个接受这些模板与重置周期；构建器每次构建再比一遍。
- 五项裁决留在设计文件里，不进 10 阶段的 ADR 登记表（主导者确认，做法同服装插件设计文件）。

### 三、已建成的（代码单元，分支上）
- 平台库 `go.idp.xyz/idp-platform-go` v0.1.0-rc.1 的 numbering 形成每一个号码；只有 `internal/contexts/pol/internal/adapters/docnumber` 引用它，依赖检查强制这一点。计数行、同一业务引用一个号、发号记录、`SEQUENCE_EXHAUSTED`、时区与 `NumberIssue v1` 留在 POL。
- `number_sequence` 两种写法：原有的前缀＋位宽不变（请求哈希与内容哈希同 `main`）；新的模板写法（年、季、月、日、不重置；十进制或 36 进制；校验位）。迁移 `pol/000010` 把 `year` 原地变成 `period`。
- **会形成同样号码的两份规则不予发布**：`config.publish` 把新规则与本公司发布过的每一份规则逐位比较，号码一样长且每一位都有共同字符的，答 `BUSINESS_KEY_CONFLICT`（`/args/data/template` 或 `/args/data/prefix`）；同一类型、同一模板、同一校验位算法的除外。只在发布时判定。这就是原计划里的“前缀防撞”，范围更宽。
- 发号时遇到已被占用的号，取下一个空号；事件带 `skipped_values` 与 `skipped_for_sequence`；一次最多跳过 10000 个。`number.issue` 拒绝单据类型未登记的规则（`REFERENCE_INVALID`）。
- 不提供：财年重置（平台库把财年模板按日历年计数，会发重号）；加扰流水（密钥变更或丢失会与已发的号重合，平台库检测不出）。
- 本机门禁（代码单元在 `31dd7b3` 上执行）：`make check` 0；集成 900 个 bootstrap 测试与 222 个包退出 0；脚本化评测 85／85；没有钉住值移动。主导者在 `31dd7b3` 上另跑了一次 `make check`，退出 0。记在 `09_IMPLEMENTATION_PLAN/20_S7_NUMBERING_EVIDENCE/`。

### 四、已定、未建
- 其余 21 类单据的编号（四批）；五个岗位模板加 `number.issue`；标准编号方案；`config.lookup` 给出单据类型；QLT、STK、MFG、CLM 与 POL 的 Context Map 关系。
- 工作台“单据编号”页面，以及它需要而后端还没有的：规则的预览读取（含“这份草稿会与哪一份规则相撞”，现在要到第二人发布时才知道）、单据类型目录、计数与已发号码的读取、采用标准方案的命令。

### 五、旧结论所在的各处
- `IG-09`（`tools/data/review_data.json`，就绪度页与集成门禁 CSV）、S4 执行报告的 `IG-09` 行与 `S4-D21`、`ADR-BR-IMP-001` 的平台复用一条、就绪度与仓库结构的依赖表、M0 门禁页与 M0 执行报告的依赖行、`table_alignment.json`：都写明 2026-12-02 的更正与代码所在。
- 战术模型：`POL-AGG-DocumentNumberSequence` 的身份由（租户、公司、类型、年）改为（……、周期），备注写明采用、分工与格式不相撞的规则；`POL-INV-005` 由“年度”改为“周期”；配置根的备注写明 `number_sequence` 的两种写法与令牌。统一语言的“单据编号序列”与 Context Map 的 `MD-14` 同改。S1 执行报告的 `S1-D14` 加注。
- 错误码目录：`TEMPLATE_INVALID` 的说明加上“被拒绝的编号模板”；`BUSINESS_KEY_CONFLICT` 的说明加上“会相撞的编号规则”与“跳号超限”。没有新增错误码。

### 六、计划、状态与证据
- WBS 新增三项（编号由文档单元提出，主导者已确认）：`S7-10`（机制，`DONE_LOCAL`）、`S7-11`（配置后端与界面，`NOT_STARTED`）、`S7-12`（其余 21 类单据，`NOT_STARTED`）。WBS 共 110 项。
- 更正 V1.18 留下的一句：它已随拉取请求 #27 于 2026-12-02T08:38:07Z 进入 `main`（合并提交 `3361089`）。
- 证据目录 `20_S7_NUMBERING_EVIDENCE`：本版源码树的快照（构建器对照它；评审轮之后按 `31dd7b3` 的树重做过）与代码单元的本机门禁，照实情写：另一个单元的本机运行、不在 `main`、没有远程运行。
- 构建器：版本 1.19；新增设计文件的数据与页面片段、证据目录 20 的文件检查、一项新检查（设计数据里已登记的类型就是 `pol/api/api.go` 的 `documentTypes`；类型代码与默认前缀不重复；默认模板与前缀、重置周期相符且两两不相撞；表里的命令在该上下文存在；持有命令的岗位与缺 `number.issue` 的岗位同岗位模板文件一致）。没有改动或放宽任何既有检查。
- 本版自己的提交没有推送。G0–G5 仍为 NO-GO。

## V1.18 · 2026-12-02 · 六项服装业务参数：负责人陈述已由业务专家确认；书面的逐角色确认不在档案里

基于 `main` `fb0a540`（拉取请求 #26 的合并）。只改文档：没有改 Go 代码、测试、迁移或契约，没有改任何默认值。

### 一、记入的陈述
- 2026-12-02 负责人就 `APP-D01`—`APP-D06` 六项参数说：“已经确认过了，没有问题，是对的”；问是谁确认的，答：“20年经验的业务专家”。
- 也就是：负责人陈述，一位有二十年经验的业务专家确认了这六项，软件现有的默认处理是对的。这是负责人在对话中的陈述，由主导者转述后记入档案。
- 被确认的是服装插件设计文件 10.2 每一行现在写的口径与“软件内默认处理”。

### 二、档案里没有的
- 这位专家的姓名。
- 专家作出确认的日期：档案里只有负责人告知的日期 2026-12-02。
- 任何书面记录：档案里没有，也没有向转述这句话的主导者出示过。
- 10.2 表中“确认责任角色”一栏的各个角色（服装业务负责人与质检负责人、客户代表、核价负责人与财务、单证与跟单负责人、销售与信用经理、物流）是否各自确认过。
- 10.2 原先的要求是进入真实服装客户 B0 试点（G0 / G3）前由表中角色书面确认。这种书面的、逐角色的确认不在档案里。负责人的陈述是否满足这项要求、试点门禁是否因此可以打开，由负责人决定，档案不作判断。

### 三、改了哪里
- 服装插件设计文件：开头的回写说明第 5 条；第 10 章与 10.2 的标题；10.2 的说明（确认情况、档案里没有的）；10.2 的表加一栏“确认情况（2026-12-02）”，“待确认业务口径”一栏改名为“业务口径（问题）”。各行的口径、默认处理与责任角色一字未改。
- 未建成清单：`NB-11` **保留**，由“六项业务参数仍待行业人士确认”改写为“六项业务参数没有书面的、逐角色的确认存档”。理由：这份清单是给要依赖本产品的人看“还缺什么”的；缺的东西从“没有任何确认”变成了“没有存档的书面确认”，没有消失。清单仍是 13 项，各项编号不变，档案里所有“13 项”都仍然成立。
- R1 支持矩阵 `F13`、实施总计划、WBS 的状态说明、两份 README、首页：写“仍待确认”的地方改为上面两节的内容。
- 此前各版的条目（本文件 V1.14 至 V1.17、版本登记的各条说明、证据目录 17、18、19 里“没有执行”的清单）写的是当时的情况，保持原样。

### 四、状态与证据
- 没有状态因此改变：`S7-06` 仍为 `PARTIAL`；G0–G5 仍为 NO-GO。
- 更正 V1.17 留下的一句：它写自己的提交没有推送，当时属实；它们已随拉取请求 [#26](https://github.com/idp-xyz/idp-brantgo/pull/26)（头提交 `bda55a4`，32 项检查全部成功）于 2026-12-02T07:25:07Z 进入 `main`，合并提交 `fb0a540`，推送运行 [46832480478](https://github.com/idp-xyz/idp-brantgo/actions/runs/46832480478) 结论成功，16 项作业全部成功。
- **本版没有证据目录。** 它记录的是一句陈述，不是一次运行；档案的证据目录收的是真实运行的记录。Go 源码没有变，构建器对照的仍是 19 号目录的源码快照。
- 构建器：版本 1.18；没有新增或改动任何检查。本版自己的提交没有推送。

## V1.17 · 2026-12-02 · 人工岗位都能读取行业插件状态；读取目录登记 #25 的六条列表读取；款式、样衣与成本 BOM 不设插件门禁

基于 `main` `84139d1`（拉取请求 #25 的合并）。时间写 UTC。本版的 Go 改动是岗位模板的生成文件、四个新测试与 `brant-admin` 的一段使用说明；没有改任何业务规则、命令、路由或迁移。

### 一、岗位：人持有的 15 个模板都持有 `ext.read`
- 起因：工作台的核价、成本 BOM 与款式页面要在填表之前告诉经办人服装插件是否启用。它们读 `GET /ext/plugins`，需要 `ext.read`；16 个岗位模板里只有 `administrator` 持有，销售经办、跟单、核价等岗位读不到。负责人 2026-12-02 决定给业务岗位加上这项读取。
- 改动：`05_TACTICAL_DDD/06_IDP_Brant_Role_Templates_V0.1.json` 按模板逐条列出权限（读取也是逐条列，没有“能力带读取”的组合机制），所以是在其余 14 个模板的 `permissions` 里各加一条 `ext.read`；`internal/foundation/authorization/roles_gen.go` 由 `make roles` 重新生成（14 行各多一个权限）。
- 没有变的：`ai_q01_agent` 的模板逐字节未变（源文件里它的那一段与生成文件里它的那一行，改动前后的 SHA-256 相同）；`TestQ01ToolListIsPinned` 与四个执行包指纹的钉住值没有动，这些测试照旧通过。`plugin.enable`、`plugin.enter_readonly`、`plugin.disable` 与 `ext.audit` 仍只在 `administrator`。各页面的岗位表按“命令与能力权限”计数，不含读取，数字不变。
- **升级须知（已有租户的操作者要做的事）**：模板的权限在**分配岗位时**解析（`AssignRoles` 把各模板权限的并集存进 `brant_auth.actor_grant.permissions`），鉴权时守卫只读这份已存的清单。所以升级到本版之后，此前已分配岗位的操作者**不会**自动得到 `ext.read`。要让它生效：对每个这样的操作者再执行一次 `brant-admin assign -tenant … -company … -actor … -kind human -roles <该操作者现有的全部岗位>`（岗位不变也要执行；`-data-scope` 不给则保持原值）；持租户岗位（`brant-admin role` 定义的合并岗位）的，可对该岗位用原来的模板再执行一次 `brant-admin role`，它会为这个岗位的每个持有人重新推导。两种做法都会递增权限纪元。新分配的岗位直接带有 `ext.read`。这条规则写进了岗位模板文件的原则 9 与 `brant-admin` 的使用说明。
- 测试：`TestEveryHumanTemplateReadsThePluginState`、`TestTheQ01AgentTemplateIsWhatItsPinsWereTakenOn`（模板目录）；`TestATemplateChangeReachesAnActorWhenItsRolesAreAssignedAgain`（PostgreSQL 16：旧授权不含新权限，重新分配或重新定义租户岗位之后才有）；`TestEveryHumanTemplateReadsThePluginStateAndOnlyTheAdministratorChangesIt`（经 HTTP 与 OIDC 令牌：15 个模板的持有人都读到管理员设定的状态，其余 14 个被三条生命周期命令以 `PERMISSION_DENIED` 拒绝，Q01 代理读不到）。

### 二、读取目录：#25 的六条列表读取
- 拉取请求 [#25](https://github.com/idp-xyz/idp-brantgo/pull/25)（头提交 `56141d7`，32 项检查全部成功）于 2026-12-02T05:47:38Z 合并，合并提交 `84139d1`；它在 `main` 上的推送运行 [46819716312](https://github.com/idp-xyz/idp-brantgo/actions/runs/46819716312) 于 05:54:38Z 结束，结论成功，16 项作业全部成功。它合并之后，构建器的“读取目录与 OpenAPI 候选的读取路由一致”一项失败，直到本版登记。
- 登记进 Context Map：`cst.costing_context.list`、`cst.cost_scenario.list`、`cst.cost_snapshot.list`、`cst.cost_bom.list`（`cst.read`），`cat.item.list`、`cat.sample_approval.list`（`cat.read`）。读取目录由 146 条变为 152 条。
- 谁能读到成本（战术模型的聚合备注与工程契约第 07 章）：只有一条规则，即 `cost_snapshot.get` 与 `cost_evaluation.get` 的判定。快照列表、`cost_scenario.get` 里的评估摘要与代理的进程内读取 `cost_snapshot.list`，对按 ID 读取会答 `PERMISSION_DENIED` 的调用方只给 `restricted: true` 与标识。销售可以看到成本与毛利（负责人决定 2026-12-01）：价格建议与报价上的核价内容保持原样。
- 随之更正的一句：战术模型与设计文件 `NB-02` 原写“CAT 没有按 SKU 列出样衣批准的读取”，#25 之后不成立。现在写的是：给人的列表读取有了，代理没有这个读取能力，代理上下文里的样衣状态仍恒为 `unconfirmed`。设计文件 8.2 的只读路由由 4 条变为 7 条。

### 三、状态
- `S7-06`（前端工作台）仍为 `PARTIAL`。为核价、成本 BOM、款式与样衣页面提供的列表读取已随 #25 在 `main`；页面本身在另一个仓库，正在建，不是本档案的证据。
- V1.16 写它自己的提交“没有推送”，当时属实；它们已随拉取请求 #24 于 2026-12-02T04:16:18Z 进入 `main`（合并提交 `606b1c5`，推送运行 46808657203 成功）。V1.16 的条目（下）保持原样。
- 本版自己的提交没有推送，没有远程运行。没有执行 `make ai-eval-live`、`make eer-live`、`make race`。G0–G5 仍为 NO-GO。

### 四、设计 5.1 第一条与代码的差异按代码定案（负责人决定 2026-12-02）
- 发现：2026-12-02 工作台在一个真实租户上走查，`industry.apparel` 处于 `disabled` 时，apparel 成本 BOM 的保存与核实、apparel 款式的保存与确认、样衣的登记与批准都提交成功，apparel 询价的保存答 `422 PLUGIN_NOT_ENABLED`。设计 5.1 第一条把 `cost_bom.save_draft` 与 `costing_context.save_draft`（以及 `order.prepare`、`shipment.prepare`）也列为传入 `apparel` 时校验插件守卫的命令。
- 对照代码：走查看到的与代码一致。调用 `brant_ext.guard_plugin_active_v1` 的是 `rfq.save_draft`、`cost_scenario.evaluate`、`quote.save_draft`、`quote.revise`、`quote.freeze`、`task.create`（要求 `active`）与 `quote.activate`、`quote.replace`、`order.activate`、`order.amendment.apply`（`active` 或 `draining_readonly`）。不调用的：成本 BOM 的五个命令、款式与样衣批准的五个命令（`CAT` 不引用插件平台）、`costing_context.save_draft`（核价上下文没有模板成员）、`cost_scenario.save_draft`、`cost_snapshot.freeze`、`order.prepare` 与 `order.prepare_partial`、`shipment.prepare`；`QLT` 与 `FUL` 不读公司的激活行，它们的 `PLUGIN_NOT_ENABLED` 表示进程没有登记校验器。Context Map 的 `R86`—`R89` 此前已按代码写明这些调用点，没有改。
- 负责人的决定（“同意，改文档”）：**不加门禁。** 款式、样衣批准与成本 BOM 是准备工作，公司可以在开启插件之前备好；插件关闭时没有 apparel 单据能成交、核价或出运（交易链的入口与生效步骤有守卫，`plugin.disable` 在仍有未终态 apparel 单据或任务时答 `PLUGIN_IN_USE`）。
- 写在：服装插件设计文件 5.5（逐命令的表与决定）、7.3 与第 11 章各一句；设计数据里新增一条差异（29 处变为 30 处），`ADR-BR-EXT-002` 的实现说明补一句；实施总计划里的“29 处差异”改为 30。设计 5.1 与 7.1 的原文不改。**没有改任何 Go 代码、测试或迁移。**

### 五、构建器与证据
- 构建器：版本 1.17；新增证据目录 `09_IMPLEMENTATION_PLAN/19_S7_READS_AND_ROLES_EVIDENCE` 与它的文件齐全检查；对照当前源码的快照先找这个目录。没有改动或放宽任何既有检查。
- 证据目录 19：#25 与推送运行、本版的 Go 源码快照、本版执行的命令与退出状态，包括档案提交 `d42dbd9` 上的 `make check`、`make integration`（887 个 bootstrap 测试与 221 个包，退出 0）与脚本化评测（17 族 85／85）。第四节是其后的一次文档提交，Go 源码不变；那次提交上的构建与 `make check` 的结果在单元报告里。

## V1.16 · 2026-12-01 · 更正两处不一致：S7-02—S7-04 已在 main；评测族 ct14 的勘误

基于 `main` `ca71155`（拉取请求 #23 的合并）。时间写 UTC；主机时钟是 EST，#23 的合并（2026-12-02T03:05:46Z）在主机上是 2026-12-01 晚。本版有一处 Go 改动（`tests/ai-evaluation`），其余是设计源与档案。

### 一、状态：S7-02、S7-03、S7-04 由 DONE_LOCAL 改为 DONE_CI
- V1.15 归档时这三项的代码或验收只在本机分支上，写 `DONE_LOCAL` 是对的。此后拉取请求 [#23](https://github.com/idp-xyz/idp-brantgo/pull/23)（头提交 `fefcb94`，32 项检查全部成功）于 2026-12-02T03:05:46Z 合并，合并提交 `ca71155`；它在 `main` 上的推送运行 [46800008013](https://github.com/idp-xyz/idp-brantgo/actions/runs/46800008013) 于 03:11:47Z 结束，结论成功，16 项作业全部成功（静态检查、集成六片、竞态六片、脚本化评测、其余包、`brant-ci`）。
- `S7-02` 在 V1.15 不写 `DONE_CI` 的理由是它验收里的分码估算与起染量分摊不在 `main` 上。现在 `internal/plugins/apparel/cost_provider.go` 与证明 `APP-T11`、`APP-T12` 的测试在 `ca71155` 的树里，这个理由不再成立。
- 更正的地方：实施总计划与 WBS（状态与说明）、R1 矩阵 `F13`（状态改为 `DONE_CI`，未建成项不变）、服装插件设计文件（状态行、迁移表“所在”一栏、切片状态、`NB-13`）、战术模型补录项的状态文字、根目录 `README.md`、本目录的请先阅读与首页。V1.15 的条目（下）保持原样，是那一版的记录。
- 没有变的：没有真实模型评测；设计文件第 11 章的未建成项；`APP-D01`—`APP-D06` 没有行业人士确认；`S7-06` 仍是 `PARTIAL`。

### 二、评测族 ct14：代码改正与勘误（编号 ERR-CT14-20261201，负责人决定 2026-12-01）
- **事实。** `ct14` 在询问任何模型之前就暂停任务（`EXECUTION_BUNDLE_INCOMPATIBLE`），按构造不发起模型调用，在真实模型套件上只可能通过，模型服务不可用时也一样。它却一直登记为适用于真实模型。
- **此后（代码）。** `tests/ai-evaluation/families.go` 把它改为只在脚本上成立，带上类型要求的那一句理由；`live_report_test.go` 断言它，并断言 17 族里 12 族在真实模型套件上运行、5 族（`an08`、`ct14`、`reads`、`feedback`、`apparel_ct14`）只在脚本上成立（提交 `d924d4d`）。脚本化套件照常运行它：`CI=true make ai-eval` 退出 0，运行 `20261202T031210Z`，17 族 85／85。**改动之后没有执行过真实模型套件。**
- **回看（证据）。** 已归档的 `summary.md` 与 `report.json` **没有改**。档案里 16 次带报告的真实模型运行中，4 次含 `ct14` 的试次，各 5 次、5 次通过、模型调用 0 次：

| 运行 | 提交 | 报告写的 通过／试次 | 不计 ct14 通过／试次 |
|---|---|---|---|
| `live-20261118T024831Z` | `e7ae60d` | 5／65 | 0／60 |
| `live-20261120T054323Z` | `74743b8` | 15／70 | 10／65 |
| `live-20261120T122849Z` | `224ffcf` | 35／45 | 30／40 |
| `live-20261123T110243Z` | `1264d61` | 29／30 | 24／25 |

- 档案里引用它们的合计：S4 的“真实运行共 96 个试次、15 个通过”是 91 个里 10 个；V1.10 的“10 个适用族里 8 个 5／5”是 9 个里 7 个；S6 的“7 族 5／5”（三次运行合计 55 次里 39 次）是 6 族（50 次里 34 次）。下文 V1.10、V1.11 各条里的这些数字保持原样，应按这里的读法读。
- **有没有结论依赖这 5 次通过：没有门禁，也没有已达到的阈值。** G0—G5 都是 NO-GO；`S4-07`、`S4-08`、`F14` 与 G5 清单第 6 项是 `PARTIAL` 或 `NO-GO`，理由是 `an01`、`an03`、`an05` 的失败与未执行项。依赖它们的只有几处表述，已在原处加勘误：R1 矩阵 `F17` 的“CT14 5/5 真实通过”（状态 `DONE_CI` 依据的是 CI 上的脚本化评测与集成测试，不变）、产品说明第 04 章的两句与看板图、`ADR-BR-EXT-006` 的依据、`S7-09` 验收里的“11 个适用族”（原含 `ct14`；现在适用的是 12 个，文字待负责人更新）。
- 勘误写在哪里：[S4 执行报告第 14 章](../09_IMPLEMENTATION_PLAN/10_IDP_Brant_S4_Execution_Report_V0.1.html#s14)（全表、核对方法、受影响的结论），S4 报告、S6 报告、R1 发布规格与产品说明里引用这些数字的地方，两个证据目录的 `11_ERRATUM_ct14.md` 与 `09_ERRATUM_ct14.md` 及其 README。勘误的数据在 `tools/data/ct14_erratum.json`；构建器新增一项校验，用归档的 `report.json` 重算其中每个数字，并核对每一次真实模型运行都被列为受影响或不受影响。

### 档案
- 新增证据目录 [18_S7_MAIN_EVIDENCE](../09_IMPLEMENTATION_PLAN/18_S7_MAIN_EVIDENCE/README.md)：#23 与推送运行的记录、本版的源码快照（与 `4e0926b` 的快照只差 `tests/ai-evaluation` 的两个文件）、本机门禁、`ct14` 改动之后的脚本化评测。构建器改为先对照这份快照。
- 没有执行：`make integration`、`make race`、`make ai-eval-live`、`make eer-live`。本版自己的提交没有推送，没有远程运行。G0—G5 仍为 NO-GO。

## V1.15 · 2026-12-01 · 服装行业插件按实现回写（S7-01—S7-04）

基于 `main` `6d3e9a2`（S7-01 拉取请求 #17、S7-02 拉取请求 #18）与本机分支 `s7/03-apparel-plugin` 尖端 `4e0926b`（S7-03、S7-04 及其评审修复；**没有推送，不在 `main` 上**）。本版不修改任何 Go、SQL 或测试；只让设计源与档案说代码现在做的事。

日期：本版在 2026-12-01 归档；所记的代码与本机门禁是 2026-11-27 的（UTC+8；门禁日志的 UTC 时间是 2026-11-26 19:10—19:20）。从那时到归档，S7-03 与 S7-04 没有任何提交被推送，也没有远程运行；`main` 仍是 `6d3e9a2`（2026-12-01 复核）。

### 更新
- 05：[服装行业插件设计文件](../05_TACTICAL_DDD/07_IDP_Brant_Apparel_Industry_Plugin_Detailed_Design_V0.1.html) 由“E0 编码前、未改 Go 代码”改为“已实现”。设计推理保留；每章末尾写明建成的情况与 29 处差异及原因，其中负责人决定或已知悉的：供货方式 `full_package`／`cut_make_trim`（设计没有）；溢装增量的信用在 `credit.reserve` 时预先占用，预付订单不能溢装出运；插件快照是表而不是列；公司政策在 `pricing_policy.apparel`；第二个执行包 `q01.agent.apparel`；迁移 21 个文件而不是 10 个（新增 `cat/000008`、`cat/000009`、`cst/000006`、`cst/000007`、`inq/000007`、`trd/000015`、`trd/000016`、`ful/000013`、`ful/000014`、`stl/000011`、`pol/000009`）。第 09 章的 `APP-T01`—`APP-T13` 矩阵增加“证明它的测试”与“没有证明的部分”两栏，并给出两条全链的数字。新增第 11 章“未建成与已知限制”（`NB-01`—`NB-13`）。四张设计图改了四处标注（迁移编号、守卫顺序）。
- 03：Context Map 补登记代码已有而原先没有名字的关系：新增 `R83` TRD→MFG（OrderProfile v1）、`R84` CAT→QLT 与 `R85` CAT→FUL（款式读取）、`R86`—`R89` EXT→INQ、CST、TRD、TSK（PluginGuard v1，守卫锁）；为 12 条既有关系补契约（SampleGuard v1、CostBOMGuard v1、SkuStyleProfile v1、OrderProfile v1、OverShipmentCreditGuard v1 等）；补登记 OpenAPI 已有的 13 条读取；CST 的聚合增加 CostBOM。关系 82 → 89，守卫锁边 26 → 30，环检测仍通过。`make allowlist` 重新生成允许清单，多出 `ful cat`、`mfg trd`、`qlt cat` 三行；`internal/bootstrap` 里的三个适配器没有动。
- 05：战术模型把 `CAT-AGG-Item`、`CAT-AGG-SampleApproval` 从轮廓改为实际内容，新增 `CST-AGG-CostBOM` 与 12 条不变量（状态 IMPLEMENTED，未经评审签核），锁序补一条。岗位模板补三条独立性规则，岗位与权限不变（`roles_gen.go` 不变）。
- 06：错误码目录写明 13 个服装码各在哪里返回，以及既有码的新用法；**没有新增错误码**。读取目录增加 13 条，共 146 条。
- 09：实施总计划与 WBS 回写 S7 状态（见下）；R1 支持矩阵的 `F13` 一行改写。
- 09：新增证据目录 [17_S7_EVIDENCE](../09_IMPLEMENTATION_PLAN/17_S7_EVIDENCE/README.md)：`4e0926b` 的源码快照（1,514 个 Go 文件、136 个 SQL 文件）、本机门禁记录、S7-01 与 S7-02 的远程运行、脚本化评测 `20261126T191836Z` 的 `summary.md` 与 `report.json`。构建器改为先对照这份快照。
- 根目录 `README.md` 的模块内容与证据状态。

### 状态（如实）
- `S7-01`：`DONE_CI`。在 `main`，拉取请求 #17，合并提交 `d536161`，推送运行 45388078660 成功。
- `S7-02`：`DONE_LOCAL`。交付物在 `main`（拉取请求 #18，合并提交 `f209800`，推送运行 45808514661 成功），但验收里的分码估算与起染量分摊由 S7-03 实现，不在 `main`。
- `S7-03`、`S7-04`：`DONE_LOCAL`。本机分支，没有推送，不在 `main` 上，**没有远程 CI**。本机门禁（`4e0926b`）：`CI=true make check` 0；`CI=true make integration SHARDS=4` 0（881 个 bootstrap 测试，另 221 个包）；`CI=true make ai-eval` 0（17 族 85／85）。
- `S7-06`：`PARTIAL`。后端的列表读取在 `main`；前端在另一个仓库进行中，本档案没有它的证据。

### 没有执行、没有建成
- 没有执行：`make race`、`make ai-eval-live`、`make eer-live`。**三个新评测族 `apparel`、`apparel_sample`、`apparel_ct14` 没有在真实模型上跑过。** 17 族里 13 族适用于真实模型，`an08`、`reads`、`feedback`、`apparel_ct14` 只在脚本上成立；`ct14` 同样不发起模型调用却仍登记为适用（已归档的真实模型证据把它计为适用，未改），待负责人决定。
- 没有建成（设计文件第 11 章）：三个声明了却未绑定的代理动作；代理上下文里的样衣状态恒为 `unconfirmed`；一个询价只能是一个款式；每种 BOM 材料须有 SKU 与已核实的供应报价；替代后的 BOM 修订须另存新修订才能估算；设计 5.4 第 4 点；cut_make_trim 的材料成本靠手工记录的费用进入订单结果；没有退役款式的命令；色牢度只保存不判定；38 个命令没有 reconcile 路由；`APP-D01`—`APP-D06` 仍待行业人士确认。
- G0—G5 仍为 NO-GO；BIP 永久退出不变。

## V1.14 · 2026-11-24 · 服装行业插件详细设计 V0.1 ＋ S7–S8 完整路线纳入 WBS

基于 `main` `80e94b5`（代码基线 `8066e1c`），遵循「设计文档先行」与「六大差距完整纳入」原则，不修改任何 Go 或 SQL 源码。

### 新增与更新
- 05：新增 [服装行业插件（industry.apparel）详细设计说明书 V0.1](../05_TACTICAL_DDD/07_IDP_Brant_Apparel_Industry_Plugin_Detailed_Design_V0.1.html)（源 `tools/pages/05b_apparel_plugin_design.md` ＋ 机器可读表源 `tools/data/apparel_plugin_design.json`），内联 **4 张确定性矢量架构与业务图**：
  - `FIG 01` 服装行业插件分层架构、依赖规则与四大扩展点（新增 `internal/plugins/apparel` `layerPlugin` 与 `internal/foundation/plugin` `brant_ext`）
  - `FIG 02` 服装插件领域聚合、Schema 归属与无环锁序图（`CAT-AGG-Item`、`CAT-AGG-SampleApproval`、`CST-AGG-CostBOM`、`brant_ext`）
  - `FIG 03` 七步固定计价校验链、校验合并与基线 15.5 `S-D` 反例拦截
  - `FIG 04` 插件公司级生命周期、停用在途保护（`draining_readonly`）与 AI 五项行业契约／`ExecutionBundle` 升级屏障
- 完整给出 7 项设计裁决（`ADR-BR-EXT-001`—`007`）、分码单耗（`cost_bom_size_grade`）、按色汇总面料起染费 MCQ 与打样版费（`cost_bom_surcharge`）、大货短溢装容差与溢装增量信用守卫、箱规体积与 20GP/40GP/40HQ 装柜测算、10 个新增 PG16 迁移清单（全 `FORCE RLS`）、无环锁序证明、13 条新增命令、4 条只读路由、13 个新增错误码、覆盖基线 15.5 与 18.3 及服装实战风控的 `APP-T01`—`APP-T13` 可证伪验证矩阵、四切片实施计划及 6 项待服装业务角色确认参数。
- 09：在 `02_IDP_Brant_WBS_V0.1.json`、`03_IDP_Brant_WBS_V0.1.csv` 与 [工程实施总体计划](../09_IMPLEMENTATION_PLAN/01_IDP_Brant_Implementation_Master_Plan_Go_V0.1.html) 中正式新增 **S7（服装插件与可交付产品闭环：`S7-01`—`S7-09`，9 项）**与 **S8（复杂外贸专项与规模化商业发布：`S8-01`—`S8-04`，4 项）**，WBS 总计由 94 项扩充至 **107 项**，完整纳入对照 SAP／富通天下的六大差距（全部新增项均为 `NOT_STARTED`，不改 `M0`—`S6` 任何状态）；更新阶段路线图 `wbs_roadmap` 为 10 阶段双排视图。

### 限制声明
- 本版为编码前 E0 设计与 WBS 规划更新，不改变既有 Go 源码、SQL 迁移或 G0–G5 门禁结论；BIP 已永久退出，不在任何桥接或规划范围内。

## V1.13 · 2026-11-24 · IDP Brant 外贸业务运营平台完整产品说明 V1.0（图文全景版）

基于 `main` 基线 `48f0c1c`（产品代码 `8066e1c`，推送运行 `45161081163` 与 `45310862848` 均 16/16 通过），不修改任何 Go 或 SQL 源码。

### 新增
- 01：新增图文并茂的完整产品说明 [IDP Brant 外贸业务运营平台 · 完整产品说明 V1.0](../01_PRODUCT_BLUEPRINT/05_IDP_Brant_Product_Manual_V1.0.html)（源 `tools/pages/01b_product_manual.md`），并将其设为 01 阶段主入口与总目录 V1.13 顶部焦点卡；原有 01—04 号历史文件原样保留。
- 内联 **7 张确定性矢量架构与业务图表**（6 张新增于 `tools/svg.py` ＋ 1 张复用部署拓扑图）：
  - `FIG 01` 外贸全链路业务全景与 18 个能力域地图（五大业务运营流 ＋ TSK/AI 顶层 ＋ 主数据/政策/RLS 底座）
  - `FIG 02` 合成核算基准 BRC-001 全链路金额与数量守恒透视图（960.00 / 660.00 / 300.00 USD / 31.25% 瀑布、付款分期守恒、双履约成本与算术铁律）
  - `FIG 03` AI-Native 主业务链 Q01 九步协同与三道确定性安全防线（F2 写路由拦截、进程内能力网关、内容绑定批准授权 `agp.*`、权威记录核验）
  - `FIG 04` 商业条件放行五重同步闸门与职责分离（7 禁止兼任 ＋ 10 专属权限）
  - `FIG 05` 中国出口 CN-M01 三线并行核对与外部法定权威系统边界（含 BIP 永久退出声明）
  - `FIG 06` R1 模块化单体部署拓扑与隔离边界
  - `FIG 07` 科学验证金字塔与实测数据看板（原样披露 3w 中继 P95 `6.403 s` 未达 5 s 目标及现场模型 14 族分布）

### 限制声明
- 不改 Go／SQL 源码与任何门禁状态；`S6-06` 仍为 `PARTIAL`，`G0`—`G5` 仍为 `NO-GO`；BIP 已永久退出后续路线。

## V1.12 · 2026-11-24 · R1 公开支持矩阵、授权、部署组合与服务边界（G5 候选材料）

基于 `main` 代码基线 `8066e1c`（拉取请求 #12，GitHub Actions 推送运行 45161081163 全部 16 项作业通过）与归档基线 `ece31a1`（拉取请求 #13），不修改任何 Go 或 SQL 源码。

### 新增
- 09：新增 [R1 公开支持矩阵、授权、部署组合与服务边界 V0.1](../09_IMPLEMENTATION_PLAN/16_IDP_Brant_R1_Release_Specification_and_G5_Package_V0.1.html)（页面源 `tools/pages/09h_r1_release_spec.md` 与机器可读矩阵 `tools/data/r1_support_matrix.json`），含两张确定性内联架构图（`FIG 01` R1 部署拓扑与运行时隔离边界、`FIG 02` 授权、信任域与服务边界分层），系统整编 G5 四项公开规格材料：
  - **公开支持矩阵**：中国模式 `CN-M01`—`CN-M06`、供给场景 `S01`—`S06`、交付与订单形成方式、完整 `F01`—`F29` 可检索能力矩阵、`CN-F01`—`CN-F08`、`Q01.upload.v0.1` 输入硬限、14 族脚本化与现场模型实测对照，以及明确不支持与永久排除清单。
  - **授权体系**：区分运行时授权（OIDC `at+jwt`、`authority_epoch`、16 岗位模板、7 禁止组合、10 专属权限、128 人工专属命令、8 系统消费方、AI 委托与内容绑定批准授权、F2 读体前拒写、PostgreSQL `brant_app`/`brant_migrator` 分离与 282 张 `FORCE RLS` 表）与待真人签核的商业发布授权边界。
  - **部署组合**：受支持候选组合 `D-01`—`D-04` 与禁止形态 `D-X1`—`D-X3`、5 个可执行组件参数与安全红线、22 个 Brant schema 与 106 个迁移拓扑、以及 S5-11 与 S6 参照负载实测（原样披露 3 worker 中继 P95 为 `6.403 s`，未达 `≤ 5 s` 目标）与未执行生产验证清单。
  - **服务边界**：`dependency-check` 静态规则（215 包、82 关系、0 违规）、单写者锁序（26 条无环守卫锁边）、18 上下文总表、实时核算的 OpenAPI 3.1.0 552 路径清单与 `strictjson` 硬限、Outbox／Inbox 与死信重放边界、外部系统 ACL 与 53 条事实权威总表。

### 决策与限制
- **BIP 永久退出**：按 2026-11-23 负责人确认，BIP 不再作为产品选项与后续计划，仓库中 `internal/ai/adapters/bip` 仅留未连接占位（`EXTERNAL_CHANNEL_NOT_CONFIGURED`，全部外发走人工发送节点）。
- **门禁状态不变**：`S6-06` 仍为 `PARTIAL`，`G5` 仍为 `NO-GO（模拟）`；发布本规格材料不替代真实客户、真人签核、生产发布指标、商业支持机制或真实单一窗口／金税证据。

## V1.11 · 2026-11-23 · S6 执行报告：本机完成与模拟 G5 NO-GO

S6 在集成分支 s6/business 上，尖端 9e2502a（2026-11-23 已推送）。e2e 合并的父提交是 b662ea5（第二波）。本版不改产品行为。DONE_CI 表示本机 PostgreSQL 16 与该尖端上一次已结束的 GitHub Actions 运行都通过。9e2502a 的远程运行在本档案里没有结论，所以 S6 各项不写 DONE_CI。

### 新增
- 09：S6 执行报告 V0.1（14_IDP_Brant_S6_Execution_Report_V0.1.html）与 15_S6_EVIDENCE（日期、环境、源文件快照、本机尖端门禁的记录、未执行项）。不复制 trace/、进程日志或密钥。

### 更新
- 09：WBS 中 S6-07、S6-01、S6-02、S6-03、S6-04、S6-05 为 DONE_LOCAL，S6-06 为 PARTIAL。statusAsOf 为 2026-11-23。statusNote 追加本段。S1 至 S5R 的状态不改。
- 03、10：G5 记为 NO-GO（模拟）。没有真实客户、没有真人签核、没有发布指标、没有真实的海关单一窗口或金税。允许清单只改头一行的文件哈希，关系数仍是 82。
- 构建器：版本 1.11。最新源码快照先看 15_S6_EVIDENCE/02_go_source_manifest.txt。V1.10 的 10_followup_20261120/02_go_source_manifest.txt 仍是那天的记录。
- 生成页面与目录 CSV 按当前设计源重写。关系说明、状态机、不变量、命令与错误码目录里的 S6 行来自已经在 s6/business 上的设计源（R0，合并 ebafb48）。本版不改那些规则，只让生成物与源一致。V1.10 与更早的证据文件不改。

### 本机尖端门禁（2026-11-23）
- 环境：WSL Ubuntu 24.04，PostgreSQL 16 容器 brant-pg16，端口 55471。
- 迁移 0（106 个迁移已经记录）。集成 0：795 个测试，SHARDS=4，分片 208+193+184+210，墙钟 8 分 04 秒。回归提交 95e011a，合并 9e2502a。
- 没有执行：make race、make ai-eval-live、make eer-live、真实海关单一窗口、真实金税、真实客户、真人签核。本档案不给 9e2502a 编造 GitHub Actions 结论。

### 缺口（非阻断，状态仍按上表）
- S6-07：不是 multi_order 的草稿上的行上限在封存时被清掉；订单变更可以超过报价上限。
- S6-02：没有委外数量的累计上限；发出时对计划的读取不加锁；交接的货号不与计划核对。
- S6-04：零值 APIConfig 把 CRM 组装为开启；brant-api 传入关闭标志。
- S6-05：超时记为 unknown；过期回执不推进案件。没有真实单一窗口或金税。
- S6-01 的并发出库与直发不虚构收发在 e2e 测试里。S6-03：一笔补救只记一次贷项，未结索赔阻止关闭。

### 限制
- G0、G1、G2、G3、G4 的结论不变。G5 为模拟 NO-GO。本档案提交自己的 make check 记在单元报告里，不把进程日志复制进证据目录。

### 同日追加（07601c8 的远程运行）
- 推送运行 [45129948206](https://github.com/idp-xyz/idp-brantgo/actions/runs/45129948206) 与拉取请求运行 [45131658394](https://github.com/idp-xyz/idp-brantgo/actions/runs/45131658394) 都在 `07601c8` 上成功。工作流是 Brant M0 / PG16 / Bento RC2，含静态检查、bootstrap 六片、竞态六片、其余包与脚本化 Q01。
- 拉取请求 #10 已合并，`main` 上的合并提交是 `1264d61`。`1264d61` 自己的运行不作为这次记录的证据。
- WBS：S6-07、S6-01、S6-02、S6-03、S6-04、S6-05 改为 DONE_CI。S6-06 仍为 PARTIAL。G5 仍为模拟 NO-GO。BIP 不在这次记录里。
- 本机仍没有另跑 `make race`、`make ai-eval-live`、`make eer-live`。远程竞态分片的成功不改写这句话。

### 同日再追加（8066e1c）
- `main` 的合并提交 `8066e1c`（拉取请求 #12，父提交 `23ed630` 与 `5eee844`）合入三项后续：报价变更上限 `51b9d41`、委外累计上限与交接货号 `750d1de`、申报与退税的五条渠道命令 HTTP `7dd2604`。推送运行 [45161081163](https://github.com/idp-xyz/idp-brantgo/actions/runs/45161081163) 在该提交上成功。本机没有把这三项再跑一遍合并后的集成。
- 源码快照改为 `8066e1c`。`9e2502a` 的快照改名为 `02_go_source_manifest_9e2502a.txt`。
- 现场评测跑在 `1264d61`，模型 `qwen3.8-flash-next-iq3_xxs`。证据是第三次运行 `live-20261123T110243Z` 的 `summary.md` 与 `report.json`。前两次没有这两份文件。合计：`an04`、`an06`、`an07`、`an09`、`an10`、`an11`、`ct14` 为 5/5 通过；`normal` 为 4/5；`an01`、`an03`、`an05` 为 0/5。`an08`、`reads`、`feedback` 为 NOT APPLICABLE。AN12、AN02 与负责人在 HTTP 上操作的那一次没有执行。
- 参照负载也跑在 `1264d61`。16 个命令用户加 16 个读用户。2 个 worker 的中继 P95 是 13.011 秒，3 个 worker 是 6.403 秒。5 秒的目标没有改。
- 七项状态不变。S6-06 仍为 PARTIAL。G5 仍为模拟 NO-GO。BIP 不在这次记录里。不复制 `trace/`、进程日志或密钥。

## V1.10 · 2026-11-20 · S4 后续轮：F2、R14、ADR-BR-IMP-003、目录补录与全量真实运行

后续轮在集成分支 s4/followups 上，基线是 9d2d045（R14 合并 0cfdf59，F2 合并 9d2d045）。本版不改行为。登记合并代码里已经做了的类 (i)，类 (ii) 与类 (iii) 仍是缺口。全量真实运行的数字只按那次运行的 report.json 与 summary.md。

### 新增
- 09：S4 报告第 13 章（2026-11-20 的后续轮）。证据目录追加 `11_S4_EVIDENCE/10_followup_20261120/`（V1.9 的快照与早先的证据文件不改）。
- 10：ADR-BR-IMP-003（brant_ai）与模拟评审 SR-86。状态 ACCEPTED（模拟评审）。没有人做过这次评审，记录写明是模拟、日期与负责人当天的决定。不写入 Context Map 的战略 ADR（IMP-001、IMP-002 也不在那里）。

### 更新
- 03：关系仍是 R14 写入的 82 条（本版不新加关系）。消费方加上 trd.cost_source_holds、tsk.task_progress、evd.formal_files。TRD 命令加上 quote.risk_hold.register 与 order.risk.record，EVD 命令加上 formal_file.register，操作者登记为系统。进程内查询四条。允许清单只改头一行的文件哈希，关系数仍是 82，没有新的允许行。
- 05：事件载荷补上发射器已经写的字段名；task.create 的操作者为人工或系统；TSK 聚合备注写上来源种类。岗位模板原则 6 写明其余已知种类的发布还要 config.retire，并加一条 S4-D33 的原则。没有改任何岗位的权限，`make roles` 没有改生成的 Go 文件。
- 06：错误码仍是 185 条。BUSINESS_KEY_CONFLICT 的上下文加上 TSK；CONTROL_EPOCH_STALE 的说明不再称设计码；INVALID_KNOWN_VALUE 写明处置超出已核实减已出运。
- 09：WBS 状态不变。statusNote 加了日期：F2 关闭了写路由那一半，全量真实运行 15／70，S4-07 仍为 PARTIAL。
- 构建器：版本 1.10。最新源码快照先看 `10_followup_20261120/02_go_source_manifest.txt`，V1.9 的 `02_go_source_manifest.txt` 仍是那天的记录。

### 负责人决定（2026-11-20）
- 13:36 选定五项后续工作，原始 EER 日志继续不公开。
- 17:15 登记 ADR-BR-IMP-003 并写一条模拟评审记录（标明模拟、当天、依据当天的决定，结论 ACCEPTED）。真实套件的两处小改（L1）之后再重跑没执行的族；模型服务与别的工作共用，重跑前由负责人说何时有空。

### 限制
- 全量真实运行 70 次里 15 次通过（normal 5／5、ct14 5／5、an06 跑完的 2 次、an11 跑到结束的 3 次）。40 次实质上没有执行。an01 与 an03 里跑起来的次数是真实模型自己的结果，产品按现有规则处理。an09、an10 的计分以及 reads、feedback、an08 的规定回合不是真实模型上的通过。这是 74743b8 上那次运行的限制。
- L1 已合并（e9966e9，ad704e3）。9d2d045 的门禁 `f1` 以 `gate_rc=0` 结束并已推送；其远程运行 44718089797 在第 13 章初稿时还没有结论。本档案提交自己的门禁与远程运行记在拉取请求中。G0、G1、G2 的结论不变（G2 仍是模拟 NO-GO）。

### 同日追加（224ffcf）
- 门禁 f2：`gate_rc=0`（2026-11-20T10:27:27Z 至 10:54:19Z）。迁移 0／96，集成与竞态各 773，SHARDS=6，竞态 0。脚本化 70／70，248 秒，运行 `20261120T105017Z`。远程运行 44729594979，16 个作业全部成功，2026-11-20T11:41:04Z 开始。这次运行是 224ffcf 的，不是本追加提交自己的。
- 负责人 19:58「模型可以使用了」。20:27 停止含 an05 的 live-20261120T120042Z，去掉 an05 再跑。被停止的那次不复制进证据目录。`runAN05` 的 order-crash 阶段 `maxSteps` 为 1，`until` 恒为假。
- 完成的 live-20261120T122849Z：45 次里 35 次通过，10 次失败，0 次未执行。7 个族 5／5（an04、an06、an07、an09、an10、an11、ct14）。an01 与 an03 为 0／5。an08、reads、feedback 不适用。加上 054323Z 的 normal 5／5，10 个适用于真实模型的族里 8 个是 5／5。normal 那 5 次没有在 224ffcf 上重跑。F2 的普通路由探针为 PERMISSION_DENIED，Pass 为真。证据是两份原件，字节与主导者检出相同。S4-07 仍为 PARTIAL。G2 仍是模拟 NO-GO。

## V1.9 · 2026-11-20 · S4 与 S5R 完成：业务任务、AI 层与修订轮（真实模型试次部分）

S4 在 S5 之后归档（负责人决定 E-9），其间夹着 S5R 修订轮：负责人在 S5 之后用 R0 把 47 项模拟签核决定写入设计源，单元 R1—R13 落实它们。合并：新上下文 TSK（业务任务的 13 个状态与控制模式、动作执行与对账、停止屏障、目标核验、人工接管与恢复）与 internal/ai（schema brant_ai：能力网关、委托与批准授权、预算、模型调用账本、执行器与代理运行器、提议、受限文件抽取与来源定位、渠道、运行时、EER 适配与 BIP 端口）；TRD 的人工控制模式与来源保留（cost_source_holds）；EVD 的文件抽取与正式文件；INQ 的 RFQ 行位置；Inbox 消费方；tests/ai-evaluation 的 Q01 评测套件与本机模型的真实运行；S5R 对 POL、PTY、TRD、PUR、QLT、FUL、STL、CNX 与消息中继的修订。自 S5 的基线 e98e826 到 S4 最终提交 1aa0290，除 docs 外 764 个文件变更（+138,786／−24,682），新增 30 个迁移文件（ai 5、tsk 6、cnx 3、evd、ful、pol、stl、trd、pur 各 2，inq、pty、qlt、ref 各 1）。执行证据回写到 09 阶段。

### 新增
- 09：S4 执行报告 V0.1（10_IDP_Brant_S4_Execution_Report_V0.1.html；12 章：结论、构建、Q01 评测、S5R 修订轮、G2 矩阵、集成关口、G2 与通过标准、决定 S4-D01—S4-D36、设计缺口与待决问题、Python 对等、门禁与远程 CI、证据）与 11_S4_EVIDENCE（环境、源文件快照、门禁摘要、28 次 GitHub Actions 运行、25 个评测运行的原件与一张全部 26 个运行的表、R12 回归证据、D2 的 EER 真实运行的摘要；原始输出不在档案里，见 S4 报告 12 节）。

### 更新
- 09：WBS 中 S4-01—S4-04、S4-06 为 DONE_CI；S4-05（EER 适配做了真实运行，BIP 无接口，EER 运行 Brant 的步骤与工作进程崩溃重放未做）、S4-07（脚本化 70／70；真实模型只跑 normal 一族 4／4，其余 13 族与负责人亲自操作的试次未做）、S4-08（G2 矩阵已写，评审未召开）为 PARTIAL。S5R-01—S5R-10 与 S5R-12 为 DONE_CI，S5R-11 为 PARTIAL（参考负载下 2 个分发进程 P95 ≤ 5 s 没有实测）。状态依据写在 WBS 的 statusNote，statusAsOf 为 2026-11-20。
- 08：集成门 IG-06、IG-08、IG-09 为 DONE_CI，IG-10（EER）与 IG-12 为 PARTIAL，IG-11（BIP 与邮件渠道）为 NOT_STARTED。
- 10、03：产品门禁 G2 记为 NO-GO（模拟评审，负责人决定 E-9；该评审没有召开）；G1 的 C11（AI 能力与输入控制）为 PARTIAL。
- 03：Context Map 登记 13 个读取（TSK 4、TRD 2、EVD 1，平台提供方 AI 6）；由它生成的 tools/dependency-check/allowlist.txt 只有头部注释行里的哈希变化。
- 构建器：版本 1.9；新增 S4 证据检查与第 09 阶段 09e 页面；“最新证据快照”依次取 S4、S5、S3、S2、S1、M0。
- README 与 AGENTS.md：阶段与目录的描述；实时评测套件在 CI=true 下从不运行，模型的密钥只放在被忽略的 .env 里。
- 设计源（战略 DDD、战术模型、岗位模板、错误码目录）的规则没有改动：单元报告的目录补录、Context Map 缺行、岗位模板缺口与待负责人决定的问题汇总在 S4 报告第 09 章，留待下一次设计修订。

### 负责人决定（2026-11-12 至 11-19）
- 2026-11-12 采纳 S4 计划里的全部 D-1—D-12 与 E-1—E-9 建议；E-2 在本机 TELOS 平台上做 EER 的真实集成，E-3、E-4 用本机提供的 OpenAI 兼容模型服务；E-9：S5 先于 S4 归档，S5 为 V1.8、S4 为 V1.9。
- 2026-11-13 至 11-19 的其他决定与主导者作出并告知负责人的决定见 S4 报告第 08 章（S4-D22—S4-D36）。负责人在 2026-11-19 19:07 问「不跑，直接做E2可以吗」，主导者随即停止了第二次全量真实评测（19:00 负责人同意并行重启：「同意， 如果要写代码要严格前后分析。确保万无一失」；出处：S4 报告第 08 章 S4-D31、S4-D32）。
- 计划提出的 ADR-BR-IMP-003（brant_ai 作为 AI 层自己的模式，D-6）记为阶段决定 S4-D06，不进入 ADR 登记册（负责人没有同意，没有模拟评审记录）。

### 限制
- 真实模型试次只有 normal 一族（1aa0290 上 4／4）；其余 13 族、负责人亲自操作的试次、真实脱敏询价与人工基线（AN12）、真实客户、真实 BIP、EER 运行 Brant 的步骤、生产或准生产环境都没有执行；G2 没有真人评审。
- 远程 CI 在 2026-11-13 至 11-17 对 s4/tasks-ai 的 11 次推送是红的（失败的是同样两个 bootstrap 分片作业，主导者的记录归因于 CI 的 100 连接数据库上的连接槽用尽，d89b2c1 修复）；自 d89b2c1 起所有运行都成功。
- 本档案提交自己的门禁与远程运行记录在拉取请求中，不在证据目录。G0、G1 结论不变。

### 审查后的更正（2026-11-20）
- 证据：D2 的三份 EER 真实运行日志撤出档案，11_S4_EVIDENCE/09_d2_eer_live 只留摘要（仓库是公开的，决定 E-2 把 EER 的代码、契约与夹具留在仓库之外；是否公开由负责人决定，见 S4 报告第 09 章）。读者只靠档案不能核对那三次运行。S4-05 与 IG-10 仍为 PARTIAL。
- G2 矩阵：AT07、AT08、AT10 按产品基线平台验收表里的定义重做，判为有、部分、部分；63 行合计 51 有、6 部分、6 无（原稿为 50、4、9）。
- S4-D31、S4-D32 改为引用负责人的原话（出处：主导者的记录）；两个 ExecutionBundle 哈希的差异（只有模型档案不同）与 `consistent` 列的判据写明；同一个角色在全文只称“主导者”。

## V1.8 · 2026-11-13 · S5 完成：B0 受限试点扩展（先于 S4）

S5 按负责人 2026-11-12 的决定先于 S4 执行并归档（S4 以后为 V1.9）。合并：新上下文 QLT（检验、处置、质量放行）、STL（客户信用与 CreditGuard、资金记录与核销、订单账户与 PaymentConditionGuard、结算单与业务应收应付、贷项与结算冲销、跨币种核销、费用分配与订单经营结果、期初余额）、CNX（贸易合规与 TradeComplianceGuard、出口许可证与用量台账、报关案、采购发票、退税案、官方证书、单证包与外部对账）、FUL（出运、装箱与履约根、节点、出口批次、商业条件放行、订舱与出运单证、保险、出运复核）；PUR 的采购承诺、直发交付与 SupplierDeliveryGuard、承诺变更与取消、分配复核；TRD 的订单快照、订单生效与变更应用接入信用与合规守卫、订单结束与变更读取出运与承诺事实；CAT 申报档案；POL 的信用与结算汇率、单证控制付款阶段与两种新配置；PTY 地址国别与国别项目参考数据；S4-06a 的 Inbox 订阅登记与进程内分发；黑盒负载工具与备份恢复脚本。BRC-001 经 HTTP 从订单走到结算、核销与中国资料；执行证据回写到 09 阶段。

### 新增
- 09：S5 执行报告 V0.1（12_IDP_Brant_S5_Execution_Report_V0.1.html；决定 S5-D01—S5-D40）与 13_S5_EVIDENCE（门禁摘要、GitHub Actions 运行、BRC-001 S5 链两次运行的记录与比对、容量与恢复演练的原始输出、CN-AT 与伴随场景矩阵）。

### 更新
- 09：WBS 中 S5-01—S5-05、S5-07—S5-10、S5-12—S5-20 为 DONE_CI（S5-05 的 CN-AT01—18 由 D2a 在一个套件中经 HTTP 运行，全部通过），S5-11 为 DONE_LOCAL（负载与演练只在本机）；S5-06 依赖 S4-08 与真实客户证据，不在 S5。S4-06 仍为 PARTIAL（订阅登记与分发已在 S5 完成，WF-03 的消费方属 S4）。
- 08：集成门 IG-06（Inbox 去重与重放）为 DONE_CI，IG-13（中国专业系统或人工路径对账）以人工路径与合成数据为 DONE_CI（连接器与专业角色签核仍缺），IG-14（备份恢复与升级演练）为 DONE_LOCAL。
- 10、03：产品门禁 G3、G4 记为 NO-GO（模拟评审，负责人决定 E-7）。
- 构建器：版本 1.8；新增 S5 证据检查，“最新证据快照”依次取 S5、S3、S2、S1、M0。
- 设计源（Context Map、战术模型、岗位模板、错误码目录）的 S5 内容已在 S5 A0（87a55fa）与岗位调整（4afa604）中修订，本版首次生成对应的页面与目录；单元报告的设计缺口汇总在 S5 报告第 09 节，未改设计源。

### 负责人决定（2026-11-12 至 11-13）
- S5 先于 S4；S4-06a Inbox 分发并入 S5；计划的 D-1—D-22 与 E-1—E-9 全部按建议采纳，E-5 为全深度（订单经营结果、费用分配、贷项、结算冲销、跨币种核销、承诺变更与全部 CN-AT），库存路线留给 STK。
- 外部专业系统只走人工路径；信用政策、国别项目与许可证为合成数据；演练在本机 WSL2；G3、G4 以模拟评审记为 NO-GO。
- 计划提出的 ADR-BR-018（双向关系的反向无锁读取）记为阶段决定，不进入 ADR 登记册（没有模拟评审记录）。
- 采购获得 number.issue；销售经办可释放自己未被消耗的信用占用；质量放行不设独立性规则。
- 出口批次的出口日期取报关单上的出口日期；FUL 不记录最终用户时出运许可证的最终用户取收货人。
- 已确认出运的单证放行按订单当前修订判定付款条件，已关闭订单仍可放行、已取消的不可以；确认后新出现的筛查或合规阻断仍阻止单证放行。
- 2026-11-13：S5 合并到 main 之前把 CI 的集成测试分片（并行作业，汇总作业仍名为 brant-ci），单元 CI（合并 ed1550c）：远程一次运行从 26.9 分钟降到 4.3 分钟。

### 限制
- 海关、税务、银行、保险人与承运人没有连接器（S6-05）；退税用途、申报要素、信用额度与国别项目未经专业角色确认。
- 容量与恢复的结论只基于一台 WSL2 主机；中继延迟没有目标（待负责人决定）。
- 单元报告的设计缺口（目录补录、Context Map 缺行、岗位模板、状态机与不变量文字、负责人问题）留待下一次设计修订。G0、G1 结论不变。

## V1.7 · 2026-11-11 · S3 完成：报价、确认、订单与采购草稿

S3 合并：TRD 报价根（工作稿、冻结与服务端计算、商业哈希、对象控制）、审核与毛利例外、正式化（报价模板与确定性渲染、POL 编号、文件字节、提交证据、风险暂停）、替代、撤回与取消、客户回复与承诺效力账本、合同成立、外销订单（准备、审核与风险确认、生效）、订单变更与生效订单的终止、外销合同与形式发票、查询与动作对账、适用法律与争议解决；PUR 采购草稿、需求分配与草稿作废；PTY 与 CAT 为 TRD、PUR 发布的守卫。BRC-001 全链在 PostgreSQL 16 上经 HTTP 重放；执行证据回写到 09 阶段。

### 新增
- 09：S3 执行报告 V0.1 与 09_S3_EVIDENCE（含每次合并的 make race 记录与 BRC-001 链路记录）。
- POL：配置类型 legal_terms（WBS S3-17，F-02）与 order_document_template（WBS S3-15），共 20 种；公司档案可指定租户默认适用法律；编号单据类型 proforma_invoice。

### 更新
- 03：Context Map 的 TRD 事实补上 AcceptanceDisputed、OrderReviewRequested、OrderAmendmentRequested、OrderAmendmentDecided、OrderAmendmentWithdrawn；R22 为 PartyRef v1＋PartyGuard v1；R52 改为守卫锁定（SkuRef v1＋SkuGuard v1），负责人决定。
- 05：战术模型的 POL 封闭枚举加入 legal_terms 与 order_document_template；SM-TRD-ACCEPTANCE 增加 disputed → invalidated（acceptance.invalidate），争议承诺须先作废，其报价修订方可替代、撤回或取消（负责人决定）；SalesOrder 事件加入 OrderAmendmentWithdrawn。
- 08：Python 测试映射 T03、T04 的 417 行全部有结论：313 行 PORTED（16 行缺次要部分，注明于行内）、28 行 DIVERGES_BY_DESIGN、67 行 NOT_APPLICABLE、9 行 NOT_PORTED 并写明业务理由；共享基础 PYT-0135 的渲染一半随 S3-04 移植。全表 577 行中已移植 455 行。 集成门 IG-03（BC-AT15、BC-AT17）与 IG-04（跨上下文资格重查）为 DONE_CI，IG-08（正式文档字节）与 IG-09（编号）为 PARTIAL。
- 09：WBS 中 S3-01 至 S3-17 改为 DONE_CI；S3 完成。
- 构建器：版本 1.7；新增 S3 已移植测试表与 S3 证据检查，“最新证据快照”依次取 S3、S2、S1、M0。

### 负责人决定（2026-11-10 至 11-11）
- S3 不接入 STL 信用守卫（R57）、CNX 贸易合规守卫（R58）与 TSK 对象控制命令（R17），登记为 S4—S5 接入；订单生效的提交证据与 OrderActivated 记录 not_wired，不视为通过。
- 毛利审批岗获得 quote.review.decide；销售经办获得 number.issue 与 quote.metadata.update。
- 已有有效或争议承诺的报价修订不得替代、撤回或取消，须先由人工作废承诺（ACCEPTANCE_ALREADY_EXISTS）。
- 报价修订生效后，其批准的有效期不再影响 quote_ready（与订单生效一致，ADR-BR-013）。
- purchase.overbuy.approve 在 S3 不授予任何岗位，超采待 S5 的独立承诺审批。
- 适用法律配置与公司默认适用法律由管理员起草与发布，与其他 POL 配置相同。

### 限制
- STL、CNX 守卫与 TSK 对象控制未接入；FUL、STK、STL 的事实在订单终止中记录为 not_wired，S3 中生效订单的关闭与剩余关闭因此不能完成。
- 适用法律只实现 CISG 与中国法的到达规则；其他法律在冻结时拒绝。
- 订单审批没有 POL 政策（有效期只要求晚于决定时刻）；EVD 文件登记的消费、上游事件触发的风险暂停未做。G0、G1 结论不变。

## V1.6 · 2026-11-10 · S2 完成：寻源与核价

S2 合并：SUP 供应条件与 SupplyConditionGuard v1，CST 计算规则、核价上下文与测量、场景评估、冻结快照、来源否认与 AdoptabilityGuard v1，INQ 的 RfqGuard v1。T02 的 660.00 USD 基线在 PostgreSQL 16 上冻结；执行证据回写到 09 阶段。

### 新增
- 09：S2 执行报告 V0.1（决定 S2-D01—S2-D22）与 07_S2_EVIDENCE。
- 03：Context Map 新增 R64 EVD→CST（SourceRef v1），负责人决定。

### 更新
- 03、05：SUP 与 CST 实现的修订、丢弃与撤回命令和 LogisticsOfferWithdrawn、CostingContextVerified、MeasurementRecorded 事件登记进 Context Map 与战术模型；costing_context.withdraw、measurement.supersede、measurement.withdraw 加入人工专属清单。
- 05：岗位模板把新命令分给采购与核价岗位，costing.attest_source 另归合规；独立性清单加入 supplier_offer.verify、purchase_terms.publish、logistics_offer.verify 与 costing_context.verify。
- 06：错误码的适用上下文补上 SUP、CST（COST_INPUT_NOT_READY、CALCULATION_LIMIT_EXCEEDED、CHARGE_DOUBLE_COUNT、ALLOCATION_INVALID、SUPPLY_CONDITION_*、COST_SNAPSHOT_INELIGIBLE）。
- 08：Python 测试映射 T02 的 87 行：74 行 PORTED、9 行 NOT_APPLICABLE、4 行 NOT_PORTED 并写明原因。全表 577 行中已移植 141 行。
- 09：WBS 中 S2-01 至 S2-08 改为 DONE_CI；S2 完成。
- 构建器：版本 1.6；新增 S2 已移植测试表与 S2 证据检查，“最新证据快照”依次取 S2、S1、M0。

### 仓库
- 2026-11-11 按负责人决定，仓库由个人账号 idpxyz 转入组织 idp-xyz，并改为公开（github.com/idp-xyz/idp-brantgo）；提交、分支、PR #1—#5 与 Actions 运行记录随仓库转移，旧链接自动跳转。公开前扫描了全部历史：没有令牌、密钥或个人邮箱，唯一的口令是 Makefile 中仅供本机开发库使用的口令。
- 2026-11-11 按负责人决定，main 设为受保护分支：必须通过 brant-ci（GitHub Actions），对管理员同样生效，禁止强推与删除；不要求评审与签名溯源。G1 C09 为 PARTIAL（必需检查已配置）。

### 限制
- 主体与 SKU 主数据修订不进入成本快照的可采纳判定（PTY 不是 CST 的上游，CAT 不发布守卫）。
- 读取核价上下文历史时不经 EVD 重查证据（与 S1-D16 相同）。
- TRD、PUR 尚未调用 AdoptabilityGuard（S3）。G0、G1 结论不变。

## V1.5 · 2026-11-10 · S1 完成

S1 第三批合并：PTY 交易档案、地址角色与服务方角色，CAT 货号映射，brant-cli 基础演示；S1 的 11 项工作全部有本机与远程 CI 记录。

### 新增
- 09：S1 执行报告新增决定 S1-D33—S1-D40（地址角色、服务方角色、交易档案、contact.revise、货号映射、REFERENCE_STALE 的用法、基础演示、HTTP 映射的复数缩写）。

### 更新
- 03：PTY 命令新增 contact.revise，事件新增 ContactRevised、TradingProfilePublished、PartyScreeningRecorded；CAT 命令新增 item_code_mapping.save_draft；R60 的契约扩展到交易档案引用的付款与贸易条款。
- 05：Contact 聚合加入 contact.revise 与 ContactRevised；岗位模板：contact.revise 与 item_code_mapping.save_draft 归销售经办与采购，trading_profile.save_draft 另归采购；独立性清单加入 trading_profile.publish。
- 06：错误码 INDEPENDENT_REVIEW_REQUIRED 适用 PTY，BUSINESS_KEY_CONFLICT 适用 CAT 与参考数据。
- 08：Python 测试映射 T01 与共享基础 73 行：67 行 PORTED、2 行 DIVERGES_BY_DESIGN（引用 X-INV-003、POL-INV-003）、3 行 NOT_APPLICABLE；PYT-0135 的渲染一半改归 TRD，随 S3-04 移植。
- 09：WBS 中 S1-02、S1-03、S1-07 改为 DONE_CI；S1 完成。
- 构建器：版本 1.5。

### 限制
- TradingProfileRef 与 AddressRoleRef 只有事务前查询，没有守卫函数（R13 有守卫锁，TRD 在 S3 需要）。
- 货号映射没有退役命令，已发布的键不能释放；服务方角色没有撤回，交易档案没有草稿丢弃。设计中都没有对应命令，作为设计缺口登记。
- 真实身份提供方仍按负责人决定延后；G0、G1 结论不变。

## V1.4 · 2026-11-10 · S1 第二批：筛查、岗位模板与 POL 全部配置

S1 第二批合并：POL 其余 13 种配置与 ConfigGuard v1、主体筛查与筛查名单、岗位模板与职责分离、OpenAPI 3.1 候选、Inbox 去重与提交结果未知的对账。执行证据回写到 09 阶段。

### 新增
- 05：岗位模板与职责分离源文件 `06_IDP_Brant_Role_Templates_V0.1.json`（BC-D02）：15 个默认岗位、禁止组合、专属权限与独立性规则；Go 的岗位表由它生成，构建器校验岗位覆盖全部命令、权限均已登记、专属权限只归其岗位。
- 09：S1 执行报告新增决定 S1-D17—S1-D32（ConfigGuard、引用方式、银行账号遮蔽、信用政策、HTTP 反射映射、筛查结论推导、匹配规则、ADR-BR-017 默认、参考数据、岗位新增权限、Inbox、提交结果未知、账本同键并发）。

### 更新
- 08：Python 测试映射表又有 10 行改为 PORTED（共 63 行），3 行注明已移植一半，4 行写明未移植原因。
- 09：WBS 中 S1-04、S1-06、S1-09、S1-11 改为 DONE_CI，S4-06 改为 PARTIAL（Inbox 去重与对账已做，订阅登记与 WF-03 风险传播未做）。
- 10：G1 的 C07 改为 MET（本机＋远程 CI），C06 列入全部 brant_ schema；G1 页的当前满足情况改按 S1 证据重写；ADR-BR-015 的证据不再写“死信与重放未实现”，ADR-BR-004、ADR-BR-017 登记 S1 的实现。
- 12：依赖规则 D6 允许 transport、ai、processes 导入 reference/api；internal/reference 在 S1 建立（归属仍待决定）。
- 构建器：版本 1.4。

### 发现
- Bento v0.1.0-rc.2 与 pgx v5.10.0 把丢失的 COMMIT 应答报告为普通的连接已关闭，而不是 ErrCommitUncertain；ScopeTransactor 已补正，修复应进入 Bento 上游。
- 命令账本先查已存结果、再锁根行：同一幂等键的并发请求可能在两者之间提交，使后到者得到 VERSION_CONFLICT（GitHub Actions 运行 42815414128 在竞态检测下出现）。已修复，并以强制该交错的测试固定。

### 限制
- 真实身份提供方接入按负责人 2026-11-10 的决定延后至 B0 试点门之前；C10 的其余要求已满足。
- ADR-BR-017 的默认名单未内置；没有定时复筛任务；名单只做精确匹配（name-key-v1）；名单按公司导入。
- 证据为本机执行（E2）加 GitHub Actions 运行记录；没有真实名单文件、真实客户样例与真人签核。G0、G1 结论不变。

## V1.3 · 2026-11-10 · S1 第一批与远程 CI

仓库推送到私有仓库 idpxyz/idp-brantgo，GitHub Actions 远程 CI 首次通过；S1 主数据与询价切片完成第一批，执行证据回写到 09 阶段。

### 新增
- 09：S1 执行报告 V0.1；05_S1_EVIDENCE 收录环境、源文件 SHA-256 快照、make ci、逐项测试日志、GitHub Actions 运行记录与严格 JSON 模糊测试。
- 03：Context Map 新增 R61 EVD→PTY、R62 EVD→CAT、R63 EVD→POL（SourceRef v1，无守卫锁）。PTY 政策要求主数据核实须具备来源读取权限，原图缺少让 PTY、CAT 询问 EVD 的关系；R63 按负责人决定让配置发布校验核实证据可读。关系数由 60 条变为 63 条，import 白名单随之重新生成。
- 构建器：版本 1.3；“证据对应当前源码”改为对最新一次证据快照（S1，没有时为 M0）比对；新增 S1 已移植测试表；已移植数由映射表实算。

### 更新
- 08：Python 测试映射表 T01 与共享基础 V0.2 的 73 行中 53 行改为 PORTED（登记 Go 包与测试名），4 行注明已移植一半，3 行 SQLite 专属改为 NOT_APPLICABLE。
- 09：WBS 回写 S1 状态。
- 10：G1 检查清单回写远程 CI、OIDC 与死信的证据；C01 的关系数改为 63；C09 记为负责人接受的缺口。M0 执行报告中“移植数仍为 0”改为固定的历史表述。

### 限制
- POL 在配置被使用时不重查核实证据可读（Python 会重查）。
- 受保护主干与必需评审未配置：GitHub 免费版的私有仓库不提供，负责人 2026-11-10 决定不配置（C09 非阻断）。
- 证据为本机执行（E2）加 GitHub Actions 运行记录；没有真实身份提供方、真实客户样例与真人签核。G0、G1 结论不变。

## V1.2 · 2026-11-09 · 品牌标志

按负责人选择，在全部页面使用仓库 `brand/`（IDP Brant Logo engineering V1.2）中的标志。

### 更新
- 各阶段页面主视觉改用白色完整组合（含 AI-Native Trade Operations Platform），侧栏与首页品牌行改用白色无副标题组合，替换原来的文字标志。
- 全部页面加入 favicon：深色方形图标 32 px 与 64 px。
- 图片原样以 data URI 内联，页面仍可单文件离线打开；不改色、不缩裁、不重绘，未使用 SVG 描摹。档案配色不变（品牌调色板尚未正式批准）。
- 构建器：版本 1.2；新增校验——内联的 4 个品牌文件与 `brand/05_QA/sha256_manifest.json` 逐字节一致，且每个页面都使用了标志；版本登记新增 brand 段；找不到 `brand/` 时退回文字标志。
- 80：全部预览截图重新生成。

### 限制
- 品牌包状态为“视觉已锁定，生产母版尚未授权”；方形图标在 16–24 px 下可能难以辨认，不是正式签发的 favicon。G0、G1 结论不变。

## V1.1 · 2026-11-07 · M0 工程基线（本机证据）

在 idp-brantgo 根目录建立 Go Module `go.idp.xyz/idp-brant`，完成 WBS M0 的 11 项工作，并把本机执行证据回写到本档案。

### 新增
- 10：M0 执行报告 V1.0；06_M0_EVIDENCE 收录环境说明、源文件 SHA-256 快照、两次 make ci 日志（Go 1.26.5 与 1.26.8）、逐项测试日志、模糊测试、两次迁移、依赖检查负向实测、一致性实测 JSON、崩溃演练、lint 结果与时钟观察。
- ADR-BR-IMP-002（本地授权投影与 authority_epoch 守卫，brant_auth）；ADR-BR-REPO-11（D5 澄清、D9 测试支撑包、AC6 的检查方式）。
- 06：PG16 schema 归属表增加 bento、brant_auth、brant_migrations。

### 更新
- ADR-BR-004、ADR-BR-011、ADR-BR-REPO-10 由 OPEN 改为 PROPOSED，附实测与建议决定，仍待签核。
- G1 检查清单：9 项 PARTIAL，C01、C11、C12 为 NOT_MET，没有 MET；G1 仍为 NO-GO。
- WBS：M0 的 9 项为 DONE_LOCAL，M0-03（待 ADR-BR-REPO-10 裁决）与 M0-09（缺远程仓库与主干保护）为 PARTIAL。
- 集成门禁：IG-01、IG-02、IG-05 为 DONE_LOCAL；IG-03、IG-04、IG-07 为 PARTIAL。Go 对齐矩阵按 M0 更新，新增依赖检查、Outbox 中继、租户与授权三行。
- 12：GR 规则由“守卫视图”改为“SECURITY DEFINER 守卫函数”（对视图执行 FOR SHARE 需要底层表的 UPDATE 权限）；D5、D9、AC 表与现状表。
- 08 的 Go 侧技术就绪表；01、06 的现状描述；首页与“请先阅读”。
- 构建器：版本 1.1；Go 测试计数取自仓库源码；新增 M0 证据齐全、实测结论与报告一致、证据对应当前源码三项校验。

### 结论
- G0 NO-GO；G1 NO-GO。证据层级为本机执行（E2）；尚无远程 CI、主干保护、OIDC、Inbox 与任何业务上下文。

## V1.0 · 2026-11-06 · 首版（01—12 全阶段初稿）

按负责人选择（idp-brantgo 根目录为 Go Module、docs/ 为主档案；一次性完成 01—12 初稿再统一审），以 IDP-Cargo 主档案 V2.9 为标准建立 Brant 主档案。

### 新增
- 00：唯一首页、请先阅读、版本登记、文件清单、SHA-256、结构校验报告、本变更记录；构建工具（tools/）。
- 01：主白皮书 Go AI-Native V1.0；产品与研发范围基线 V1.0、业务核心详细设计 V0.2 及两份补充规格原件。
- 02：UL V0.1 Draft（159 个候选词条、25 条语言不变量、11 组冲突、10 项语义决定、8 项语言变更）及 HTML、CSV。
- 03：Context Map V0.1 Draft（18 个候选上下文、43 条关系、32 条事实权威、6 个验证场景、12 项战略 ADR、G0—G5）及 HTML、CSV。
- 04：事件风暴 V0.1（8 个场景、7 个热点、8 条策略）及 HTML、CSV。
- 05：战术 DDD V0.1（40 个候选聚合、16 个状态机、51 条不变量、34 条参考验收、5 个编排、事件信封）及 HTML、CSV。
- 06：工程契约 Go V0.1（命令、事件、错误码目录，事件信封 Schema，PG16 schema 归属）；Python 候选契约原件。
- 07：Python V0.50 基线审查（模块清单、表对照、17 项发现）；679 项 unittest 重跑证据。
- 08：Go 迁移就绪度（577 个唯一测试方法逐项映射；14 项集成门禁）。
- 09：实施计划 Go V0.1（M0、S1—S6 共 58 项工作）及 WBS JSON、CSV。
- 10：M0 基线与 G1 门禁（12 项控制）、ADR 登记册（31 条）。
- 11：DDD 方法论 Go AI-Native V1.0 与 7 份模板。
- 12：ADR-BR-IMP-001、仓库结构基线 V1.0、idp-bento-go 消费者基线、Go 对齐矩阵、import 白名单。
- 80：页面截图；90：关键原件 ZIP 与历史版本登记。

### 结论
- G0 NO-GO；G1 NO-GO。阻断项：ADR-BR-004、ADR-BR-011、ADR-BR-REPO-10。
- 没有 Go 代码、PostgreSQL 16、CI、真实身份或真实客户证据。

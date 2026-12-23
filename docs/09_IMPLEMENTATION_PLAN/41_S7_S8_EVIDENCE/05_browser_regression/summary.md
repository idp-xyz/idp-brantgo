# Browser regression of the workbench: passed

- 2026-12-23T13:53:01.601Z to 2026-12-23T14:00:09.161Z, 428 seconds
- web commit: f775ac66eccee0a90ce1960a870dd2462f8428fa
- backend checkout: 1a49e2635ed668d9981b15bf08c1ad2d82f095c5
- brant-api: brant-api devel, commit 1a49e2635ed668d9981b15bf08c1ad2d82f095c5 2026-12-23T12:57:37Z
- contract the web was made for: c51c5193f656ecfdde666238621e671da26dfedcaf64a7d2c27536db63a2bc5f, the one of the backend checkout
- Chromium: 159.0.8154.6
- Node: 24.23.0
- 283 passed, 0 failed, 35 NOT EXECUTED (35 of them by plan: this run has no way to do them, or its journeys make no such object)
- Synthetic data: every company, person and figure is made up. The people sign in at the development identity provider.

## start: the installation, its people and its master data

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | one person for each role is let in with brant-admin |  | 22 people of 15 roles | 2.8 |
| passed | the master data no journey is about is written through the API | administrator | 25 numbering rules (order_amendment left out), 2 suppliers, a forwarder, a customer, 6 SKUs | 2.9 |

## UI-02: a new customer, a contact, a SKU

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a letter of the customer is registered as a source | sales | the page shows the number of the source | 1.9 |
| passed | a customer is entered with an address and a contact | sales | 角色 客户 已确认修订 未确认过 版本 2 | 2.3 |
| passed | the clerk who entered the customer may not confirm it: the page does not offer it | sales | no button to confirm | 0.5 |
| passed | another person confirms the customer and the contact | administrator | {"角色":"客户","已确认修订":"1","版本":"3"} | 3 |
| passed | the conditions of trade are drafted by sales and published by an administrator | sales, administrator | the conditions are active | 2.8 |
| passed | compliance screens the customer | compliance | no hit in the list in force | 2 |
| passed | a new size of the style is entered as a SKU and confirmed by another person | purchaser, administrator | ST01.red.L 女式针织T恤 红 L | 2.4 |

## goods: the goods of the trade

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the style, its materials, its samples and the declaration profiles are written through the API | merchandiser | style ST01 with 5 colour and size cells, its cost BOM, 5 samples approved, 7 declaration profiles | 0.6 |

## UI-03: an inquiry from a text and from a workbook

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the letter is pasted and the inquiry opened from it | sales | the letter stands beside the draft; the page says that the number is given when the demand is confirmed | 2 |
| passed | a line without its quantity and an open question keep the demand from being confirmed | sales | the page says: 还有 1 个问题没有勾上“已经问清”；L2 还缺数量。 | 2.6 |
| passed | the question is answered, the quantity stated, and the demand confirmed: the inquiry has its number | sales | INQ-2026-000001; 5 lines, 1500 pcs | 5.8 |
| passed | a workbook of the customer is uploaded and its lines read into a second inquiry | sales | line 1 as the file says it; of line 2 the page says: 文件第 3 行：货品里没有“NOT.KNOWN”，SKU 留空; 文件第 3 行：数量“many”要写成 1200 或 12.5 这样的数，最大 1000000，留空 | 2.3 |
| passed | the line nobody can say anything of is taken out, and the demand confirmed | sales | INQ-2026-000002 | 0.7 |
| passed | a third inquiry is confirmed: the order that will be refused begins | sales | INQ-2026-000003 | 2.8 |

## UI-01: the workbench shows each step's work to whoever can do it, and no longer when it is done

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the inquiry waits in "待补询价" | inspector, sales | sales sees it among 1; inspector is not shown the queue | 1.7 |
| passed | the inquiry has left "待补询价" once it is done | sales | gone; 0 left there | 0.6 |
| passed | the confirmed inquiry waits in "待核价" | costing | costing sees it among 1 | 1.4 |
| passed | the inquiry that has its quotation has left "待核价" once it is done | costing | gone; 0 left there | 0.5 |
| passed | the quotation waits in "待报价审核" | sales, quote.reviewer | quote.reviewer sees it among 1; sales is not shown the queue | 1 |
| passed | the quotation has left "待报价审核" once it is done | quote.reviewer | gone; 0 left there | 0.5 |
| passed | the customer's acceptance waits in "待确认核实" | inspector, sales.2 | sales.2 sees it among 1; inspector is not shown the queue | 1.2 |
| passed | the customer's acceptance has left "待确认核实" once it is done | sales.2 | gone; 0 left there | 0.5 |
| passed | the order waits in "待订单审核" | sales, order.reviewer | order.reviewer sees it among 1; sales is not shown the queue | 1 |
| passed | the order has left "待订单审核" once it is done | order.reviewer | gone; 0 left there | 0.5 |
| passed | the changed plan of the order waits in "待办结的付款计划复核" | sales, treasury | treasury sees it among 1; sales is not shown the queue | 0.9 |
| passed | the changed plan of the order has left "待办结的付款计划复核" once it is done | treasury | gone; 0 left there | 0.4 |
| passed | the delivery waits in "待核实的交货" | merchandiser, purchaser | purchaser sees it among 1; merchandiser is not shown the queue | 1.1 |
| passed | the delivery has left "待核实的交货" once it is done | purchaser | gone; 0 left there | 0.3 |
| passed | the purchase order with goods to inspect waits in "等检验的采购订单" | inspector | inspector sees it among 1 | 0.4 |
| passed | the report with the bad pieces waits in "待处置的不合格品" | purchaser, inspector | inspector sees it among 1; purchaser is not shown the queue | 0.7 |
| passed | the report with the bad pieces has left "待处置的不合格品" once it is done | inspector | gone; 0 left there | 0.4 |
| passed | the purchase order with goods to inspect has left "等检验的采购订单" once it is done | inspector | gone; 0 left there | 0.4 |
| passed | the purchase order with good pieces to release waits in "检过了等放行的采购订单" | inspector | inspector sees it among 1 | 0.4 |
| passed | the purchase order with good pieces to release has left "检过了等放行的采购订单" once it is done | inspector | gone; 0 left there | 0.4 |
| passed | the letter of credit waits in "待审或待接受的信用证" | sales, credit.manager | credit.manager sees it among 1; sales is not shown the queue | 0.8 |
| passed | the letter of credit has left "待审或待接受的信用证" once it is done | credit.manager | gone; 0 left there | 0.3 |

## UI-04: two suppliers' offers side by side

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | two suppliers are asked about every line, and it is recorded how | purchaser | RFQ-2026-000001 and RFQ-2026-000002, both recorded as sent | 5.1 |
| passed | both answer: one in US dollars for every line, one in yuan and not for the largest size | purchaser | two drafts | 9.7 |
| passed | another person checks both offers against the letters: the writer is told that it takes somebody else | purchaser, purchaser.2 | 这份报盘的草稿你写过或改过，要由别人核实。 | 3.6 |
| passed | the comparison shows both as they were written and says what cannot be compared | purchaser | 不能直接比较 币种不同（CNY、USD） | 0.6 |
| passed | the offers for the other two inquiries are entered and checked | purchaser, purchaser.2 | two offers in force | 7.8 |

## UI-05: costing, snapshot, quotation

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | what the cost is worked out on is written down and verified by another person | costing, costing.2 | active | 4.5 |
| passed | the scenario takes the offer of the first supplier, is evaluated and frozen | costing, costing.2 | 1500 pcs at 5.10 are USD 7,650.00 | 4.4 |
| passed | a quotation is drafted from the snapshot and frozen | sales | offered at 8.25: USD 12,375.00 | 4.7 |
| passed | the other two inquiries are costed and quoted the same way | costing, costing.2, sales | two more frozen quotations, one of them payable by letter of credit | 19.6 |

## UI-09 begun: a task for the order, and one for an AI that a person takes over

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a task is made for the inquiry and its quotation, to be worked on by people: it starts by itself | sales | made by a person, started by the task clerk; nobody claims that it is done | 2.4 |
| passed | a task for an AI does nothing without a grant; it is granted, and a person takes it over with a reason | sales | 正在停下来：人工接管 沈小满 于 21:54 请求，任务从“已创建”停下。原因：先由人核对数量 不再发出新的命令。没有在途的动作，系 | 5.2 |

## UI-06: review, a change after the approval, comparison, activation

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the quotation is submitted; who wrote it cannot approve it | sales | UI-06 USD 12,375.00 单据链 客户询价 INQ-2026-000001 核价 快照 snap-01a2a32e… 报价 q.a1bda6ab2f13 客户回复 尚无 订单 尚无 放行 — 客户 Halden Brook Outfitters (synthetic | 1.3 |
| passed | another person approves it | quote.reviewer | 批准有效 ap.bf22eacdf6d6 · 使报价生效 方既白 于 21:55 批准，有效期至 2027/01/12 18:00；针对内容哈希 2a43d552e2… | 4 |
| passed | the customer bargains: a next revision at a lower price, and the approval stays with the first | sales | revision 2 waits for its own review | 3.3 |
| passed | the two revisions side by side: the prices and the amounts differ, nothing else | sales | 11 rows differ: 金额 应付 \| USD 12,375.00 \| USD 12,150.00 | 1 |
| passed | the second revision is reviewed for itself and put in force: now it has its number | sales, quote.reviewer, sales | QT-2026-000001 | 3.3 |
| passed | the approval of the first revision is history: it is shown and carries nothing any more | sales | 服务端现在的判断： 不能使用 QUOTE_ACTIVE 撤回这个修订… 标签与内部备注 内部：客户看不到 没有标签。 改标签和备注… 行业规则的结论 内部：不给客户 冻结时 通 | 0.9 |
| passed | the other two quotations are reviewed and put in force | sales, quote.reviewer, sales | QT-2026-000002, QT-2026-000003 | 5.8 |

## UI-07: the customer's answer, with a condition and in full

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | an answer with a condition is recorded: it is no acceptance and nobody is offered to make it one | sales, sales.2 | ic) rs.1001f35e6237 附条件 未核实 UI-07 单据链 客户询价 INQ-2026-000001 核价 快照 snap-01a2a32e… 报价  | 2.9 |
| passed | the customer accepts in full, with a number of their own order | sales | 完整接受 未核实 UI-07 单据链 客户询价 INQ-2026-000001 核价 快照 snap-01a2a32e… 报价  | 2.4 |
| passed | another person verifies it line by line | sales.2 | ac.4f2605a51311 合同已成立 林见鹿 于 21:55 核实；到达 21:55（核实时认定）； 成立规则 arrival / default；接受的行 L1、L2、L3、L4、L | 3.8 |
| passed | the other two quotations are accepted | sales, sales.2 | two acceptances | 5 |

## UI-08 order: the order: review, clearance, credit, activation; none twice

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the order is made from the acceptance; a second one from the same quotation is refused | sales, sales.2 | 没有提交 准备订单 服务端拒绝了该请求 这份报价已经转过订单了。 /args/quote_id 报价已经转成了订单，一份报价只能转一次 The quote's full_v1 conversion slot is taken 代码与关联编号 代码 CONVERSION_SLOT_CONFLICT 关联编号 corr-01a2a32f-9171-7162-b501-d8f997051bae HTTP | 2.8 |
| passed | what the order holds is what the customer accepted | sales | USD 12,150.00, 3,645.00 at the order and 8,505.00 after shipment | 0.7 |
| passed | it is submitted and approved by a reviewer; compliance has not cleared it, so it cannot be put in force | sales, order.reviewer | 还不能 TRADE_COMPLIANCE_NOT_CLEAR /args/order_id 贸易合规尚未放行：合规岗需要先完成这张订单的贸易合规评估。 查看或办理贸易合规与信用放行 | 5.1 |
| passed | compliance evaluates and clears it; then credit is what is missing | compliance, sales | 还不能 CREDIT_RESERVATION_REQUIRED /args/order_id 还没有信用占用：需要先为这张订单申请信用占用。 查看或办理贸易合规与信用放行 | 3.3 |
| passed | a credit limit is asked for; above the highest tier it takes two managers | sales, credit.manager, credit.manager.2 | after the second: published | 5.2 |
| passed | credit is taken up and the order put in force: it has its number | sales | SC-2026-000001 | 2.9 |
| passed | an order payable by letter of credit goes the same way; its limit takes one manager | sales, order.reviewer, compliance, credit.manager, sales | SC-2026-000002 | 10.4 |
| passed | a third order is refused by the reviewer, with the reason, and stays without a number | sales, order.reviewer | 599b2299 沈小满 于 21:56 提交；贺兰亭 于 21:56 决定 “客户的订单号和来信对不上，先问清” 取消订单… 销售合同与单证 还没有生成过单证。 销售合同的号就是订单号：先生 | 3.7 |

## UI-08 change: a change of the order, and the numbering rule it waits for (S7-11)

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the customer wants more of one size: the change is drafted, judged area by area and approved by another person | sales, order.reviewer | 不受影响 生产和工序 不受影响 检验 不受影响 装箱 不受影响 订舱 不受影响 付款计划 不受影响 变更后应付 USD 12,636.00（现在 12,150.00），其中税 0.00。 付款计划：订单确认 30% 3 | 4 |
| passed | the change asks for more credit: it is taken up before the change is applied | sales | credit for the changed order: reserved | 1.2 |
| passed | without a rule for its number the change is not applied, and the page says who can help | order.reviewer | CONFIG_NOT_ACTIVE: 没有提交 应用合同变更 服务端拒绝了该请求 配置未发布或已退役。 /args/amendment_id 公司的“合同变更”没有生效的编号规则：到设置 › 单据编号发布一条 This company has no numbering rule in force for 合同变更 (document type order_amendment); publish one in 设置 › 单据编号 代码与关联编号 代码 CONFIG_NOT_A | 1 |
| passed | an administrator drafts the rule from the catalogue's proposal; another one publishes it | administrator, administrator.2 | the page says that the next number is SCA-2026-000001 | 3 |
| passed | now the change is applied: it has its number and the order its second revision | order.reviewer | SCA-2026-000001, as the settings page said; the order is now USD 12,636.00 | 1.7 |
| passed | the sales contract of the changed order is made under the order's own number | sales | 销售合同（S/C） SC-2026-000001 2 沈小满 · 21:56 按 number.order 修订 1 编号 未登记 看和打印 · 服务端返回的内容 | 2.2 |

## UI-08 goods: bought, a deposit received, delivered, inspected and released

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the goods are bought from the supplier the price was reckoned with; the dearer line is named to the person who approves | purchaser, order.reviewer | 5 lines for USD 7,956.00, approved with 1 deviation acknowledged | 5.2 |
| passed | the order goes to the supplier and has its number; the supplier confirms it | purchaser | PO-2026-000001, confirmed by the supplier as YQ-1188 | 3.4 |
| passed | the change of the plan is settled, the deposit comes in and is applied to its stage | treasury | RV-202612-00001: USD 3,790.80, all of it on stage P1 | 6.6 |
| passed | the merchandiser records the delivery, the purchaser verifies it; who recorded it is offered no verification | merchandiser, purchaser | SDN-2026-000001: all 5 lines verified as delivered | 5.3 |
| passed | of the last line two pieces are bad: they wait for the inspector's decision, are mended, and inspected again | inspector | QC-2026-000001 found 2 of 300 bad; the report after the repair counts instead | 6.5 |
| passed | every other line is inspected, one dye lot to a colour, and what is good is released | inspector | 5 releases for 1560 pieces | 13.9 |

## UI-09 handed back: the task taken over is a person's; it is handed back

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the stop has ended: the task is a person's, and its trail says who took it and why | sales | 控制模式：人工，控制纪元 0。 恢复… 交还 AI…  | 0.8 |
| passed | it is handed back to the AI, again with a stop between | sales | stopping; the clerk ends the stop | 0.8 |
| passed | the task of the order is done when the order is in force, and by the server's own check | sales | 目标达成 system:tsk.clerk（系统） 于 21:55 核验（任务版本 5，评估方 trd.goal_readiness.v1） 已发生的动作 任务对业务对象实际发出的命令及其 | 0.8 |

## UI-08 shipped: packed, booked, its papers issued, released and shipped

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a shipment is prepared of all that may leave, packed and booked | merchandiser | SH-2026-000001: 1560 pieces in 26 cartons on SYNTHETIC STAR 001W | 5.9 |
| passed | invoice and packing list are drafted; the page says what is lacking until both are there; both are issued | documents | CI-2026-000001 and PL-2026-000001, issued without a difference | 4.3 |
| passed | the release is refused while compliance has not judged the changed order; it cannot be shipped | documents, merchandiser | blocked for trade compliance alone; payment, quality and delivery have passed | 1.5 |
| passed | compliance clears the changed order, the release is granted and the goods leave | compliance, documents, merchandiser | the shipment is confirmed; nothing of the order is left to ship | 4.1 |

## UI-08 settled: declared to customs, settled with the customer, paid and closed

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the declaration is prepared from the lot and has our number when it is confirmed; customs' own number comes with its answer | documents | DEC-2026-000001 (ours), 310120260000012345 (customs'), released | 5.9 |
| passed | the customer's statement is made of what was shipped; the deposit has moved to it | treasury | ARS-202612-00001: USD 12,636.00, USD 3,790.80 of it from the deposit, USD 8,845.20 open | 1.4 |
| passed | the rest comes in and is applied to the statement by its number: nothing is open | treasury | USD 8,845.20 applied to ARS-202612-00001: nothing open | 3.3 |
| passed | the order is closed as delivered in full, and can be changed no more | merchandiser | closed; no change is offered any more | 1.5 |

## UI-08 letter: an order payable by letter of credit: recorded, compared, accepted by another person

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the letter is entered from the bank's text with an amount that is not the order's: the comparison says so | documents | 要改证：信用证的金额不够（信用证：USD 4,600.00；订单：USD 4,700.00；还差 USD 100.00） | 3.3 |
| passed | corrected to what the bank wrote, it differs in nothing; it is accepted only after its review and by another person | documents, documents.2, credit.manager | USD 4,700.00: accepted, and the order's account shows it | 5.7 |

## printed: printed documents against the ones the server keeps

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the quotation | sales | 1009 characters, 2d6bbc12de17…: page, sheet and server alike | 0.4 |
| passed | the sales contract of the changed order | sales | 1433 characters, 3af48d81196c…: page, sheet and server alike | 0.5 |
| passed | the commercial invoice, in both languages | documents | 1479 characters, 3e7ee69ccfd3…; 1040 characters, 385af9d37723…: page, sheet and server alike | 0.4 |
| passed | the packing list, in both languages | documents | 1205 characters, 07e07c865246…; 858 characters, a2e2ee22066d…: page, sheet and server alike | 0.4 |
| passed | to the printer goes the sheet alone, without the workbench around it | documents | 186 texts, all of them on the sheet | 0 |
| NOT EXECUTED | the purchase order on paper | purchaser | the server renders and keeps no purchase order (no document under /pur), and the workbench has no page to print one |  |
| passed | the purchase order on its page, line by line | purchaser | PO-2026-000001: 5 lines with quantities, days and amounts as the server has them | 0.9 |

## S7-11: formal numbers: shown, never typed, and each one accounted for

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | every number the documents were given is in the register, for the document that shows it | administrator | INQ-2026-000001, INQ-2026-000002, INQ-2026-000003, QT-2026-000001, QT-2026-000002, QT-2026-000003, SC-2026-000001, SC-2026-000002, SCA-2026-000001, PO-2026-000001, RV-202612-00001, SH-2026-000001, CI-2026-000001, PL-2026-000001, DEC-2026-000001, ARS-202612-00001 | 5.8 |
| passed | a number nobody took is said to be nobody's | administrator | 没有人发过“QT-2026-999999”这个号。号码要写全，大小写和 | 0.3 |
| passed | the settings page counts on from the last number given | administrator | 报价: next QT-2026-000004; 出运单: next SH-2026-000002; 合同变更: next SCA-2026-000002 | 1.1 |
| passed | an order that was never put in force has no number, and its page says when it would have one | sales | 尚未编号（生效或生成销售合同时取号） | 0.5 |
| passed | no form that was sent asked anybody to write one of our numbers |  | 500 boxes to write in, 262 of them different, in the forms sent so far; none of them for a number of our own | 0 |

## permission: who may do what

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | PTY: “停用” is for administrator, not for sales | sales | offered to administrator; the page of sales has no such button | 0.9 |
| passed | CAT: “停用” is for administrator, not for sales | sales | offered to administrator; the page of sales has no such button | 0.8 |
| passed | INQ: “关闭或取消” is for sales, not for inspector | inspector | offered to sales; the page of inspector has no such button | 0.8 |
| passed | SUP: “撤回” is for purchaser, not for inspector | inspector | offered to purchaser; the page of inspector has no such button | 0.8 |
| passed | CST: “撤回这个修订” is for costing, not for inspector | inspector | offered to costing; the page of inspector has no such button | 0.8 |
| passed | TRD quotation: “撤销这次批准” is for quote.reviewer, not for inspector | inspector | offered to quote.reviewer; the page of inspector has no such button | 0.9 |
| passed | TRD order: “取消订单” is for sales, not for inspector | inspector | offered to sales; the page of inspector has no such button | 1 |
| passed | EVD: “筛查” is for compliance, not for sales | sales | offered to compliance; the page of sales has no such button | 0.8 |
| passed | PUR: “取消这张采购订单” is for purchaser, not for sales | sales | offered to purchaser; the page of sales has no such button | 0.9 |
| passed | FUL: “更正订舱” is for merchandiser, not for treasury | treasury | offered to merchandiser; the page of treasury has no such button | 0.9 |
| passed | STL: “登记结汇” is for treasury, not for sales | sales | offered to treasury; the page of sales has no such button | 0.8 |
| passed | CNX: “登记海关的结果” is for documents, not for sales | sales | offered to documents; the page of sales has no such button | 0.8 |
| passed | TSK: “新建任务” is for sales, not for inspector | inspector | offered to sales; the page of inspector has no such button | 0.8 |
| passed | CRM: “建立商机” is for sales, not for inspector | inspector | offered to sales; the page of inspector has no such button | 0.7 |
| passed | CLM: “开立索赔” is for merchandiser, not for treasury | treasury | offered to merchandiser; the page of treasury has no such button | 0.7 |
| passed | STK: “登记入库” is for purchaser, not for sales | sales | offered to purchaser; the page of sales has no such button | 0.7 |
| passed | POL: “退役这份规则” is for administrator, not for sales | sales | offered to administrator; the page of sales has no such button | 0.7 |
| passed | a permission taken away while the form is open stops the command; what was typed stays, and goes through when it is given back | sales | refused with its reference number, the words still in the box, and stored once the permission was back | 1.2 |
| passed | an account that is ended reads nothing more with the token it still has | sales.2 | 户回复 报价单号 客户 客户询价 读取于 21:58:04 服务端拒绝：当前账号没有此权限 当前账号没有这项权限。 / 代码与关联编号 代码 PERMISSION_ | 0.8 |

## lost: answers that are lost, commands sent twice, two people on one object

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the answer is lost after the server has done it: the page asks and says that it is done | sales | 已提交 添加联系人。状态 draft，版本 1（这是同一请求此前已提交的结果） | 1.3 |
| passed | the answer and the question are lost: the page says it does not know, and learns it when the line is back | sales | unknown, never sent again; asked once the line was back: done | 1.3 |
| passed | the request never arrived: the page finds out that nothing was done, and sends it again as it was | sales | nothing was done, said so; sent again as it was: done once | 1.3 |
| passed | the same request reaches the server twice: it is done once, and the page says it was done before | sales | 已提交 添加联系人。状态 draft，版本 1（这是同一请求此前已提交的结果） | 1.3 |
| passed | the button is pressed twice in a hurry: one command goes out | sales | one command for two presses | 1.3 |
| passed | two people change the same quotation: the second is told, keeps what was typed, reads again and sends it | sales.2 | refused, nothing overwritten; after reading again the second one's words went in: two changes in all | 2.4 |

## UI-09 ended: the task is the AI's again, and is called off

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | handed back, the task is in the AI's hands again; a person calls it off | sales | both changes of hands stand in the trail with who and why; it is being called off | 1.6 |
| NOT EXECUTED | what the AI itself does in its task | sales | needs a model service and the agent runner (brant-worker -agent); this run has neither, so no draft of an AI, no call and no cost was seen |  |

## others: one object of each kind of work no journey is about, for the pages part

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a lead and what may come of it: written through the API | sales | written | 0 |
| passed | the customer's own number of a product: written through the API | sales | written | 0 |
| passed | cartons that were measured: written through the API | costing | written | 0 |
| passed | a claim of the customer: written through the API | sales | written | 0.1 |
| passed | a cost of the bank: written through the API | credit.officer | written | 0.1 |
| passed | dollars sold forward: written through the API | treasury | written | 0 |
| passed | a credit insurance and a limit for the customer: written through the API | credit.officer | written | 0 |
| passed | a statement of the bank: written through the API | treasury | written | 0 |
| passed | an invoice of the supplier for the tax: written through the API | tax | written | 0.1 |
| passed | money owed since before the move: written through the API | treasury | written | 0 |
| passed | a licence to export: written through the API | documents | written | 0 |
| passed | goods of our own, taken in: written through the API | purchaser | written | 0 |

## pages: every page of the menu

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the list of customers stays while the bar of tabs scrolls, and goes when its box is moved | sales | stayed; gone once the box stood elsewhere | 0.6 |
| passed | 工作台 /workbench |  | 414 texts legible in two themes, 31 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 任务 /tasks |  | 230 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 待我审批 /approvals |  | 142 texts legible in two themes, 3 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.5 |
| passed | 邮件 /mail |  | 182 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 线索与商机 /leads |  | 214 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 客户询价 /rfqs |  | 222 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 报价 /quotes |  | 278 texts legible in two themes, 27 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | 客户回复 /customer-responses |  | 234 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 销售订单 /orders |  | 270 texts legible in two themes, 24 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 售后索赔 /claims |  | 216 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | 供应比价 /supplier-rfqs |  | 238 texts legible in two themes, 21 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 条款与物流报盘 /supply-terms |  | 186 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 核价 /costing |  | 240 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 1 |
| passed | 成本 BOM /cost-boms |  | 208 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 采购 /purchasing |  | 228 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 1 |
| passed | 供需分配 /allocations |  | 186 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 供应商交货 /supplier-deliveries |  | 218 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 委外加工 /subcontracting |  | 192 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 库存 /stock |  | 208 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | 集团内交易 /intercompany |  | 220 texts legible in two themes, 20 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 检验与放行 /inspections |  | 414 texts legible in two themes, 54 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.1 |
| passed | 出运 /shipments |  | 246 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 五重放行台 /release-desk |  | 131 texts legible in two themes, 4 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.5 |
| passed | 出运单证 /shipment-documents |  | 216 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 贸易合规 /compliance |  | 296 texts legible in two themes, 28 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 出口许可 /export-licenses |  | 244 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 报关 /declarations |  | 216 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 退税与进项发票 /tax-refunds |  | 276 texts legible in two themes, 23 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 收款与核销 /funds |  | 304 texts legible in two themes, 23 stops for the keyboard, as wide as the window at 1600 and 390 px | 1 |
| passed | 银行对账单 /bank-statements |  | 224 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | 客户信用 /credit |  | 214 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 信用保险 /credit-insurance |  | 202 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | 信用证与托收 /letters-of-credit |  | 228 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 费用与应付 /charges |  | 250 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | 对账结算 /settlements |  | 228 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 总账凭证 /ledger-exports |  | 186 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 订单损益 /order-results |  | 220 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 毛利与账龄 /margin-aging |  | 135 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.5 |
| passed | 往来方 /parties |  | 246 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 货品 /skus |  | 270 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 款式与样衣 /styles |  | 198 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | 来源与文件 /sources |  | 428 texts legible in two themes, 31 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 单据编号 /numbering |  | 816 texts legible in two themes, 35 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 基础配置 /configs |  | 322 texts legible in two themes, 28 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | 插件与模块 /plugins |  | 226 texts legible in two themes, 6 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 建账导入 /move-in |  | 182 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px; its 8 tabs too | 2.1 |
| passed | 账号与授权 /access |  | 750 texts legible in two themes, 86 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.5 |
| passed | 审计 /audit |  | 1814 texts legible in two themes, 212 stops for the keyboard, as wide as the window at 1600 and 390 px | 3.7 |
| passed | 按编号查看 /lookup |  | 150 texts legible in two themes, 3 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.5 |

## objects: every page of an object

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | /rfqs/:id |  | 346 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /rfqs/:id/sourcing |  | 508 texts legible in two themes, 33 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /supplier-offers/:id |  | 404 texts legible in two themes, 39 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| NOT EXECUTED | /supply-terms/purchase/:id/edit |  | the only addresses met, /supply-terms/purchase/terms.0751a19f1c63/edit, are of something that was begun or named and is not made |  |
| NOT EXECUTED | /supply-terms/purchase/:id |  | the only addresses met, /supply-terms/purchase/terms.0751a19f1c63, are of something that was begun or named and is not made |  |
| passed | /costing/measurements/:id |  | 202 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /quotes/:id |  | 768 texts legible in two themes, 41 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /quotes/:id/edit |  | 172 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /customer-responses/:id |  | 238 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /orders/:id |  | 564 texts legible in two themes, 28 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /orders/:id/clearance |  | 352 texts legible in two themes, 26 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /orders/:id/print/:revision/:kind |  | 342 texts legible in two themes, 8 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /quotes/:id/print/:revision |  | 298 texts legible in two themes, 8 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /shipment-documents/:id/print/:kind/:version |  | 578 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /parties/:id |  | 440 texts legible in two themes, 30 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /skus/code-mappings/:id |  | 186 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /skus/:id |  | 190 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /skus/declaration-profiles/:id |  | 234 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /tasks/delegations/:id |  | 258 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /tasks/:id |  | 248 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /leads/opportunities/:id |  | 198 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /leads/:id |  | 178 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /access/accounts/:id |  | 648 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /access/roles/:id |  | 686 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /numbering/:id |  | 318 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.5 |
| passed | /configs/:kind |  | 186 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /configs/:kind/:id |  | 294 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /sources/files/:id |  | 182 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /sources/:id |  | 180 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /stock/movements/:id |  | 228 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /stock/balances/:sku/:location/:batch/:custody |  | 184 texts legible in two themes, 8 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /claims/:id |  | 214 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /purchasing/commitments/:id |  | 542 texts legible in two themes, 37 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /purchasing/drafts/:id |  | 482 texts legible in two themes, 23 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /purchasing/orders/:id |  | 310 texts legible in two themes, 26 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /supplier-deliveries/:id |  | 306 texts legible in two themes, 24 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /inspections/releases/:id |  | 290 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /inspections/subjects/:kind/:id/:line |  | 298 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /inspections/:id |  | 358 texts legible in two themes, 20 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipment-documents/:id |  | 348 texts legible in two themes, 31 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipments/releases/:id |  | 898 texts legible in two themes, 38 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /shipments/orders/:id |  | 268 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipments/lots/:id |  | 368 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /shipments/:id |  | 932 texts legible in two themes, 64 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /settlements/statements/:id |  | 596 texts legible in two themes, 38 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /settlements/receivables/:id |  | 336 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /settlements/opening/:id |  | 240 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /settlements/orders/:id |  | 290 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /funds/applications/:id |  | 222 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /funds/order-accounts/:id |  | 454 texts legible in two themes, 21 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /funds/forwards/:id |  | 210 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /funds/:id |  | 352 texts legible in two themes, 23 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /bank-statements/:id |  | 130 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.5 |
| passed | /charges/:id |  | 284 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /declarations/:id |  | 748 texts legible in two themes, 33 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /declarations/:id/print/:version |  | 362 texts legible in two themes, 6 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /compliance/checks/:id |  | 500 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /compliance/regulations/:id |  | 218 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /compliance/programme-lists/:id |  | 226 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /compliance/parties/:id |  | 218 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /compliance/lists/:id |  | 216 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /compliance/programmes/:id |  | 224 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /export-licenses/:id |  | 296 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /tax-refunds/invoices/:id |  | 326 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /credit/customers/:id |  | 316 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /credit/requests/:id |  | 264 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /credit/reservations/:id |  | 246 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /credit-insurance/policies/:id |  | 248 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /credit-insurance/limits/:id |  | 250 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /letters-of-credit/:id |  | 422 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /order-results/:id |  | 470 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /costing/contexts/:id |  | 370 texts legible in two themes, 30 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /costing/scenarios/:id |  | 874 texts legible in two themes, 26 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /costing/snapshots/:id |  | 820 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /cost-boms/:id |  | 298 texts legible in two themes, 8 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /styles/:id |  | 442 texts legible in two themes, 44 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.6 |
| passed | /sample-approvals/:id |  | 204 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 1 |
| NOT EXECUTED | /rfqs/:id/offers/:offer |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /supply-terms/logistics/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /tasks/requests/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /mail/messages/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /mail/outgoing/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /subcontracting/plans/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /subcontracting/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /stock/reservations/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /purchasing/changes/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /allocations/reviews/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /shipments/reviews/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /shipments/consolidations/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /settlements/credit-notes/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /ledger-exports/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /charges/payables/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /charges/adjustments/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /declarations/bundles/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /declarations/certificates/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /tax-refunds/cases/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /tax-refunds/openings/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /credit/decisions/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /intercompany/orders/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /intercompany/agreements/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /intercompany/settlements/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /intercompany/margins/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /intercompany/companies/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /intercompany/messages/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /credit-insurance/declarations/:id |  | the journeys make no object of this kind |  |
| NOT EXECUTED | /letters-of-credit/presentations/:id |  | the journeys make no object of this kind |  |
| passed | what is said not to be made is not |  | 31 kinds of object, each NOT EXECUTED above | 0 |

## proofs: each kind of check, with a fault put there on purpose

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a second h1 | sales | found: it has 2 h1: <h1> 报价审核与版本, <h1> Zweite | 0.7 |
| passed | a box without a label | sales | found: a box without a label: <input> nur ein Platzhalter | 0.7 |
| passed | a button without a word | sales | found: a button that says nothing: <button type="button" style="width:20px;height:20px"></button> | 0.7 |
| passed | a table wider than the window at 390 px | sales | found: 390 px: the document is 700 px wide in a window of 390 | 0.7 |
| passed | a text too faint to read | sales | found: dark: 3.45 to 1, #5b6b90 on #0c1427: <p> zu blass | 0.7 |
| passed | something only a mouse can press | sales | found: only a mouse can press <div> nur mit der Maus | 0.7 |
| passed | a button the Tab key passes by | sales | found: Tab does not come to <button> übersprungen | 0.7 |
| passed | a focus nobody can see | sales | found: the focus cannot be seen on <button> unsichtbar | 0.7 |
| passed | an error in the console and a request the server refuses | sales | found: what is wrong: "sales: ein Fehler der Seite; sales: GET /api/brant/v1/trd/quotes/q.none: 401 UNAUTHENTICATED", not "" | 0.5 |
| passed | one digit on the printed quotation that the server did not write | sales | found: the sheet for the printer: they part at character 918 of 1009: the page has "d until: 2027-01-20 18:01 (Asia/Shanghai)\n\nPrice", the server "d until: 2027-01-20 18:00 (Asia/Shanghai)\n\nPrice" | 0.4 |
| passed | one byte of the stored quotation changed on its way to the browser: the page itself shows nothing of it | sales | 价单 QT-2026-000001 q.a1bda6ab2f13 QT-2026-000001 打印 内容和服务端存的 SHA-256 对不上：这不是存下来的那一份，所以不显示，也不能打印。 服务端存的 2d6bbc12de17ccc8b4737b9b2 | 0.4 |
| passed | a command offered to somebody who may not give it | inspector | found: inspector may not do it and is offered “撤销这次批准…” on /quotes/q.3d9feaf7e07a | 0.9 |
| passed | a queue asked for something that does not wait in it | quote.reviewer | found: the quotation in force waits for a review: false, not true | 0.3 |
| passed | a person who may do it, taken for one who may not (this one the server does) | sales | found: quote.metadata.update was answered 200 updated: , not refused with PERMISSION_DENIED | 0.9 |
| passed | a command sent anew after its answer was lost, as a blind page would (this one the server does twice) | sales | found: contacts of that name: 2, not 1 | 1.7 |

## outside: what needs somebody else's service

| | check | who | what was seen | s |
|---|---|---|---|---|
| NOT EXECUTED | a letter that comes in or goes out by mail |  | needs a mail provider and its key; the pages of the mail were looked at empty |  |
| NOT EXECUTED | signing in with the company's own identity provider |  | needs one; people signed in at the development provider of this repository (scripts/dev-oidc.mjs), which asks no password |  |

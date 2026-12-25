# Browser regression of the workbench: passed

- 2026-12-25T10:41:25.882Z to 2026-12-25T10:55:07.400Z, 822 seconds
- web commit: 59ad7c9201a72a1dec24f5bff2fbfa036ec9c565
- backend checkout: fa16fc83acc6e7d9af94004ec62f04191e1516e2
- brant-api: brant-api devel, commit fa16fc83acc6e7d9af94004ec62f04191e1516e2 2026-12-25T10:40:08Z
- contract the web was made for: a3ebbd022d0481d75457717da157b578fca4ef5d847d587cf70be7a39c1a5b36, the one of the backend checkout
- Chromium: 159.0.8154.6
- Node: 24.23.0
- 404 passed, 0 failed, 4 NOT EXECUTED (4 of them by plan: this run has no way to do them, or its journeys make no such object)
- Synthetic data: every company, person and figure is made up. The people sign in at the development identity provider.

## start: the installation, its people and its master data

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | one person for each role is let in with brant-admin |  | 22 people of 15 roles | 1.7 |
| passed | the master data no journey is about is written through the API | administrator | 25 numbering rules (order_amendment left out), 2 suppliers, a forwarder, a customer, 6 SKUs | 1.8 |

## UI-02: a new customer, a contact, a SKU

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a letter of the customer is registered as a source | sales | the page shows the number of the source | 1.4 |
| passed | a customer is entered with an address and a contact | sales | 角色 客户 已确认修订 未确认过 | 2.1 |
| passed | the clerk who entered the customer may not confirm it: the page does not offer it | sales | no button to confirm | 0.4 |
| passed | another person confirms the customer and the contact | administrator | {"角色":"客户","已确认修订":"1"} | 2.3 |
| passed | the conditions of trade are drafted by sales and published by an administrator | sales, administrator | the conditions are active | 2.3 |
| passed | compliance screens the customer | compliance | no hit in the list in force | 1.5 |
| passed | a new size of the style is entered as a SKU and confirmed by another person | purchaser, administrator | ST01.red.L 女式针织T恤 红 L | 2.4 |

## goods: the goods of the trade

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the style, its materials, its samples and the declaration profiles are written through the API | merchandiser | style ST01 with 5 colour and size cells, its cost BOM, 5 samples approved, 7 declaration profiles | 0.5 |

## UI-03: an inquiry from a text and from a workbook

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the letter is pasted and the inquiry opened from it | sales | the letter stands beside the draft; the page says that the number is given when the demand is confirmed | 2.5 |
| passed | a line without its quantity and an open question keep the demand from being confirmed | sales | the page says: 还有 1 个问题没有勾上“已经问清”；L2 还缺数量。 | 2.1 |
| passed | the question is answered, the quantity stated, and the demand confirmed: the inquiry has its number | sales | INQ-2026-000001; 5 lines, 1500 pcs | 4.3 |
| passed | a workbook of the customer is uploaded and its lines read into a second inquiry | sales | line 1 as the file says it; of line 2 the page says: 文件第 3 行：货品里没有“NOT.KNOWN”，SKU 留空; 文件第 3 行：数量“many”要写成 1200 或 12.5 这样的数，最大 1000000，留空 | 2 |
| passed | the line nobody can say anything of is taken out, and the demand confirmed | sales | INQ-2026-000002 | 0.6 |
| passed | a third inquiry is confirmed: the order that will be refused begins | sales | INQ-2026-000003 | 2.8 |

## UI-01: the workbench shows each step's work to whoever can do it, and no longer when it is done

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the inquiry waits in "待补询价" | inspector, sales | sales sees it among 1; inspector is not shown the queue | 1.4 |
| passed | the inquiry has left "待补询价" once it is done | sales | gone; 0 left there | 0.4 |
| passed | the confirmed inquiry waits in "待核价" | costing | costing sees it among 1 | 1 |
| passed | the inquiry that has its quotation has left "待核价" once it is done | costing | gone; 0 left there | 1 |
| passed | the quotation waits in "待报价审核" | sales, quote.reviewer | quote.reviewer sees it among 1; sales is not shown the queue | 0.8 |
| passed | the quotation has left "待报价审核" once it is done | quote.reviewer | gone; 0 left there | 0.4 |
| passed | the customer's acceptance waits in "待确认核实" | inspector, sales.2 | sales.2 sees it among 1; inspector is not shown the queue | 1.3 |
| passed | the customer's acceptance has left "待确认核实" once it is done | sales.2 | gone; 0 left there | 0.4 |
| passed | the order waits in "待订单审核" | sales, order.reviewer | order.reviewer sees it among 1; sales is not shown the queue | 0.7 |
| passed | the order has left "待订单审核" once it is done | order.reviewer | gone; 0 left there | 0.3 |
| passed | the changed plan of the order waits in "待办结的付款计划复核" | sales, treasury | treasury sees it among 1; sales is not shown the queue | 1.4 |
| passed | the changed plan of the order has left "待办结的付款计划复核" once it is done | treasury | gone; 0 left there | 0.3 |
| passed | the delivery waits in "待核实的交货" | merchandiser, purchaser | purchaser sees it among 1; merchandiser is not shown the queue | 0.8 |
| passed | the delivery has left "待核实的交货" once it is done | purchaser | gone; 0 left there | 0.3 |
| passed | the purchase order with goods to inspect waits in "等检验的采购订单" | inspector | inspector sees it among 1 | 0.4 |
| passed | the report with the bad pieces waits in "待处置的不合格品" | purchaser, inspector | inspector sees it among 1; purchaser is not shown the queue | 0.9 |
| passed | the report with the bad pieces has left "待处置的不合格品" once it is done | inspector | gone; 0 left there | 0.4 |
| passed | the purchase order with goods to inspect has left "等检验的采购订单" once it is done | inspector | gone; 0 left there | 0.4 |
| passed | the purchase order with good pieces to release waits in "检过了等放行的采购订单" | inspector | inspector sees it among 1 | 0.4 |
| passed | the purchase order with good pieces to release has left "检过了等放行的采购订单" once it is done | inspector | gone; 0 left there | 0.4 |
| passed | the letter of credit waits in "待审或待接受的信用证" | sales, credit.manager | credit.manager sees it among 1; sales is not shown the queue | 1.4 |
| passed | the letter of credit has left "待审或待接受的信用证" once it is done | credit.manager | gone; 0 left there | 0.3 |

## UI-04: two suppliers' offers side by side

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | two suppliers are asked about every line, and it is recorded how | purchaser | RFQ-2026-000001 and RFQ-2026-000002, both recorded as sent | 4.7 |
| passed | both answer: one in US dollars for every line, one in yuan and not for the largest size | purchaser | two drafts | 11 |
| passed | another person checks both offers against the letters: the writer is told that it takes somebody else | purchaser, purchaser.2 | 这份报盘的草稿你写过或改过，要由别人核实。 | 3.9 |
| passed | the comparison shows both as they were written and says what cannot be compared | purchaser | 不能直接比较 币种不同（CNY、USD） | 0.6 |
| passed | the offers for the other two inquiries are entered and checked | purchaser, purchaser.2 | two offers in force | 8.3 |

## UI-05: costing, snapshot, quotation

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | what the cost is worked out on is written down and verified by another person | costing, costing.2 | active | 5.1 |
| passed | the scenario takes the offer of the first supplier, is evaluated with the same click, and frozen | costing, costing.2 | 1500 pcs at 5.10 are USD 7,650.00 | 3.7 |
| passed | a quotation is drafted from the snapshot and frozen | sales | offered at 8.25: USD 12,375.00 | 5.3 |
| passed | the other two inquiries are costed and quoted the same way | costing, costing.2, sales | two more frozen quotations, one of them payable by letter of credit | 18.1 |

## UI-09 begun: a task for the order, and one for an AI that a person takes over

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a task is made for the inquiry and its quotation, to be worked on by people: it starts by itself | sales | made by a person, started by the task clerk; nobody claims that it is done | 2.9 |
| passed | a task for an AI does nothing without a grant; it is granted, and a person takes it over with a reason | sales | 正在停下来：人工接管 沈小满 于 18:43 请求，任务从“已创建”停下。原因：先由人核对数量 不再发出新的命令。没有在途的动作，系 | 4.5 |

## UI-06: review, a change after the approval, comparison, activation

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the quotation is submitted; who wrote it cannot approve it | sales | USD 12,375.00 看这一单 客户询价 INQ-2026-000001 核价 成本已定 报价 已有 客户回复 尚无 订单 尚无 放行 — 客户 Halden Brook Outfitters (synthetic) 单证类型 服装 报价有效期 2027/01/22 18: | 2.6 |
| passed | another person approves it | quote.reviewer | 批准有效 使报价生效 方既白 于 18:43 批准，有效期至 2027/01/14 18:00；针对 “价格与毛利在政策之内” 系统现在的判断： 可以用于使报价生效 撤 | 3.4 |
| passed | the customer bargains: a next revision at a lower price, and the approval stays with the first | sales | revision 2 waits for its own review | 3.2 |
| passed | the two revisions side by side: the prices and the amounts differ, nothing else | sales | 11 rows differ: 金额 应付 \| USD 12,375.00 \| USD 12,150.00 | 1.1 |
| passed | the second revision is reviewed for itself and put in force: now it has its number | sales, quote.reviewer, sales | QT-2026-000001 | 3 |
| passed | the approval of the first revision is history: it is shown and carries nothing any more | sales | 系统现在的判断： 不能使用 QUOTE_ACTIVE 撤回这个修订… 标签与内部备注 内部：客户看不到 没有标签。 改标签和备注… 行业规则的结论 内部：不给客户 定稿时 通 | 0.7 |
| passed | the other two quotations are reviewed and put in force | sales, quote.reviewer, sales | QT-2026-000002, QT-2026-000003 | 4.9 |

## UI-07: the customer's answer, with a condition and in full

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | an answer with a condition is recorded: it is no acceptance and nobody is offered to make it one | sales, sales.2 | ic) rs.fa163c8da06a 附条件 未核实 看这一单 客户询价 INQ-2026-000001 核价 成本已定 报价 QT-2026-000001 客户回 | 3 |
| passed | the customer accepts in full, with a number of their own order | sales | 完整接受 未核实 看这一单 客户询价 INQ-2026-000001 核价 成本已定 报价 QT-2026-000001 客户回 | 1.6 |
| passed | another person verifies it line by line | sales.2 | ac.c4f2d75ed698 合同已成立 林见鹿 于 18:43 核实；到达 18:43（核实时认定）； 成立规则 arrival / default；接受的行 L1、L2、L3、L4、L | 3.1 |
| passed | the other two quotations are accepted | sales, sales.2 | two acceptances | 4 |

## UI-08 order: the order: review, clearance, credit, activation; none twice

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the order is made from the acceptance; a second one from the same quotation is refused | sales, sales.2 | 没有提交 准备订单 系统拒绝了该请求 这份报价已经转过订单了。 /args/quote_id 报价已经转成了订单，一份报价只能转一次 The quote's full_v1 conversion slot is taken 代码与关联编号 代码 CONVERSION_SLOT_CONFLICT 关联编号 corr-01a2accc-d4a6-76d5-9a1f-322a6152ec7d HTTP  | 3.8 |
| passed | what the order holds is what the customer accepted | sales | USD 12,150.00, 3,645.00 at the order and 8,505.00 after shipment | 0.5 |
| passed | it is submitted and approved by a reviewer; compliance has not cleared it, so it cannot be put in force | sales, order.reviewer | 还不能 TRADE_COMPLIANCE_NOT_CLEAR /args/order_id 贸易合规尚未放行：合规岗需要先完成这张订单的贸易合规评估。 查看或办理贸易合规与信用放行 | 4 |
| passed | compliance evaluates and clears it; then credit is what is missing | compliance, sales | 还不能 CREDIT_RESERVATION_REQUIRED /args/order_id 还没有信用占用：需要先为这张订单申请信用占用。 查看或办理贸易合规与信用放行 | 3.2 |
| passed | a credit limit is asked for; above the highest tier it takes two managers | sales, credit.manager, credit.manager.2 | after the second: published | 4.1 |
| passed | credit is taken up and the order put in force: it has its number | sales | SC-2026-000001 | 2.6 |
| passed | an order payable by letter of credit goes the same way; its limit takes one manager | sales, order.reviewer, compliance, credit.manager, sales | SC-2026-000002 | 8.3 |
| passed | a third order is refused by the reviewer, with the reason, and stays without a number | sales, order.reviewer | 审核 审核已拒绝 沈小满 于 18:44 提交；贺兰亭 于 18:44 决定 “客户的订单号和来信对不上，先问清” 取消订单… 销售合同与单证 还没有生成过单证。 销售合同的号就是订单号：先生 | 3.2 |

## UI-08 change: a change of the order, and the numbering rule it waits for (S7-11)

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the customer wants more of one size: the change is drafted, judged area by area and approved by another person | sales, order.reviewer | 不受影响 生产和工序 不受影响 检验 不受影响 装箱 不受影响 订舱 不受影响 付款计划 不受影响 变更后应付 USD 12,636.00（现在 12,150.00），其中税 0.00。 付款计划：订单确认 30% 3 | 4.9 |
| passed | the change asks for more credit: it is taken up before the change is applied | sales | credit for the changed order: reserved | 1 |
| passed | without a rule for its number the change is not applied, and the page says who can help | order.reviewer | CONFIG_NOT_ACTIVE: 没有提交 应用合同变更 系统拒绝了该请求 配置未发布或已退役。 /args/amendment_id 公司的“合同变更”没有生效的编号规则：到设置 › 单据编号发布一条 This company has no numbering rule in force for 合同变更 (document type order_amendment); publish one in 设置 › 单据编号 代码与关联编号 代码 CONFIG_NOT_AC | 0.9 |
| passed | an administrator drafts the rule from the catalogue's proposal; another one publishes it | administrator, administrator.2 | the page says that the next number is SCA-2026-000001 | 3 |
| passed | now the change is applied: it has its number and the order its second revision | order.reviewer | SCA-2026-000001, as the settings page said; the order is now USD 12,636.00 | 1.4 |
| passed | the sales contract of the changed order is made under the order's own number | sales | 销售合同（S/C） SC-2026-000001 2 沈小满 · 18:44 按 number.order 修订 1 编号 未登记 看和打印 · 系统返回的内容 | 1.5 |

## UI-08 goods: bought, a deposit received, delivered, inspected and released

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the goods are bought from the supplier the price was reckoned with; the dearer line is named to the person who approves | purchaser, order.reviewer | 5 lines for USD 7,956.00, approved with 1 deviation acknowledged | 5.3 |
| passed | its paper for the supplier is made in both languages before it goes out; the first one takes the number of the order | purchaser | PO-2026-000001, in Chinese and in English, and not yet sent | 2.2 |
| passed | the order goes to the supplier under the number on its paper; the supplier confirms it | purchaser | PO-2026-000001, confirmed by the supplier as YQ-1188 | 3 |
| passed | the change of the plan is settled, the deposit comes in and is applied to its stage | treasury | RV-202612-00001: USD 3,790.80, all of it on stage P1 | 7 |
| passed | the merchandiser records the delivery, the purchaser verifies it; who recorded it is offered no verification | merchandiser, purchaser | SDN-2026-000001: all 5 lines verified as delivered | 4.9 |
| passed | of the last line two pieces are bad: they wait for the inspector's decision, are mended, and inspected again | inspector | QC-2026-000001 found 2 of 300 bad; the report after the repair counts instead | 8.1 |
| passed | every other line is inspected, one dye lot to a colour, and what is good is released | inspector | 5 releases for 1560 pieces | 15.3 |

## UI-09 handed back: the task taken over is a person's; it is handed back

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the stop has ended: the task is a person's, and its trail says who took it and why | sales | 控制模式：人工，控制纪元 0。 恢复… 交还 AI…  | 1.5 |
| passed | it is handed back to the AI, again with a stop between | sales | stopping; the clerk ends the stop | 0.8 |
| passed | the task of the order is done when the order is in force, and by the server's own check | sales | 目标达成 system:tsk.clerk（系统） 于 18:44 核验（任务版本 5，评估方 trd.goal_readiness.v1） 已发生的动作 任务对业务对象实际发出的命令及其 | 0.8 |

## UI-08 shipped: packed, booked, its papers issued, released and shipped

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a shipment is prepared of all that may leave, packed and booked | merchandiser | SH-2026-000001: 1560 pieces in 26 cartons on SYNTHETIC STAR 001W | 7.9 |
| passed | invoice and packing list are drafted; the page says what is lacking until both are there; both are issued | documents | CI-2026-000001 and PL-2026-000001, issued without a difference | 5.5 |
| passed | the release is refused while compliance has not judged the changed order; it cannot be shipped | documents, merchandiser | blocked for trade compliance alone; payment, quality and delivery have passed | 1.8 |
| passed | compliance clears the changed order, the release is granted and the goods leave | compliance, documents, merchandiser | the shipment is confirmed; nothing of the order is left to ship | 5.6 |

## UI-08 settled: declared to customs, settled with the customer, paid and closed

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the declaration is prepared from the lot and has our number when it is confirmed; customs' own number comes with its answer | documents | DEC-2026-000001 (ours), 310120260000012345 (customs'), released | 9.1 |
| passed | the customer's statement is made of what was shipped; the deposit has moved to it | treasury | ARS-202612-00001: USD 12,636.00, USD 3,790.80 of it from the deposit, USD 8,845.20 open | 2.9 |
| passed | the rest comes in and is applied to the statement by its number: nothing is open | treasury | USD 8,845.20 applied to ARS-202612-00001: nothing open | 4 |
| passed | the order is closed as delivered in full, and can be changed no more | merchandiser | closed; no change is offered any more | 2.6 |

## UI-08 letter: an order payable by letter of credit: recorded, compared, accepted by another person

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the letter is entered from the bank's text with an amount that is not the order's: the comparison says so | documents | 要改证：信用证的金额不够（信用证：USD 4,600.00；订单：USD 4,700.00；还差 USD 100.00） | 6.2 |
| passed | corrected to what the bank wrote, it differs in nothing; it is accepted only after its review and by another person | documents, documents.2, credit.manager | USD 4,700.00: accepted, and the order's account shows it | 8.1 |

## printed: printed documents against the ones the server keeps

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the quotation | sales | 1009 characters, 21786e19cfa6…: page, sheet and server alike | 1.1 |
| passed | the sales contract of the changed order | sales | 1433 characters, ad91f9a5f56e…: page, sheet and server alike | 0.5 |
| passed | the commercial invoice, in both languages | documents | 1479 characters, 495853a42645…; 1040 characters, 203ad1ab6454…: page, sheet and server alike | 1.4 |
| passed | the packing list, in both languages | documents | 1205 characters, 49c146717957…; 858 characters, 002b32b809be…: page, sheet and server alike | 0.5 |
| passed | to the printer goes the sheet alone, without the workbench around it | documents | 186 texts, all of them on the sheet | 0 |
| passed | the purchase order in Chinese: every figure, day and number of the record, and nothing of the customer | purchaser | PO-2026-000001, 5 lines, USD 7,956.00; 844 characters, a4ee209fdff6…: page, sheet and server alike | 1.2 |
| passed | the purchase order in English: every figure, day and number of the record, and nothing of the customer | purchaser | PO-2026-000001, 5 lines, USD 7,956.00; 1109 characters, 460b80a27a6e…: page, sheet and server alike | 0.5 |
| passed | the purchase order on its page, line by line | purchaser | PO-2026-000001: 5 lines with quantities, days and amounts as the server has them | 1.1 |

## S7-11: formal numbers: shown, never typed, and each one accounted for

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | every number the documents were given is in the register, for the document that shows it | administrator | INQ-2026-000001, INQ-2026-000002, INQ-2026-000003, QT-2026-000001, QT-2026-000002, QT-2026-000003, SC-2026-000001, SC-2026-000002, SCA-2026-000001, PO-2026-000001, RV-202612-00001, SH-2026-000001, CI-2026-000001, PL-2026-000001, DEC-2026-000001, ARS-202612-00001 | 6.5 |
| passed | a number nobody took is said to be nobody's | administrator | 没有人发过“QT-2026-999999”这个号。号码要写全，大小写和 | 0.4 |
| passed | the settings page counts on from the last number given | administrator | 报价: next QT-2026-000004; 出运单: next SH-2026-000002; 合同变更: next SCA-2026-000002 | 1.1 |
| passed | an order that was never put in force has no number, and its page says when it would have one | sales | 尚未编号（生效或生成销售合同时取号） | 1.2 |
| passed | no form that was sent asked anybody to write one of our numbers |  | 500 boxes to write in, 262 of them different, in the forms sent so far; none of them for a number of our own | 0 |

## lost: answers that are lost, commands sent twice, two people on one object

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the answer is lost after the server has done it: the page asks and says that it is done | sales | 已完成 添加联系人。（这是同一请求此前已提交的结果） | 2.1 |
| passed | the answer and the question are lost: the page says it does not know, and learns it when the line is back | sales | unknown, never sent again; asked once the line was back: done | 1.4 |
| passed | the request never arrived: the page finds out that nothing was done, and sends it again as it was | sales | nothing was done, said so; sent again as it was: done once | 1.4 |
| passed | the same request reaches the server twice: it is done once, and the page says it was done before | sales | 已完成 添加联系人。（这是同一请求此前已提交的结果） | 1.3 |
| passed | the button is pressed twice in a hurry: one command goes out | sales | one command for two presses | 1.3 |
| passed | two people change the same quotation: the second is told, keeps what was typed, reads again and sends it | sales.2 | refused, nothing overwritten; after reading again the second one's words went in: two changes in all | 3 |

## UI-09 ended: the task is the AI's again, and is called off

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | handed back, the task is in the AI's hands again; a person calls it off | sales | both changes of hands stand in the trail with who and why; it is being called off | 2.2 |
| NOT EXECUTED | what the AI itself does in its task | sales | needs a model service and the agent runner (brant-worker -agent); this run has neither, so no draft of an AI, no call and no cost was seen |  |

## ground: what the journeys below stand on

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the configurations they need are written through the API | administrator | payment on open account, kilograms and cubic metres, freight and its tax, a container, an account in yuan, two rates, the accounts of the ledger | 0.3 |
| passed | a third customer, who buys on open account, is written through the API | sales | Cedarholm Stores (synthetic): confirmed, screened, 60 days after shipment, without a credit limit | 0.1 |
| passed | the office that pays taxes back is written through the API | purchaser | 合成税务机关: a party that pays | 0 |

## supply: purchase terms from an offer, and a forwarder's offer for a route

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the dearer supplier writes again: its new price stands in a draft of its offer, and the comparison keeps the checked one | purchaser | 35.90 CNY for every line in the draft; the comparison still says 36.80, which was checked | 4.2 |
| passed | purchase terms are made of the offer in force, with the price agreed since; the writer cannot publish them, another purchaser does | purchaser, purchaser.2 | 1.36 USD instead of the offer's 1.40, in force for a year; the offer it came from is named | 4.4 |
| passed | a revision of the terms is begun: what is in force stays so until the next one is published | purchaser | revision 1 stays in force; the draft of revision 2 says 1.45 | 1.6 |
| passed | the forwarder's offer for the route is entered and found right by another purchaser | purchaser, purchaser.2 | freight.main 运费 我们（卖方） 一口价 860.00 USD 按数量 L1 出口零税率（合成） purchase.freight  | 4.6 |

## insured: a customer on open account: insured, given credit, and one order above it

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the policy and the buyer's limit are entered from the insurer's papers; the page says that the insurer was not asked | credit.officer | SYN-INS-2026-1; USD 20,000.00 for Cedarholm Stores (synthetic), 90 days at most | 4.6 |
| passed | credit is asked for against the insurer's limit, not above it, and given by two managers | sales, credit.manager, credit.manager.2 | edit.manager · 2026/12/25 18:47:14 信用保险 去信用保险登记 现在的额度靠 买方限额 SYN-LIM-1 有效 保险单 SYN-INS-2026-1 有效 保险公司批了 USD 20, | 3.8 |
| passed | two orders of the customer, the first bought and partly packed: written through the API | sales | 3000 bags ordered and bought, 1800 of them delivered, inspected and packed; 4000 pairs of socks ordered, waiting for credit | 1.8 |
| passed | the second order is above what is left: the server opens a credit decision instead of taking up credit | sales | USD 4,200.00 asked for, USD 7,050.00 of USD 8,000.00 taken: USD 3,250.00 too much | 1.3 |
| passed | a credit manager lets it go with a reason; the credit is taken up and the order put in force | credit.manager, sales | released; SC-2026-000004 is in force | 2.5 |

## changed: an order cut after its goods were bought and packed: purchase and shipment put right

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the customer takes less: the order is changed, and the server lists the purchase and the shipment made for more | sales, order.reviewer, system | revision 2 of the order; one review for the purchase, one for the shipment | 6.9 |
| passed | the purchase order is cut as well: asked for by purchasing, approved by another person, applied under its own number | purchaser, order.reviewer | POA-2026-000001; noted at the approval: nothing | 4.4 |
| passed | the review of the purchase is settled: both items by the change that was applied | purchaser | both items by POA-2026-000001 | 0.9 |
| passed | the shipment made for the old order is cancelled, another is prepared and packed, and the review says which took its place | merchandiser | 1800 bags on the new shipment; the old one is cancelled | 5 |

## container: two shipments of one customer in one container, and its cost shared

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the goods of the second order are bought, delivered and packed: written through the API | purchaser | 4000 pairs in shipment SH-2026-000004 | 0.6 |
| passed | both shipments are put in one container, and it is loaded: number and seal, a number copied wrong is told before it is sent | merchandiser |  这个柜能装 28 用了 9.43% 21000 用了 2.33% 装柜 柜号 · 铅封号 SYNU2612317 · SYN88120 装好的时间 2026/12/25 18:46:00 依据 src.82206eeded62 登记 陆之遥merchan | 3.6 |
| passed | both shipments are let go and leave, and the customer's debt is stated: written through the API | documents | both confirmed, with invoices, packing lists and the customer's statements | 0.9 |
| passed | the server lists both for the insurer: one is declared and its number corrected, the other is dismissed by another person with the reason | credit.officer, credit.manager | USD 4,230.00 declared under SYN-DEC-01, first written as SYN-DEC-10; the other one dismissed | 5.4 |
| passed | the forwarder's bill is entered, confirmed by treasury and shared by the volume measured at the loading | credit.officer, treasury | CHG-202612-00001: 240.00 USD shared 130.91 to 109.09, by 1.44 and 1.2 cubic metres | 7 |

## withdrawn: the insurer takes a buyer's limit back, and approves a smaller one

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a credit manager enters that the limit is withdrawn from today; what was approved stays readable, and the customer's credit says that goods on credit cannot leave | credit.officer, credit.manager | 这份限额保险公司已终止 这个客户赊销的货现在不能出运。 现在的额度靠 买方限额 SYN- | 4.2 |
| passed | a smaller limit is approved anew: the same limit stands again, on the new figure | credit.officer | SYN-LIM-2 买方限额 SYN-LIM-2 · Cedarholm Stores (synthetic) limit.5c567a429387 有效 客户 Cedarholm Stores (synthetic) 批复的限额 USD 15,000.00 | 2.1 |

## claims: a claim of the customer, its remedy and the credit note

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the customer's complaint is written down on the shipment, what came back is registered, and another person decides the remedy | sales, merchandiser, order.reviewer | CLM-2026-000001: 25 bags back, a credit of USD 58.75 | 6 |
| passed | a credit note is asked for by that remedy, and confirmed by a credit manager: only now it has a number | sales, credit.manager | CN-202612-00001 for USD 58.75 | 4.1 |
| passed | treasury uses it: the customer owes that much less, and the claim is closed by somebody who did not open it | treasury, merchandiser | USD 4,171.25 of USD 4,230.00 still owed; the claim is closed | 2.7 |

## payables: what is owed to the supplier, and their invoice for the tax

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | treasury settles the delivery with the supplier: so much is owed | treasury | APS-202612-00001: USD 7,956.00 to 合成云栖制衣厂 | 2.1 |
| passed | the supplier's VAT invoice is entered by purchasing, held against its original by the tax desk and matched to the purchase | purchaser, tax | 26332000000000000042: 1469.00 of it verified for 300 pieces | 4.2 |
| passed | the invoice says less than the statement: treasury asks to pay less, a credit manager confirms, and so much less is owed | treasury, credit.manager | APA-202612-00001: USD 61.00 less, USD 7,895.00 still owed | 3.8 |

## customs: the export papers put together, and the refund of the tax

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the certificate of origin is entered from its original, and corrected when a digit was wrong: the first writing stays | documents | 合规与报关 报关 证书 crt-01a2acd1-0878-7b73-a356-22d690ca0da4 原产地证 crt-01a2acd1-0878-7b73-a356-22d690ca0da4 证书不取我方的号 有效 证书编号（签发机构的） SYN-CO-2026-07 签发机构 合成签证机构 市场 DE 有效期  | 3.1 |
| passed | the papers of the lot are gone through: with one of them only there the bundle is not complete, with all verified it is | documents | incomplete while the bill of lading was only there; complete with all five verified | 6.7 |
| passed | customs' figure is held against ours: the server reckons the difference | tax | 0001 金额 amount USD 12636 商业发票合计 12630 海关报关单 -6 不调整 none 报关行 录入时少写 6 美元 | 3.2 |
| passed | the tax on what was bought is asked back: the invoice proves the goods, each step is written down as it happened, and the money that came is matched | tax, treasury | USD 169.00 in 2026-12: expected, planned, declared, approved, received | 10.7 |
| passed | an invoice of before the move, partly used up in the old books: only the rest can still prove goods (the invoice itself is written through the API) | tax, purchaser | 合规与报关 退税与进项发票 税务期初 txo.62b2f52fae23 税务期初：发票余额 txo.62b2f52fae23 期初项不是单据，不编号 类型 发票余额 截止时点 2026/11/25 00:00:00 原始单据（旧系统或对方的） SYN-OLD-TAX-1 进项发票 pin-01a2acd1-5de3-7f1c-8b7c-c2b38eb804b6 登记 卢思齐tax · 2026/1 | 2.4 |

## presented: the documents under the letter of credit, up to its money

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the bags are bought, delivered, packed and shipped with a bill of lading: written through the API | purchaser | 2000 bags at sea, invoice, packing list and bill of lading issued | 1 |
| passed | the documents are made ready under the letter: the comparison finds nothing against it | documents | USD 4,700.00 under SYNLC-2026-01, last day 2027-01-15 | 2 |
| passed | handed to the bank the first time, they are refused for a discrepancy the customer does not accept: nothing is drawn, and the shipment's documents are made ready anew | documents, treasury | refused; USD 4,700.00 of the letter untouched, made ready again | 6.1 |
| passed | they are handed to the bank, which gives them a number of its own | documents | presented on 2026-12-25 under SYNNEGO-01 | 1.8 |
| passed | the bank names a discrepancy, the customer accepts it, and the bank pays: the letter is drawn | treasury, documents | USD 4,700.00 drawn, nothing left | 4.5 |
| passed | the money comes in and is applied to the customer's statement; the letter is done with | treasury, credit.manager | USD 4,700.00 applied to ARS-202612-00004; the letter is closed as used up | 4.1 |

## stock: goods in our own warehouse, and work given to a factory

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | an administrator turns the stock and the work given out on; bags are taken in, and a count finds fewer | administrator, purchaser | 采购与生产 库存 结存 当前结存 TOTE.canvas · wh.ningbo.a · batch.tote.1 · 自有仓库 在库 488 PCS 已预留 0 PCS 可用 488 PCS 数量是系统此刻的结存。这一页可以预留、登记出库和做库存调整，按权限显示。这里不列流水（流水各有自己的可见范围）。 登记出库…  | 4.9 |
| passed | a part is held for the order that still lacks some; another for ourselves, and issued from its hold | merchandiser, purchaser | 采购与生产 库存 预留 rsv.26d8db57c7df 预留 rsv.26d8db57c7df 留着 留给 SC-2026-000003 · 行 L1 还留着 100 PCS 原来留的 100 PCS 放回… 留的是哪里的货 SKU 帆布购物袋 本白 库位 · 批次 wh.ningbo.a · batch.tote. | 3.7 |
| passed | the bags are to be printed: a plan with our own material, and an order for it | merchandiser, purchaser | SUB-2026-000001: 150 bags printed for USD 45.00 | 2.7 |
| passed | our material goes to the factory, is used up there, and the factory's word is written down | purchaser, merchandiser | 采购与生产 委外加工 SUB-2026-000001 委外加工单 SUB-2026-000001 · 合成云栖制衣厂 已完成 委外单号 SUB-2026-000001 工厂 合成云栖制衣厂 SKU 帆布购物袋 本白 · 规格修订 1 数量 150 PCS 加工费 USD 45.00 这一页登记工厂报的进度和交给工厂的料，按权限显示。委外单下达后不能改；要重下，登记取消，再从计划里下一张。 计划、工 | 4.2 |

## bank: dollars sold forward, the bank's statement, and the vouchers for the ledger

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | dollars are sold forward for an order; a part of a receipt is delivered at the contract's rate, and another person settles the rest with the bank | treasury, treasury.2 | closed_out: 3000.00 of 5000.00 delivered at 7.05, the rest closed out | 6.7 |
| passed | the bank's statement of the month is read in, each line held against what we have: a fee is no record of ours, one receipt nobody had written down | treasury | 7 lines: 5 matched, a fee set aside, a receipt of USD 250.00 recorded from its line; nothing is open | 7.6 |
| passed | the month as the page adds it up: what the bank moved, what we wrote down, and nothing between them | treasury | 按月核对 一个账户一个月里，银行说进出了多少，我们登记了多少，差在哪几笔。 导出 Excel 账户 请选择 Synthetic Bank，尾号 4444，CNY Synthetic Bank，尾号 2222，USD 月份 上个月 下个月 这个月的对账单 币种和方向 银行说的 对上了 不用登记 未处理 我们登记的 还没对上 USD 入账 17,755.00 5 行 17,755.00 0.00 0.00 17,755.00 5 笔 0.00 USD 出账 3,015.00 2 行 3,000.00 15.00 0.00 3,000.00 1 笔 0.00 这个月都对上了。 | 0.6 |
| passed | the vouchers of what was recorded are released by a credit manager and get the ledger's numbers; the page prepares none for a day that is not over, so the batch is prepared through the API | treasury, credit.manager | 18 vouchers, USD 72,231.50 on each side, released and numbered 记-0101 and on | 3.8 |

## movein: a company moves in: its records from spreadsheets, and the order its old system had not finished

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | customers, suppliers, their people and goods are read from spreadsheets by one person and confirmed by another; a row that says nonsense stays out | sales, purchaser, administrator | customer.c900, supplier.s900, Ines Fairweather and FM10.navy; the row of a "朋友" was not sent | 6 |
| passed | an order signed in the old system and half shipped is read in: what is left, and what that is worth | sales | open.o.c900:syn-old-0187: 1000 signed, 400 shipped before, USD 1,260.00 left; a draft until somebody else has looked | 1.5 |
| passed | it is cleared, its credit is taken up, and a reviewer who holds it against the old contract puts it in force (the customer's credit limit is written through the API) | compliance, sales, order.reviewer | SC-2026-000005, SYN-OLD-0187 in the old system, is in force | 7.2 |
| passed | the deposit the customer had paid before the move is read in as money still to be used | treasury | 结算与信用 对账结算 期初余额 open.cp.customer.c900:SYN-RCV-77 客户预付款 · Fernley Moor Goods (synthetic) open.cp.customer.c900:SYN-RCV-77 期初余额不是单据，不编号 已登记 客户／供应商 Fernley Moor Go | 1.9 |

## sheets: a company moves in: item codes, opening stock and tax used up, from its spreadsheets

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | what a customer and a supplier call our goods is saved by one person and published by another; a code for goods we do not have stays out | sales, administrator | FERN-0071 and BL-88/navy are FM10.navy; FERN-0072 was not sent | 2.7 |
| passed | what lies in the warehouse is taken in with its cost; a row without a quantity stays out, the same file read again adds nothing, and what differs from what is there is shown, not added | purchaser | 库位 批次 保管方式 在库 已预留 可用 责任人 最后变动 针织围巾 藏青 FM10.navy wh.ningbo.b OPEN-2026 自有仓库 640 PCS 0 PCS 640 PCS 顾青禾 18:50 最近变动的在前，只包含你的数据范围内的结存。 | 3.3 |
| passed | what of an old invoice was used up before the move is read in: only the rest can still prove goods (the invoice itself is written through the API) | tax, purchaser | 26332000000000000117: 250 of 1000 used before the move, 750 left | 1.5 |

## companies: two companies of one group: agreement, internal order, settlement and what the group earned

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | written by the operator and through the API: the second company, its people, what it trades with, and the channel between the two | administrator, hk.administrator@company.B | 19 people of company.B, its configurations, a customer and the first company as its supplier | 2.9 |
| passed | each company registers the other; what the first one said before the other listened arrives later | administrator, hk.administrator@company.B | 采购与生产 集团内交易 公司与消息 icm-01a2acd2-c027-7506-84b2-98ef964a5a3d 消息：登记往来 icm-01a2acd2-c027-7506-84b2-98ef964a5a3d 已送到 审计 方向 我方发出 对方公司 Synthetic Trading (Hong Kong) Limited company.B 关于 company.B 这个方向的第几条 1  | 8.6 |
| passed | the price between them is 12 % below what the customer pays: proposed by one, signed by one person in each company | costing, margin.approver, hk.signs@company.B | SYN-ICA-2026-1, version 1: 2 signatures on b2d66e1dff5a… | 5.9 |
| passed | written through the API: the customer's order in the second company, from the inquiry to its being in force | hk.sales@company.B | order.pine | 1.4 |
| passed | the second company asks its sister for the goods of its customer's order, at the price the agreement makes, and a reviewer of the first one accepts | hk.buys@company.B, order.reviewer | 采购与生产 集团内交易 内部订单 ior-01a2acd2-f26b-7bff-b1eb-c98e4c69a595 内部订单 ior-01a2acd2-f26b-7bff-b1eb-c98e4c69a595 卖方已接受 对方公司 合成服装出口公司（集团内） company.A 我方是 买方 合计 USD 2,110.00 按协议 SYN-ICA-2026-1（第 1 版） 我方的外销订单 HK-S | 3.2 |
| passed | written through the API: the first company's order for its sister, and the sister's purchase order | sales, hk.buys@company.B | order.sister, po.pine | 1.8 |
| passed | each holds its own document against it: the first company its sales order, the second its purchase order | merchandiser, hk.buys@company.B | order.sister and po.pine, line by line to the cent | 2.8 |
| passed | written through the API: the goods from the factory to the customer, in the books of both companies but for the sister's bill | merchandiser, hk.merchandises@company.B | dn.pine | 1.3 |
| passed | one company states what it is owed, the other nothing yet: the difference is named, borne by a manager of each, and gone once the bill is in (the bill is written through the API) | treasury, hk.treasury@company.B, credit.manager, hk.manager@company.B | 采购与生产 集团内交易 结算 ior-01a2acd2-f26b-7bff-b1eb-c98e4c69a595 内部订单的结算 ior-01a2acd2-f26b-7bff-b1eb-c98e4c69a595 两边一致 对方公司 Synthetic Trading (Hong Kong) Limited company.B 我方是 卖方 内部订单 ior-01a2acd2-f26b-7bff-b1eb-c98e4c69a595 不一致 0 处 系统核对的时间 2026/12/ | 8.1 |
| passed | what the group earned on it: the customer's price less what the factory got, whatever passed between the two | margin.approver, hk.signs@company.B | USD 2,400.00 from the customer, USD 1,300.00 to the factory: the group earned USD 1,100.00 | 0.8 |
| passed | the first company gives notice, not sooner than the thirty days both signed: the other one is told, and the agreement goes on until then | margin.approver, hk.signs@company.B | 已经通知终止 协议到 2027-02-03（含当天） 为止，由 对方 margin.approver · 2026/12/25 18:50:53 通知。理由：合成：集团改由另一家公司接单 通知终止… 条款（第 1 版） 我方买的内部订单 条款 第 1  | 1.8 |

## mail: the company's mail, against a mailbox on this machine

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a customer's question is filed under its customer and the order it names, by itself; an advertisement waits for somebody, who sets it aside | sales | 我的工作 邮件 SC-2026-000003: when is it on board? SC-2026-000003: when is it on board? · Cedarholm Stores (synthetic) mail-01a2acd3-417e-7093-958a-66d9ce0eaf6e 已归档 发件人 Freja Lund <freja.lund@cedarholm.exam | 2.7 |
| passed | the answer is written, read again and let go; the mail server took it | sales | 我的工作 邮件 去信 Re: SC-2026-000003: when is it on board? Re: SC-2026-000003: when is it on board? mail.80ec360a46f7 已发出 关于 订单 SC-2026-000003 从哪个邮箱 export@synthetic-a | 3.3 |
| passed | the mail server breaks off before it answers: nobody sends the mail a second time, the page says how to find out, and what a person found is written down | sales | 我的工作 邮件 去信 Sales contract, second copy Sales contract, second copy mail.24faf988099a 已发出 关于 订单 SC-2026-000001 从哪个邮箱 export@synthetic-apparel.example 谁写的 沈小满sale | 6 |
| passed | a contract sent to an address that does not exist comes back, and the mail says so | sales | 我的工作 邮件 去信 Sales contract Sales contract mail.6276e0f1c893 已发出 有退信 关于 订单 SC-2026-000001 从哪个邮箱 export@synthetic-apparel.example 谁写的 沈小满sales · 2026/12/25 18:51:0 | 4 |

## styles: two styles in one inquiry, sewn from our own cloth

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a second style, a customer, the price of the cloth and a cost BOM for each style: written through the API | purchaser, merchandiser | ST02 with one cell, its sample and its declaration profile, 棉针织布 180 g/m², Lindhamn Trading (synthetic) with a credit limit of USD 5,000.00; cloth at 2.00 USD a metre; bom.st01.cmt and bom.st02.cmt verified | 0.7 |
| passed | with one cost BOM the costing is refused and the page says for which line; with one for each style it is worked out, style by style, and frozen | costing, costing.2 | cloth USD 220.00 and USD 260.00, USD 100.00 for a small dye lot of the trousers alone; the order is in force | 7.6 |
| passed | the order result counts the cloth nobody has billed yet and says that it does not close without the bill | treasury | 公司供料，预计 USD 580.00 （来料加工：核价时按成本 BOM 算的面辅料、起订量加收 | 1.4 |
| passed | the mill's bill is entered as cloth we supply and confirmed: it takes the place of what was expected and is not counted twice | credit.officer, treasury | 已登记的供料费用 USD 600.00 其中已确认 USD 600.00 还算在“执行中”的预计数 USD 0.00 | 5 |

## held: a quotation held by an AI's task, reviewed and put in force by people

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a drafted quotation is given to a task of an AI: from then on the usual way refuses what is done to it | sales | held by the task; frozen by the usual way: OBJECT_CONTROL_CONFLICT | 2.9 |
| passed | on its page a person sends it to the review with one click: frozen and submitted, two steps of the task | sales | 已完成 固定报价的内容，提交审核。 | 1 |
| passed | somebody who decides on quotations but may not work in tasks, a margin approver whose role was assigned before the upgrade: the page says so and offers nothing the server would refuse | margin.before | 一个任务正管着这份报价，而你的岗位不能在任务里办事，所以这里没有给你审核和修改的按钮。等任务结束、负责人释放了报价，你就能办；急的话， | 1.7 |
| passed | the quote reviewer, with no other role, approves its content; its margin is below the lowest one, so it still cannot be put in force | quote.reviewer | approved; MARGIN_POLICY_REQUIRES_APPROVAL until somebody approves the exception | 2 |
| passed | the margin approver, with no other role, approves the exception, and it is put in force | margin.approver, sales | in force as QT-2026-000008 | 2.4 |
| passed | the task lists each of them as its own step, by the person who did it | sales | quote.freeze, quote.submit_review, quote.review.decide, quote.review.decide, quote.activate | 0 |
| passed | documentation, with no other role, makes the contract of an order that a task holds, on the order's page: it takes the order's number and is a step of the task | sales, documents | SC-2026-000008, made by documentation as a step of the task | 4.5 |

## permission: who may do what

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | PTY: “停用” is for administrator, not for sales | sales | offered to administrator; the page of sales has no such button | 2.1 |
| passed | CAT: “停用” is for administrator, not for sales | sales | offered to administrator; the page of sales has no such button | 0.7 |
| passed | INQ: “关闭或取消” is for sales, not for inspector | inspector | offered to sales; the page of inspector has no such button | 1.4 |
| passed | SUP: “撤回” is for purchaser, not for inspector | inspector | offered to purchaser; the page of inspector has no such button | 1.4 |
| passed | CST: “撤回这个修订” is for costing, not for inspector | inspector | offered to costing; the page of inspector has no such button | 1.4 |
| passed | TRD quotation: “撤销这次批准” is for quote.reviewer, not for inspector | inspector | offered to quote.reviewer; the page of inspector has no such button | 1.5 |
| passed | TRD order: “取消订单” is for sales, not for inspector | inspector | offered to sales; the page of inspector has no such button | 1 |
| passed | EVD: “筛查” is for compliance, not for sales | sales | offered to compliance; the page of sales has no such button | 1.4 |
| passed | PUR: “取消这张采购订单” is for purchaser, not for sales | sales | offered to purchaser; the page of sales has no such button | 1 |
| passed | FUL: “更正订舱” is for merchandiser, not for treasury | treasury | offered to merchandiser; the page of treasury has no such button | 2.3 |
| passed | STL: “登记结汇” is for treasury, not for sales | sales | offered to treasury; the page of sales has no such button | 0.8 |
| passed | CNX: “登记海关的结果” is for documents, not for sales | sales | offered to documents; the page of sales has no such button | 1.5 |
| passed | TSK: “新建任务” is for sales, not for inspector | inspector | offered to sales; the page of inspector has no such button | 0.8 |
| passed | CRM: “建立商机” is for sales, not for inspector | inspector | offered to sales; the page of inspector has no such button | 0.8 |
| passed | CLM: “开立索赔” is for merchandiser, not for treasury | treasury | offered to merchandiser; the page of treasury has no such button | 0.8 |
| passed | STK: “登记入库” is for purchaser, not for sales | sales | offered to purchaser; the page of sales has no such button | 0.8 |
| passed | STK count: “库存调整” is for administrator, not for purchaser | purchaser | offered to administrator; the page of purchaser has no such button | 0.8 |
| passed | MFG: “编制协作计划” is for merchandiser, not for treasury | treasury | offered to merchandiser; the page of treasury has no such button | 0.7 |
| passed | ICO agreement: “提出协议” is for costing, not for sales | sales | offered to costing; the page of sales has no such button | 0.7 |
| passed | ICO settlement: “报出我方的结算” is for treasury, not for margin.approver | margin.approver | offered to treasury; the page of margin.approver has no such button | 1.3 |
| passed | STL bank statement: “导入对账单” is for treasury, not for credit.manager | credit.manager | offered to treasury; the page of credit.manager has no such button | 1.3 |
| passed | STL ledger: “编制一批凭证” is for treasury, not for credit.manager | credit.manager | offered to treasury; the page of credit.manager has no such button | 0.7 |
| passed | STL forward: “登记远期结汇合约” is for treasury, not for credit.manager | credit.manager | offered to treasury; the page of credit.manager has no such button | 0.7 |
| passed | STL insurance: “登记买方限额” is for credit.officer, not for treasury | treasury | offered to credit.officer; the page of treasury has no such button | 1.3 |
| passed | CNX certificate: “更正证书” is for documents, not for tax | tax | offered to documents; the page of tax has no such button | 1.4 |
| passed | EVD mail: “给发件人写信” is for sales, not for purchaser | purchaser | offered to sales; the page of purchaser has no such button | 0.8 |
| passed | POL: “退役这份规则” is for administrator, not for sales | sales | offered to administrator; the page of sales has no such button | 0.7 |
| passed | a permission taken away while the form is open stops the command; what was typed stays, and goes through when it is given back | sales | refused with its reference number, the words still in the box, and stored once the permission was back | 1.2 |
| passed | an account that is ended reads nothing more with the token it still has | sales.2 | 客户回复 报价单号 客户 客户询价 读取于 18:52:13 系统拒绝：当前账号没有此权限 当前账号没有这项权限。 / 代码与关联编号 代码 PERMISSION_ | 1.4 |

## others: one object of each kind of work no journey is about, for the pages part

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a lead and what may come of it: written through the API | sales | written | 0 |
| passed | the customer's own number of a product: written through the API | sales | written | 0 |
| passed | cartons that were measured: written through the API | costing | written | 0 |
| passed | a licence to export: written through the API | documents | written | 0 |

## pages: every page of the menu

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | the list of customers stays while the bar of tabs scrolls, and goes when its box is moved | sales | stayed; gone once the box stood elsewhere | 1.2 |
| passed | 工作台 /workbench |  | 462 texts legible in two themes, 37 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 生意 /deals |  | 274 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px; its 3 tabs too | 0.9 |
| passed | 任务 /tasks |  | 274 texts legible in two themes, 24 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 待我审批 /approvals |  | 138 texts legible in two themes, 3 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 邮件 /mail |  | 230 texts legible in two themes, 21 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 线索与商机 /leads |  | 210 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 客户询价 /rfqs |  | 330 texts legible in two themes, 32 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 报价 /quotes |  | 430 texts legible in two themes, 45 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.6 |
| passed | 客户回复 /customer-responses |  | 310 texts legible in two themes, 28 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 销售订单 /orders |  | 422 texts legible in two themes, 41 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.5 |
| passed | 售后索赔 /claims |  | 212 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 供应比价 /supplier-rfqs |  | 346 texts legible in two themes, 42 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 条款与物流报盘 /supply-terms |  | 202 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 核价 /costing |  | 344 texts legible in two themes, 29 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 成本 BOM /cost-boms |  | 248 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 采购 /purchasing |  | 336 texts legible in two themes, 38 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.5 |
| passed | 供需分配 /allocations |  | 202 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 供应商交货 /supplier-deliveries |  | 326 texts legible in two themes, 35 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 委外加工 /subcontracting |  | 214 texts legible in two themes, 21 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 库存 /stock |  | 244 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 集团内交易 /intercompany |  | 232 texts legible in two themes, 23 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 检验与放行 /inspections |  | 546 texts legible in two themes, 78 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.7 |
| passed | 出运 /shipments |  | 412 texts legible in two themes, 37 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.5 |
| passed | 五重放行台 /release-desk |  | 134 texts legible in two themes, 4 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 出运单证 /shipment-documents |  | 296 texts legible in two themes, 30 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 贸易合规 /compliance |  | 502 texts legible in two themes, 56 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.6 |
| passed | 出口许可 /export-licenses |  | 240 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 报关 /declarations |  | 212 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 退税与进项发票 /tax-refunds |  | 364 texts legible in two themes, 30 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.5 |
| passed | 收款与核销 /funds |  | 430 texts legible in two themes, 32 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 银行对账单 /bank-statements |  | 222 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 客户信用 /credit |  | 282 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 信用保险 /credit-insurance |  | 200 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 信用证与托收 /letters-of-credit |  | 224 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 费用与应付 /charges |  | 298 texts legible in two themes, 26 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.6 |
| passed | 对账结算 /settlements |  | 392 texts legible in two themes, 38 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.6 |
| passed | 总账凭证 /ledger-exports |  | 208 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 订单损益 /order-results |  | 280 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.4 |
| passed | 毛利与账龄 /margin-aging |  | 150 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 往来方 /parties |  | 326 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 货品 /skus |  | 308 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.3 |
| passed | 款式与样衣 /styles |  | 212 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.2 |
| passed | 来源与文件 /sources |  | 876 texts legible in two themes, 64 stops for the keyboard, as wide as the window at 1600 and 390 px | 2 |
| passed | 单据编号 /numbering |  | 810 texts legible in two themes, 35 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.5 |
| passed | 基础配置 /configs |  | 318 texts legible in two themes, 29 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | 插件与模块 /plugins |  | 224 texts legible in two themes, 6 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | 建账导入 /move-in |  | 172 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px; its 8 tabs too | 2.2 |
| passed | 账号与授权 /access |  | 796 texts legible in two themes, 90 stops for the keyboard, as wide as the window at 1600 and 390 px | 2.1 |
| passed | 审计 /audit |  | 1668 texts legible in two themes, 200 stops for the keyboard, as wide as the window at 1600 and 390 px | 4.6 |
| passed | 按编号查看 /lookup |  | 142 texts legible in two themes, 3 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |

## objects: every page of an object

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | /rfqs/:id |  | 342 texts legible in two themes, 26 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.5 |
| passed | /rfqs/:id/sourcing |  | 516 texts legible in two themes, 42 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /rfqs/:id/offers/:offer |  | 278 texts legible in two themes, 66 stops for the keyboard, as wide as the window at 1600 and 390 px | 1.1 |
| passed | /supplier-offers/:id |  | 356 texts legible in two themes, 39 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /supply-terms/purchase/:id |  | 304 texts legible in two themes, 25 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /supply-terms/purchase/:id/edit |  | 214 texts legible in two themes, 34 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /supply-terms/logistics/:id |  | 230 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /costing/measurements/:id |  | 194 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /deals/rfqs/:id |  | 200 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /deals/quotes/:id |  | 280 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /deals/orders/:id |  | 284 texts legible in two themes, 26 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /quotes/:id |  | 716 texts legible in two themes, 45 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /quotes/:id/edit |  | 170 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /customer-responses/:id |  | 238 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /orders/:id |  | 552 texts legible in two themes, 37 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /orders/:id/clearance |  | 350 texts legible in two themes, 32 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /orders/:id/print/:revision/:kind |  | 340 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /purchasing/commitments/:id/print/:revision/:language |  | 314 texts legible in two themes, 8 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /quotes/:id/print/:revision |  | 294 texts legible in two themes, 8 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipment-documents/:id/print/:kind/:version |  | 576 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /parties/:id |  | 416 texts legible in two themes, 28 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /skus/code-mappings/:id |  | 178 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /skus/:id |  | 180 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /skus/declaration-profiles/:id |  | 226 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /tasks/delegations/:id |  | 250 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /tasks/:id |  | 244 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /mail/messages/:id |  | 230 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /mail/outgoing/:id |  | 206 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /leads/opportunities/:id |  | 190 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /leads/:id |  | 174 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /access/accounts/:id |  | 638 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /access/roles/:id |  | 678 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /numbering/:id |  | 304 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /configs/:kind |  | 176 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /configs/:kind/:id |  | 280 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /sources/files/:id |  | 176 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /sources/:id |  | 174 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /subcontracting/plans/:id |  | 202 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /subcontracting/:id |  | 318 texts legible in two themes, 20 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /stock/movements/:id |  | 228 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /stock/balances/:sku/:location/:batch/:custody |  | 196 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /stock/reservations/:id |  | 166 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /claims/:id |  | 286 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /purchasing/commitments/:id |  | 570 texts legible in two themes, 37 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /purchasing/changes/:id |  | 256 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /purchasing/drafts/:id |  | 464 texts legible in two themes, 23 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /purchasing/orders/:id |  | 304 texts legible in two themes, 25 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /allocations/reviews/:id |  | 292 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /supplier-deliveries/:id |  | 298 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /inspections/subjects/:kind/:id/:line |  | 290 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /inspections/releases/:id |  | 278 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /inspections/:id |  | 334 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipment-documents/:id |  | 332 texts legible in two themes, 28 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipments/releases/:id |  | 890 texts legible in two themes, 38 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /shipments/orders/:id |  | 262 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipments/reviews/:id |  | 298 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipments/lots/:id |  | 402 texts legible in two themes, 20 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /shipments/consolidations/:id |  | 294 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /shipments/:id |  | 916 texts legible in two themes, 61 stops for the keyboard, as wide as the window at 1600 and 390 px | 1 |
| passed | /settlements/statements/:id |  | 430 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /settlements/receivables/:id |  | 328 texts legible in two themes, 20 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /settlements/credit-notes/:id |  | 290 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /settlements/opening/:id |  | 236 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 1 |
| passed | /settlements/orders/:id |  | 434 texts legible in two themes, 37 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /ledger-exports/:id |  | 1208 texts legible in two themes, 74 stops for the keyboard, as wide as the window at 1600 and 390 px | 1 |
| passed | /funds/applications/:id |  | 214 texts legible in two themes, 12 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /funds/order-accounts/:id |  | 442 texts legible in two themes, 20 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /funds/forwards/:id |  | 288 texts legible in two themes, 16 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /funds/:id |  | 348 texts legible in two themes, 23 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /bank-statements/:id |  | 328 texts legible in two themes, 24 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /charges/payables/:id |  | 282 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /charges/adjustments/:id |  | 256 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /charges/:id |  | 342 texts legible in two themes, 22 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /declarations/bundles/:id |  | 436 texts legible in two themes, 23 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /declarations/certificates/:id |  | 434 texts legible in two themes, 27 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /declarations/:id |  | 734 texts legible in two themes, 31 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /declarations/:id/print/:version |  | 360 texts legible in two themes, 7 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /compliance/checks/:id |  | 390 texts legible in two themes, 17 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /compliance/regulations/:id |  | 340 texts legible in two themes, 37 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /compliance/programme-lists/:id |  | 362 texts legible in two themes, 47 stops for the keyboard, as wide as the window at 1600 and 390 px | 1 |
| passed | /compliance/parties/:id |  | 206 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /compliance/lists/:id |  | 212 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /compliance/programmes/:id |  | 220 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /export-licenses/:id |  | 282 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /tax-refunds/invoices/:id |  | 470 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /tax-refunds/cases/:id |  | 462 texts legible in two themes, 20 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /tax-refunds/openings/:id |  | 206 texts legible in two themes, 9 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /credit/customers/:id |  | 414 texts legible in two themes, 27 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /credit/requests/:id |  | 250 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /credit/reservations/:id |  | 232 texts legible in two themes, 13 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /credit/decisions/:id |  | 260 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /intercompany/orders/:id |  | 286 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /intercompany/agreements/:id |  | 278 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /intercompany/settlements/:id |  | 262 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /intercompany/margins/:id |  | 276 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /intercompany/companies/:id |  | 202 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /intercompany/messages/:id |  | 184 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.6 |
| passed | /credit-insurance/policies/:id |  | 242 texts legible in two themes, 11 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /credit-insurance/limits/:id |  | 370 texts legible in two themes, 18 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /credit-insurance/declarations/:id |  | 256 texts legible in two themes, 14 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /letters-of-credit/presentations/:id |  | 358 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /letters-of-credit/:id |  | 456 texts legible in two themes, 19 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /order-results/:id |  | 436 texts legible in two themes, 15 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /costing/contexts/:id |  | 360 texts legible in two themes, 40 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /costing/scenarios/:id |  | 880 texts legible in two themes, 36 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /costing/snapshots/:id |  | 814 texts legible in two themes, 32 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.9 |
| passed | /cost-boms/:id |  | 286 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| passed | /styles/:id |  | 300 texts legible in two themes, 20 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.8 |
| passed | /sample-approvals/:id |  | 198 texts legible in two themes, 10 stops for the keyboard, as wide as the window at 1600 and 390 px | 0.7 |
| NOT EXECUTED | /tasks/requests/:id |  | an AI asks for these on its way, and that takes the model: no journey makes one |  |
| passed | what is said not to be made is not |  | 1 kind of object, NOT EXECUTED above | 0 |

## proofs: each kind of check, with a fault put there on purpose

| | check | who | what was seen | s |
|---|---|---|---|---|
| passed | a second h1 | sales | found: it has 2 h1: <h1> 报价审核与版本, <h1> Zweite | 1.8 |
| passed | a box without a label | sales | found: a box without a label: <input> nur ein Platzhalter | 1 |
| passed | a button without a word | sales | found: a button that says nothing: <button type="button" style="width:20px;height:20px"></button> | 0.9 |
| passed | a table wider than the window at 390 px | sales | found: 390 px: the document is 700 px wide in a window of 390 | 0.9 |
| passed | a text too faint to read | sales | found: dark: 3.45 to 1, #5b6b90 on #0c1427: <p> zu blass | 0.9 |
| passed | something only a mouse can press | sales | found: only a mouse can press <div> nur mit der Maus | 0.9 |
| passed | a button the Tab key passes by | sales | found: Tab does not come to <button> übersprungen | 0.9 |
| passed | a focus nobody can see | sales | found: the focus cannot be seen on <button> unsichtbar | 1.4 |
| passed | an error in the console and a request the server refuses | sales | found: what is wrong: "sales: ein Fehler der Seite; sales: GET /api/brant/v1/trd/quotes/q.none: 401 UNAUTHENTICATED", not "" | 0.7 |
| passed | one digit on the printed quotation that the server did not write | sales | found: the sheet for the printer: they part at character 918 of 1009: the page has "d until: 2027-01-22 18:01 (Asia/Shanghai)\n\nPrice", the server "d until: 2027-01-22 18:00 (Asia/Shanghai)\n\nPrice" | 0.5 |
| passed | one byte of the stored quotation changed on its way to the browser: the page itself shows nothing of it | sales | 2026-000001 打印 报价单 QT-2026-000001 QT-2026-000001 打印 内容和系统存的 SHA-256 对不上：这不是存下来的那一份，所以不显示，也不能打印。 系统存的 21786e19cfa669b7dcd0313553 | 0.5 |
| passed | a command offered to somebody who may not give it | inspector | found: inspector may not do it and is offered “撤销这次批准…” on /quotes/q.3ab1657f27bf | 2.5 |
| passed | a queue asked for something that does not wait in it | quote.reviewer | found: the quotation in force waits for a review: false, not true | 0.3 |
| passed | a person who may do it, taken for one who may not (this one the server does) | sales | found: quote.metadata.update was answered 200 updated: , not refused with PERMISSION_DENIED | 0.9 |
| passed | a command sent anew after its answer was lost, as a blind page would (this one the server does twice) | sales | found: contacts of that name: 2, not 1 | 1.7 |

## outside: what needs somebody else's service

| | check | who | what was seen | s |
|---|---|---|---|---|
| NOT EXECUTED | mail through a provider |  | needs one and its key; the mail was walked against a mailbox on this machine |  |
| NOT EXECUTED | signing in with the company's own identity provider |  | needs one; people signed in at the development provider of this repository (scripts/dev-oidc.mjs), which asks no password |  |

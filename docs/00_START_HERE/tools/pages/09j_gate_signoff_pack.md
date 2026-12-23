---
output: 09_IMPLEMENTATION_PLAN/42_IDP_Brant_Gate_Signoff_Pack_V0.1.html
title: IDP Brant G0—G5 签核包 V0.1
short: G0—G5 签核包 V0.1
kicker: IDP BRANT / 09 IMPLEMENTATION PLAN / GATE SIGN-OFF PACK
doc_title: G0—G5 签核包 V0.1
doc_desc: 六道门各要什么、有什么证据、还缺什么、谁来签 · 十五件要专业人员确认的数值和规则 · 签完怎么登记 · 现在没有任何人签过
meta: 版本=V0.1; 日期=2026-12-23; 证据=引用其他阶段的证据，本页不产生新证据; 结论=G0—G5 全部没有签核
stage: 09 · 工程实施总体计划
eyebrow: GATE SIGN-OFF PACK
search: 搜索门禁、角色、还缺什么
foot: Gate Sign-off Pack V0.1 · 2026-12-23
---
<span class="scope-badge">G0—G5 · 没有任何人签过</span>

<h2>六道门，谁来签，签之前看什么</h2>

<p class="lede">产品基线第 12.1 节定了六道门，每道门由指定的角色签。这一页把每道门的通过条件、现在有的证据和还缺的东西放在一起，后面是空着的签核表。写这一页的是主导者（AI）和它的代理，它们不能签，也没有替谁签；表里的“（待签）”只有签的那个人自己，或者他本人的话，才能改。</p>

::: cover
- 能签的人 | 表里写的角色。一个人可以兼几个角色，但每一项决定都要写明是谁、哪一天、依据什么（基线 12.3）。
- 现在的结论 | 六道门都是 NO-GO。原因都是缺真实客户、真实系统或真人评审，不是缺软件功能。
- 顺序 | 先 G0：没有一笔真实业务，后面几道门里“真实结果”那几条都没有办法看。
:::

## 01 怎么用这一页 {#s1}

- 先看第 02—07 章里“还缺什么”一列：缺的东西大多要人去拿，不是再写代码。
- 可以附条件通过，条件写在最后一列，写明由谁在哪一天以前做完。越权、重复过账、绕过审批、说不清的数量金额差异不能附条件放过（基线 12.2）。
- 签完以后，把姓名、日期、结论和依据告诉主导者，或者直接填进 `docs/00_START_HERE/tools/data/gate_signoff.json`，下一版档案登记。构建器会检查：有结论的都有姓名和日期；签核和门禁状态对得上。

## 02 G0 客户场景确认 {#s2}

{{gate_pack gate=G0}}

{{gate_signers gate=G0}}

## 03 G1 详细设计与技术准入 {#s3}

{{gate_pack gate=G1}}

{{gate_signers gate=G1}}

## 04 G2 业务与 AI 链验收 {#s4}

{{gate_pack gate=G2}}

{{gate_signers gate=G2}}

## 05 G3 行业与中国配置验收 {#s5}

{{gate_pack gate=G3}}

{{gate_signers gate=G3}}

## 06 G4 受限试点上线 {#s6}

{{gate_pack gate=G4}}

{{gate_signers gate=G4}}

## 07 G5 R1 商业发布 {#s7}

{{gate_pack gate=G5}}

{{gate_signers gate=G5}}

## 08 要专业人员确认的数值和规则 {#s8}

下面每一件，软件里都有一个能工作的做法，来自公开资料或一般做法，没有经这一行的人确认过。确认的人说“对”，就填上姓名和日期；说“不对”，写明应该是什么，再改。

{{gate_confirm}}

## 09 这一页不能代替什么 {#s9}

- 不能代替评审会。它是评审时放在桌上的材料。
- 不是新的证据。每一条证据在它自己的阶段里，带着日期、环境和没有执行的部分；这里只说它在哪里、到哪一层。
- 模拟评审（E0）不是签核。18 个上下文和大部分 ADR 的“接受”都是模拟评审给的。

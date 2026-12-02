# S7 远程运行：只有已在 main 上的部分（S7-01、S7-02）

工作流名称是 Brant M0 / PG16 / Bento RC2。下表是合并提交自己的推送运行，都已结束。运行编号与结论由档案单元在 2026-11-27 查得、2026-12-01 复查，用 `gh run list --commit` 与 `gh run view` 查得；作业日志不复制进本目录。

| WBS | 拉取请求 | 合并提交 | 事件 | 运行 | 结论 | 地址 |
|---|---|---|---|---|---|---|
| S7-01 | #17 | `d53616117fc9cfce4d59a782e08ff63996958a17`（2026-11-24） | push | 45388078660 | success，16 项作业都成功 | https://github.com/idp-xyz/idp-brantgo/actions/runs/45388078660 |
| S7-02 | #18 | `f209800b2b0a904f7812dfa9f9b6c5eed7689482`（2026-11-26） | push | 45808514661 | success，16 项作业都成功 | https://github.com/idp-xyz/idp-brantgo/actions/runs/45808514661 |
| —（`main` 现尖端，#22） | #22 | `6d3e9a232628ec146b1437c7e997e7e5d0e72f27`（2026-11-26） | push | 45837562255 | success，16 项作业都成功 | https://github.com/idp-xyz/idp-brantgo/actions/runs/45837562255 |

#18 除 S7-02 的 CAT 与 CST 之外，还带了工作台用的第一批列表读取；#19 至 #22 是工作台用的读取响应 schema 与其余列表读取（S7-06 在本仓库的后端部分）。

**S7-03 与 S7-04 没有远程运行。** 它们在本机分支 `s7/03-apparel-plugin`（尖端 `4e0926b`），没有推送，也不在 `main` 上。这些运行里的脚本化 Q01 是 14 族，不含服装的三个新族；它们都不是真实模型评测。

# 本机门禁

时间都是 UTC。WSL2 Ubuntu、Go 1.26.8；容器 `brant-pg16-approvals`（PostgreSQL 16，端口 55496，`max_connections` 100），事后删除。

| 树 | 命令 | 退出 | 见到的 |
|---|---|---|---|
| `ff33eab` | `CI=true make check` | 0 | lint 无问题；契约与传输层一致；dependency-check 无违规 |
| `ff33eab` | `CI=true make integration PG_PORT=55496 SHARDS=4`（2026-12-22T07:31:50Z—2026-12-22T07:44:25Z） | 0 | `internal/bootstrap` 1095 个测试，每个恰好一次（281 + 270 + 265 + 279）；其余 222 个包退出 0；墙钟 12m35s |

此前在修正前的代码上跑过一次全量集成（2026-12-22T07:17:24Z—07:31:26Z），1095 个测试中 1 个失败：TestGoodsFlowReadsAnswerWhatTheirSchemasSay，受限的采购承诺条目多给了 caller_involved。已修正，上面是修正后的结果。
没有执行：`make ai-eval`、`make race`、`make ai-eval-live`、`make eer-live`、`make load`。没有独立评审。

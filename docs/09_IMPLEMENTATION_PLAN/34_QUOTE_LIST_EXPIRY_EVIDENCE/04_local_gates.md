# `f1bd94e` 上的本机门禁

时间都是 UTC。WSL2 Ubuntu、Go 1.26.8；容器 `brant-pg16-qle`（PostgreSQL 16.12，端口 58931，`max_connections` 100），事后删除。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check` | 0 | lint `0 issues.`；契约与传输层一致；dependency-check “223 packages, 89 allowlisted context relationships” 无违规 |
| `CI=true make integration PG_PORT=58931 SHARDS=4`（2026-12-22T04:32:58Z—2026-12-22T04:44:13Z） | 0 | `internal/bootstrap` 1088 个测试，每个恰好一次（280 + 268 + 262 + 278）——V1.32 的 1087 个加新的 `TestQuoteListSaysWhetherTheActiveRevisionExpired`；其余 222 个包退出 0；墙钟 11 分 15 秒 |

没有执行：`make ai-eval`（没有改 AI 的包）、`make race`、`make ai-eval-live`、`make eer-live`、`make load`。没有独立评审。

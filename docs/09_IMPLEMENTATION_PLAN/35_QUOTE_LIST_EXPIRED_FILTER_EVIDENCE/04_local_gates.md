# 本机门禁

时间都是 UTC。WSL2 Ubuntu、Go 1.26.8；容器 `brant-pg16-qef`（PostgreSQL 16.12，端口 58941，`max_connections` 100），事后删除。

| 树 | 命令 | 退出 | 见到的 |
|---|---|---|---|
| `af23e91` | `CI=true make check` | 0 | lint `0 issues.`；契约与传输层一致；dependency-check 无违规 |
| `af23e91` | `CI=true make integration PG_PORT=58941 SHARDS=4`（2026-12-22T05:16:18Z—2026-12-22T05:29:47Z） | 0 | `internal/bootstrap` 1088 个测试，每个恰好一次（280 + 268 + 262 + 278）；其余 222 个包退出 0；墙钟 13 分 29 秒 |
| `17a7d08`（与 `main` 合并） | `CI=true make check` | 0 | 与 `af23e91` 相比只多 #43 改的单元测试文件，所以没有重跑集成 |

没有执行：`make ai-eval`、`make race`、`make ai-eval-live`、`make eer-live`、`make load`。没有独立评审。

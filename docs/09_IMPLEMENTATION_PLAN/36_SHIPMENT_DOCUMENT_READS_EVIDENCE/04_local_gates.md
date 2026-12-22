# 本机门禁

时间都是 UTC。WSL2 Ubuntu、Go 1.26.8；容器 `brant-pg16-docs`（PostgreSQL 16，端口 58951，`max_connections` 100），事后删除。

| 树 | 命令 | 退出 | 见到的 |
|---|---|---|---|
| `851d9ee` | `CI=true make check` | 0 | lint `0 issues.`；契约与传输层一致；dependency-check 无违规 |
| `851d9ee` | `CI=true make integration PG_PORT=58951 SHARDS=4`（2026-12-22T06:11:22Z—2026-12-22T06:28:08Z） | 0 | `internal/bootstrap` 1090 个测试，每个恰好一次（280 + 268 + 264 + 278）；其余 222 个包退出 0；墙钟 16m46s |

集成运行期间，同一容器里另有一个演练库被复制和读写，不影响各测试库，只拖慢时间。
没有执行：`make ai-eval`、`make race`、`make ai-eval-live`、`make eer-live`、`make load`。没有独立评审。

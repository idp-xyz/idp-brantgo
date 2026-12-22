# 本机门禁

WSL2 Ubuntu、Go 1.26.8；PostgreSQL 16 测试容器，`max_connections` 100，事后删除。2026-12-22。

| 树 | 命令 | 退出 | 见到的 |
|---|---|---|---|
| `03ee11f` | `make check` | 0 | lint 无问题；契约与传输层一致；dependency-check 无违规 |
| `03ee11f` | `make integration SHARDS=4` | 0 | `internal/bootstrap` 1096 个测试，每个恰好一次（281 + 270 + 265 + 280）；其余 222 个包退出 0；墙钟 14m04s |

没有在本机执行：`make ai-eval`、`make race`、`make ai-eval-live`、`make eer-live`、`make load`。没有独立评审。

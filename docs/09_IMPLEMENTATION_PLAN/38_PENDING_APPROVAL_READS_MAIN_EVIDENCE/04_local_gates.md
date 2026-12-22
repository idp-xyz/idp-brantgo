# 本机检查

WSL2 Ubuntu、Go 1.26.8，在 `20691fb` 上，2026-12-22。

| 命令 | 结果 |
|---|---|
| 修复前：6 组并行的竞态运行，各 60 次（`-race`，`GOMAXPROCS=2`，只跑这个测试） | 3 组失败，3 组通过 |
| 修复后：同样 6 组，各 200 次 | 全部通过 |
| `go test -race -count=1 ./internal/ai/adapters/model/openaicompat` | 通过 |
| `CI=true make check` | 0，lint 无问题 |

没有在本机执行：`make integration`（由 #47 与 `main` 的运行执行）、`make ai-eval`、`make ai-eval-live`、`make eer-live`、`make load`。没有独立评审。

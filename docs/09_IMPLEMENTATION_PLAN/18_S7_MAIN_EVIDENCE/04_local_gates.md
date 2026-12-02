# 档案 V1.16 的本机门禁（分支 s7/07-plan-status-and-ct14）

本版有一处 Go 改动：`tests/ai-evaluation/families.go` 把评测族 `ct14` 改为只在脚本上成立，`live_report_test.go` 随之更新（提交 `d924d4d`，基于 `main` `ca71155`）。其余都是档案。下表是档案单元自己执行的命令。环境：WSL Ubuntu 24.04，Go 1.26.8（go.mod 的 toolchain 指令是 go1.26.5），PostgreSQL 16 容器 `brant-pg16-s707`，端口 56765，只为这次脚本化评测建立。时间是 UTC。

| 命令 | 退出 | 记录 |
|---|---|---|
| `go test -count=1 ./tests/ai-evaluation/` | 0 | `TestEveryFamilyStatesWhetherItRunsOnALiveModel`：17 族里 12 族在真实模型套件上运行，5 族只在脚本上成立 |
| `BRANT_PG_CONTAINER=brant-pg16-s707 BRANT_PG_PORT=56765 scripts/dev-postgres.sh` | 0 | 新建容器并应用全部迁移 |
| `CI=true make ai-eval PG_PORT=56765`（脚本化） | 0 | 运行 `20261202T031210Z`，在 `d924d4d` 上，2026-12-02 03:12—03:14：17 族 × 5 次，85／85 通过。`ct14` 在脚本化套件里照常运行（5／5，0 次模型调用）。见 `05_scripted_eval-20261202T031210Z/` |
| `python3 docs/00_START_HERE/tools/build_archive.py`，连续两次 | 0、0 | 两次输出逐文件相同（退出状态与校验数在单元报告里） |
| `CI=true make check` | 0 | 在本版最后一个提交上（退出状态在单元报告里） |

没有执行：`make integration`（Go 改动只在 `tests/ai-evaluation` 的包内，它的单元测试在 `make check` 里）、`make race`、`make ai-eval-live`、`make eer-live`。没有读取或使用模型服务密钥。**`ct14` 改为只在脚本上成立之后，没有运行过真实模型套件**：没有任何一次真实模型运行按新的 12 个适用族计数；三个服装评测族仍然只有脚本化证据。进程日志与 `trace/` 不进本目录。

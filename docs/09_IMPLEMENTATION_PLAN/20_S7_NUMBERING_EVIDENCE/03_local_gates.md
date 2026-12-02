# 代码单元在 `40c041c` 上的本机门禁（分支 s7/10-platform-numbering）

以下命令由代码单元在 2026-12-02 执行，环境是这台主机上的 WSL Ubuntu 24.04、Go 1.26.8 工具链（go.mod 的 toolchain 指令是 go1.26.5，CI 用的也是 1.26.5，代码单元没有这个版本）、PostgreSQL 16 容器 `brant-pg16-s710`（端口 56780，只为这次建立，事后已删除）。三项门禁都在最后一个提交 `40c041c`、干净的工作树上执行。**档案单元没有重跑其中任何一项**；结果取自代码单元的报告，并核对了它三份日志的结尾。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check` | 0 | `go mod verify` 通过；`go mod tidy -diff` 为空；lint `0 issues.`；153 个包 `ok`；dependency-check 223 个包、85 条关系、无违规。此前一次因 Go 代理 502 失败，一次因 `errorlint` 的一处发现失败，`40c041c` 改正了后者 |
| `BRANT_PG_CONTAINER=brant-pg16-s710 BRANT_PG_PORT=56780 scripts/dev-postgres.sh` | 0 | 先以 `main` `3361089` 的 137 个迁移建库，再应用 `brant:000010_pol_number_period`；第二次运行 0 个待应用、138 个已记录 |
| `CI=true make integration PG_PORT=56780 SHARDS=4` | 0 | `internal/bootstrap` 897 个测试分 4 片（235＋213＋209＋240）全部通过，每个恰好一次；其余 222 个包退出 0；墙钟 9 分 21 秒 |
| `CI=true make ai-eval PG_PORT=56780`（脚本化） | 0 | 85 次试次 85 次通过；运行报告的执行包 `q01.agent` 哈希是钉住的 `145cf2ae…251c21`。这是脚本化运行，不是真实模型评测 |

## 证明旧号不变的测试（都在上面的门禁里）

- `docnumber.TestPrefixSequencesFormTheNumbersTheOldCodeFormed`：2,430 个向量由 `3361089` 的旧代码在被删除之前写出（10 个前缀、位宽 4—12、年份 2000、2026、9999、9 个计数值，其中 300 个是耗尽）；平台库逐字节形成同样的号，POL 在同一个值上以同样的代码与路径答耗尽。
- `TestNumbersContinueAcrossThePeriodMigration`（PostgreSQL 16）：一份由 `3361089` 的命令写入、逐行导出的数据（3 个已发布的序列、3 个按年的计数、13 个号）装进由迁移文件 `pol/000001`—`000009` 建的 schema，应用 `000010` 之后：每一行发号记录相同，计数只差列的类型；13 个号按业务引用都找得回；下一个号是 `QT-2026-000010`、`CI-2026-0004`、`PO-2-2026-000000000002`；三个修订的哈希与内容不变。
- 另有周期在序列时区边界上切换、12＋12 个并发发号无重号、耗尽、校验位、号码在公司内唯一、被拒模板 20 例、下游回滚后重试拿回同一个号等测试，名称见代码单元的报告与 `internal/bootstrap/pol_numbering_integration_test.go`。
- 代码单元做过一次变异检查：让序列时区退回 UTC，16 处单元断言与两个集成测试失败，随后恢复。

## 两次用旧代码做的升级演练（临时测试，没有提交）

`3361089` 的源码树发布三个序列、发出 13 个号；本分支的 `brant-migrate` 应用 `000010`；本分支的代码按 13 个业务引用取回同样的号，并接着发出上面三个新号。两次都退出 0；第二次的数据库完全由旧源码树建立与迁移。提交进仓库的测试数据就是这份数据库在迁移之前的导出。

## 依赖

`go.idp.xyz/idp-platform-go v0.1.0-rc.1`，`h1:o+oytSOn+EC5/3iiiSWOdL+CzXTwUeol1Br0ERLH1VQ=`，go.mod 的 `h1:GNtiWs3x+t02hdq6QfuTCKebZwGrlcNiWK5QyEhnTks=`。代码单元以 `GOPROXY=direct`、空的模块缓存下载过一次（前两次因本机代理 502 失败），校验和与 `go.sum`、CI 工作流里钉住的一致。它不带入别的模块。模块里没有许可证文件。

## 没有执行

GitHub Actions（没有推送；工作流里钉住平台库版本的那一步在任何地方都没有跑过）；`make race`、`make ai-eval-live`、`make eer-live`；Go 1.26.5 下的任何门禁。独立评审正在进行，它的结论与之后的修改不在本目录里。

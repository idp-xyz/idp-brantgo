# 结算与报关的列表读取：代码单元的门禁与主导者在合并后的 `ae77c46` 上的门禁

时间都是 UTC。**档案单元没有重跑其中任何一项**；代码单元的结果取自它的报告并核对了日志的结尾（lint、各片的测试数、墙钟、退出），主导者的结果按主导者的话记。日志里不写提交号，提交号按报告。环境是这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链、PostgreSQL 16，每个容器都是 100 个连接，事后连同数据卷删除。

## 主导者在合并后的 `ae77c46` 上（2026-12-16）

`ae77c46` 是主导者把代码 `1e69b7b` 与档案 V1.28 的分支（`42cddbf`，其下是 `ui/ui-reads-a` 的 `b03ab10`）合并的提交：传输层三张表（`httpapi/lists.go`、`lists_test.go`、`openapi.go`）三处冲突，两边都保留，契约重新生成没有差别。本目录的源码快照就是这棵树。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check` | 0 | 主导者的运行 |
| `CI=true make integration PG_PORT=56876 SHARDS=4`（主导者自己的容器，100 个连接） | 0 | `internal/bootstrap` 1068 个测试分 4 片（274 + 263 + 255 + 276），每个恰好一次；其余 222 个包退出 0；墙钟 11 分 57 秒 |

## 代码单元在 `7933c5d` 上（评审轮之后；容器 `brant-pg16-rdb`，端口 56872）

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check`（约 06:06 结束） | 0 | lint `0 issues.`；单元测试通过（`TestStatedReasonsAreTheSourcesLiterals`、`internal/ai/execution` 的钉住值、`TestOpenAPIDocumentMatchesTheTransport` 在其中）；dependency-check 无违规（`check-review-1.log`） |
| `CI=true make integration PG_PORT=56872 SHARDS=4`（约 06:17 结束） | 0 | `internal/bootstrap` “all 1061 tests passed, each exactly once, in its own shard (273 + 262 + 251 + 275)”；其余 222 个包退出 0；墙钟 11 分 11 秒（`integration-review-final.log`） |

## 代码单元在 `1e69b7b` 上（第二次评审之后；同一个容器在端口 56871 重新新建）

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check`（约 06:38 结束） | 0 | lint `0 issues.`；单元测试与钉住值通过（`check-review2.log`）。第一次因一条 lint 发现（`nilerr`）失败，修正后通过 |
| `go test -tags integration -count=1 ./internal/contexts/cnx/... ./internal/transport/httpapi/` | 0 | 13 个包 `ok`（`integration-review2.log`） |
| `go test -tags integration -count=1 -v ./internal/bootstrap/ -run` CNX 与结算相关的 83 个测试 | 0 | 83 个通过，0 个失败，204 秒（同一个日志） |

`1e69b7b` 上没有跑完整的集成；完整的集成在合并后的 `ae77c46` 上由主导者跑了（上面）。更早的树：第一轮的 `bf02350` 上 `make check` 0、集成 1059 个测试与 222 个包，墙钟 11 分 27 秒。

**修正被证明在起作用**（代码单元的变异，每一个都被测试抓住，事后复原）：拿掉对账单与贷项列表 SQL 里的 `Sees` 条件（四个测试失败）；贷项按它的对账单的所有人判定（`TestCreditNoteAndChargeListsFollowTheReadsByID` 12 处失败）；证书列表的继续读满只读一次（集成测试与单元测试都失败）。代码单元在它的容器上量过过滤的代价（20 万行克隆数据，不是门禁）：`order_id`、`commitment_id` 过滤以前 503—1,067 ms，改为半连接后 0.16—1.1 ms；不匹配任何东西的 `q` 37 ms。

## 没有执行

`make ai-eval`（没有改 AI 的包、工具、提示词与能力；`internal/ai/` 与 `reasons.txt` 与 `main` 逐字节相同）、`make race`、`make ai-eval-live`、`make eer-live`、负载、GitHub Actions（这条分支没有推送）；对 `1e69b7b` 的再次评审。进程日志不进本目录。

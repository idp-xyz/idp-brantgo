# STL 读取的后续：代码单元在 `836a4cc` 与 `39cdbdd` 上的门禁

以下命令由**代码单元**在 2026-12-16 执行；环境是这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链、PostgreSQL 16 容器 `brant-pg16-srf`（端口 56877；评审轮由 `scripts/dev-postgres.sh` 重新新建，`max_connections` 100，第一轮的报告没有写连接数；事后连同数据卷 `brant-pg16-srf-data` 删除）。**档案单元没有重跑其中任何一项**；结果取自主导者整理的代码单元报告，并核对了它日志的结尾（lint、各片的测试数、墙钟、退出）。日志里不写提交号，提交号按报告。时间是 UTC。

## 在 `39cdbdd` 上（评审轮之后的最后一个提交）

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check`（约 12:07 结束） | 0 | lint `0 issues.`；单元测试通过（`internal/ai/execution` 的钉住值、`TestOpenAPIDocumentMatchesTheTransport` 在其中）；dependency-check 无违规（`check-review.log`）。**主导者在 `39cdbdd` 上另跑了一次，退出 0** |
| `CI=true make integration PG_PORT=56877 SHARDS=4`（约 12:19 结束） | 0 | `internal/bootstrap` “all 1072 tests passed, each exactly once, in its own shard (275 + 265 + 256 + 276)”；其余 222 个包退出 0；墙钟 12 分 25 秒（含建库）（`integration-review.log`） |

## 在 `836a4cc` 上（第一轮的最后一个提交）

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check`（约 11:28 结束） | 0 | lint `0 issues.`；钉住值通过（`check-final.log`）。**主导者在 `836a4cc` 上另跑了一次，退出 0** |
| `CI=true make integration PG_PORT=56877 SHARDS=4`（约 11:40 结束） | 0 | 1072 个测试（275 + 265 + 256 + 276），每个恰好一次；其余 222 个包退出 0；墙钟 12 分 05 秒（`integration-final.log`） |

**修正被证明在起作用**（代码单元报告的变异，每一个都让测试失败，事后复原）。第一轮：去掉 `commitment_id` 的种类条件；去掉应付调整读取的任一条看见的检查；订单结算位置回到旧规则；期初列表的合计只按本页；去掉期初列表的看见条件。评审轮：去掉扣下合计所需的对账单可见性，或去掉核销与资金记录的可见性；评审的变异 M1（`openingOpen` 对预收给出它的全额），加了一笔部分核销的期初预收之后被抓住。代码单元在它的容器上量过期初列表（800 项，一次性测试，没有提交）：第一页带全部合计 1.07—1.22 秒，以后一页 50 项 97—112 ms、200 项 369—397 ms，50 一页读完 2.56—2.80 秒。

## 没有执行

`make ai-eval`（没有改 AI 的包）、`make race`、`make ai-eval-live`、`make eer-live`、负载、GitHub Actions（这条分支没有推送）；对修改轮的再次评审。这个单元没有迁移。进程日志不进本目录。

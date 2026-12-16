# 在 `b03ab10` 上的本机门禁（分支 ui/ui-reads-a，采购、质检、出运的列表读取）

以下命令由**代码单元**在 2026-12-16 执行，在 `b03ab10`（主导者第三遍的最后一个提交）、干净的工作树上；环境是这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链、PostgreSQL 16 容器 `brant-pg16-rda`（端口 56870，100 个连接；事后由主导者连同数据卷删除）。**档案单元没有重跑其中任何一项**；结果取自主导者整理的代码单元报告，并核对了它日志的结尾（lint、各片的测试数、墙钟、退出）。日志里不写提交号，提交号按报告。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check`（约 06:46 结束） | 0 | lint `0 issues.`；单元测试通过（`internal/ai/execution` 的钉住值在其中）；dependency-check 无违规（`check-review3.log`）。**主导者在 `b03ab10` 上另跑了一次，退出 0** |
| `CI=true make integration PG_PORT=56870 SHARDS=4`（约 06:57 结束） | 0 | `internal/bootstrap` “all 1058 tests passed, each exactly once, in its own shard (272 + 261 + 251 + 274)”；其余 222 个包退出 0；墙钟 11 分 14 秒（含建库）（`integration-review3.log`） |

**更早的树。** 第一轮的 `abe6b7d`：`make check` 0，集成 1056 个测试（272＋261＋249＋274）与 222 个包，墙钟 14 分 26 秒。评审轮的 `8c283a9`：`make check` 0，集成 1058 个测试与 222 个包，墙钟 11 分 16 秒。第二遍的 `15fef3c`：`make check` 0；带 `integration` 标签的 `listquery`、`kernel`、`httpapi` 与 PUR、QLT、CST、TRD、FUL 的包 48 个 `ok`；`internal/bootstrap` 里与列表、检验、出运、承诺等相关的 170 个测试通过；那一遍没有跑完整的集成。

**修正被证明在起作用**（代码单元的变异，每一个都被测试抓住，事后复原）：去掉每个列表 SQL 里的所有人条件、把 `restricted` 固定为假、忽略引用的来源（第一轮）；扫描不把查询当作有过滤（不补页）、有过滤时给出受限的行、把判定不了的受检对象当作读得到、`inspection.get` 与 `quality_release.get` 先问受检对象再判定看不看得见、不比较检验的行版本、扫描的查找只问有效授权、关掉 CST 的 `rfq_id` 路径（评审轮）；界限跟着页大小走、关掉“一个拒绝对所有行都成立”的快速路径（第二遍）。代码单元在它的容器上量过页检查的代价（克隆数据，不是门禁）：`limit=200` 的承诺列表 13 条语句、12 ms；检验列表 815 条语句、338 ms；有过滤、1,000 行都被略去时承诺 44 条语句、44 ms，检验 3,075 条语句、926 ms；没有 `evd.read` 的人看检验走快速路径，13 条语句、12 ms。

## 没有执行

`make ai-eval`（没有改 AI 的包、工具、提示词与能力）、`make race`、`make ai-eval-live`、`make eer-live`、负载、GitHub Actions（这条分支没有推送）；对主导者的第三遍（`57ee93e` 等）的独立评审。进程日志不进本目录。

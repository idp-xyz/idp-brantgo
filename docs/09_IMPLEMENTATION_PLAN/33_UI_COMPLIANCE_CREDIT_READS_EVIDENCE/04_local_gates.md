# 五个页面的读取：两个代码单元的门禁、两次评审与主导者在合并后的 `9d06d01` 上的门禁

时间都是 UTC。**档案单元没有重跑其中任何一项**；代码单元的结果取自它们的报告并核对了日志的结尾（lint、dependency-check、各片的测试数、墙钟、退出），主导者的结果按主导者的话记，并核对了主导者留在暂存目录里的两份日志（`cd-check.log`、`cd-integration.log`）的结尾。日志里大多不写提交号，提交号按报告。环境是这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链、PostgreSQL 16；每个容器都由 `scripts/dev-postgres.sh` 建、100 个连接（CI 的值，负责人 2026-12-09 的决定），事后连同数据卷删除。

## 主导者在合并后的 `9d06d01` 上（2026-12-21）

`9d06d01` 是主导者把 `ui/ui-reads-d`（`174507e`）合并进 `ui/ui-reads-c`（`550649c`）的提交：没有文本冲突；`go run ./tools/openapigen` 重新生成的契约与合并的相同。本目录的源码快照就是这棵树。容器 `brant-pg16-cd`（PostgreSQL 16.12，端口 58897，`max_connections` 100），事后删除。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check` | 0 | lint `0 issues.`；dependency-check “223 packages, 89 allowlisted context relationships … no violations” |
| `CI=true make integration PG_PORT=58897 SHARDS=4`（11:06:40Z—11:18:10Z） | 0 | `internal/bootstrap` “all 1087 tests passed, each exactly once, in its own shard (280 + 267 + 262 + 278)”——`main` 的 1074 个加 `ui-reads-c` 的 7 个与 `ui-reads-d` 的 6 个；其余 222 个包退出 0；墙钟 11 分 30 秒（含建库） |

主导者没有跑：`make ai-eval`（没有改 AI 的包：`git diff --stat d29b41a 9d06d01 -- internal/ai` 为空，档案单元核对过）、`make race`、真实模型与 EER 的套件、负载。

## `ui-reads-c`（CNX 与 PTY 筛查读取的 schema；容器 `brant-pg16-rdc`，端口 56891）

| 树 | 命令 | 退出 | 见到的 |
|---|---|---|---|
| `550649c`（评审轮之后的尖端） | `CI=true make check` | 0 | lint `0 issues.`；单元测试（`TestOpenAPIDocumentMatchesTheTransport`、Q01 工具清单与执行包的钉住值、`internal/ai/execution` 的钉住值在其中）；dependency-check 无违规（`check-review-2.log`） |
| `550649c` | `CI=true make integration PG_PORT=56891 SHARDS=4` | 0 | “all 1081 tests passed, each exactly once, in its own shard (277 + 267 + 259 + 278)”；其余 222 个包退出 0；墙钟 10 分 55 秒（`integration-review-2.log`） |
| `29e081a` | 同一条集成 | **失败** | 三个已有测试（`TestBRC001OrderToSettlementOverHTTP`、`TestCNATSuite05ShipFirstInvoiceLaterRedReversal`、`TestCNATSuite11AllowanceAfterExport`）：没有金额的退税案答成 `"amounts": {"minor_units": 0}`，而它们要的是 `{}`。代码单元按任务 ID 停下这次运行，在 `550649c` 里改为只在写明币种时给出 `minor_units`，重跑这三个与相关测试通过，再跑上一行的全量 |
| `b2afeab`（第一轮的尖端） | `CI=true make check`；`CI=true make integration PG_PORT=56891 SHARDS=4` | 0；0 | lint 0 issues；1080 个测试（276 + 267 + 259 + 278）与 222 个包，墙钟 20 分 15 秒 |

**修正被证明在起作用**（代码单元的变异，每一个都让测试失败，事后复原）：去掉合规检查列表 SQL 里的 `Sees`（20 处失败）；许可证按出运过滤时不认出口批次（3 处）；发票只按候选事实判定过滤（2 处）；许可证有效期边界的六个比较各改一个方向（1 或 2 处）。**量到的代价**（一次性测试，没有提交；约 3,000 行一类、首页 200 项、公司范围的读者、读 7 次，客户端与数据库在同一台主机上）：合规检查 96 → 26 ms，许可证 90 → 9 ms，期初材料 79 → 6 ms（中位数；`measure-before.txt`、`measure-after.txt`）。端口：第一次 `docker run` 绑定 56891 失败（“address already in use”，`ss` 看不到监听者），删掉半建的容器后重跑脚本就绑上了。

## `ui-reads-d`（STL，加 TRD 的一个进程内查找；容器 `brant-pg16-rdd`）

| 树 | 命令 | 退出 | 见到的 |
|---|---|---|---|
| `627c261`（评审轮之后） | `CI=true make check` | 0 | lint `0 issues.`；单元测试与钉住值；dependency-check 无违规（`check-review-final.log`） |
| `627c261` | `CI=true make integration PG_PORT=56892 SHARDS=4` | 0 | “all 1079 tests passed, each exactly once, in its own shard (278 + 265 + 259 + 277)”；其余 222 个包退出 0；墙钟 12 分 38 秒（`integration-review.log`） |
| `174507e`（再评审之后，只加了一个测试文件里的测试） | `CI=true make check` | 0 | lint `0 issues.`（`check-rereview.log`） |
| `174507e` | 六个 `TestRd*` 集成测试（容器在端口 56894 重建：56892 与附近的端口绑定不上，`ss` 看不到监听者） | 0 | 六个都通过（`it-rereview.log`）；主导者要求不跑全量，全量在合并后的树上由主导者跑了（上面） |
| `0efdae5`（第一轮的尖端） | `CI=true make check`；`CI=true make integration PG_PORT=56892 SHARDS=4` | 0；0 | 1077 个测试（277 + 265 + 258 + 277）与 222 个包，墙钟 19 分 33 秒 |

**修正被证明在起作用**：去掉三条信用列表或待决申请里的所有人条件、让经营结果列表把看不见的结果列为受限、把每张订单都当作读得到——测试都失败；评审轮：查询里不用 TRD 的集合时两个经营结果测试都失败；再评审：把排序键改回 `r.updated_at` 时新的 `TestRdOrderResultsNeverReviewedAreListedAtTheEpoch` 失败（游标里出现了费用的时刻）。都事后复原。**量到的代价**（合成的行，`ANALYZE` 之后以 `brant_app` 在行级安全之下 `EXPLAIN (ANALYZE)`，事后删除）：20 万占用的首页 0.10 ms（本人范围 100 行时 20 ms：可见性不走索引）；10 万经营结果、约 3,000 张读得到的订单时 0.1—12 ms；TRD 的集合，10 万张订单里一个团队的约 3,300 张 27 ms、一个人的 2,500 张 26 ms（顺序扫描加哈希连接，报价的所有人上没有索引）；2 万个客户信用根（1.6 万个有版本）每页约 10 ms（哈希连接加取前 N 的排序）；按关闭时间段，改为从时间段的关闭半连接之后 0.1—15 ms（以前 72—155 ms）。`stl/000014` 在单元里原地改过两次，容器因此重建过。

## 两次评审（独立代理，只读，不是人的评审）

- `ui-reads-c` 的 `b2afeab`：没有正确性或可见性缺陷；四个低级问题（每项一次查询、有效期边界没有测、`*_minor` 旁没有最小单位、号码过滤的措辞）在 `d679c2f`、`c590cf8`、`29e081a`、`550649c` 里处理。交接没有记载对这一修改轮的再评审。
- `ui-reads-d` 的 `0efdae5`：一个中等（`order_result.list` 在 SQL 之后才判定 TRD 的可见性，扫描到界限时游标点名调用者读不到的订单的结果，评审者用探查证明），一个低级（客户信用的一项与列表的顺序透露同事信用命令的时刻），几处小问题。按主导者的决定在 `01c5797`（TRD）与 `627c261`（STL）里改了；对 `627c261` 的再评审认为修正正确、没有泄露，找到一处测试缺口，在 `174507e` 里补上。

## 没有执行

`make ai-eval`（两个单元都没有改 AI 的包、工具、提示词与能力）、`make race`、`make ai-eval-live`、`make eer-live`、`make load`、`make drill`；GitHub Actions（这些分支没有推送）；对 `ui-reads-c` 修改轮的再评审（交接里没有）；在大数据上量 CNX 不走索引的过滤。进程日志与代码单元的报告不进本目录（在主导者的交接目录里，不是档案）。

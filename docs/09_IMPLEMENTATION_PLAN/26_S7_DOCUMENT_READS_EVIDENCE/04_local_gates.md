# 在 `1f770a4` 上的本机门禁（分支 s7/12e-reads，MFG、STK、CLM 的 HTTP 读取）

以下命令由**代码单元**在 2026-12-10（UTC，约 04:20—04:55）执行，在 `1f770a4`（读取单元的最后一个提交，评审轮与负责人 2026-12-10 的决定之后）、干净的工作树上；环境是这台主机上的 WSL2 Ubuntu、Go 1.26.8 工具链、PostgreSQL 16 容器 `brant-pg16-s712e`（端口 56840）。**容器由改过的 `scripts/dev-postgres.sh` 新建，没有设 `BRANT_PG_MAX_CONNECTIONS`**：`SHOW max_connections` 在新建时、集成运行之前与之后都是 100（与 CI 相同，代码单元的报告）；事后连同数据卷删除。**档案单元没有重跑其中任何一项**；结果取自代码单元的报告，并核对了它日志的结尾（迁移数、lint、各门禁的退出、集成的测试数与墙钟、评测的合计）。日志里不写提交号，提交号按代码单元的报告。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `scripts/dev-postgres.sh`（容器 `brant-pg16-s712e`，端口 56840，不设 `BRANT_PG_MAX_CONNECTIONS`；评审轮开始时重新新建，约 04:20，下面的门禁都用这个容器） | — | “DONE: 154 applied, 0 already recorded”，再执行一次 “DONE: 0 applied, 154 already recorded”（151 个已有的迁移加 `mfg/000003`、`stk/000003`、`clm/000003`） |
| `CI=true make check` | 0 | lint `0 issues.`；单元测试通过（AI 工具清单与执行包的钉住值在其中，没有变）；dependency-check 无违规。**主导者在 `1f770a4` 上另跑了一次，退出 0** |
| `CI=true make integration PG_PORT=56840 SHARDS=4` | 0 | `internal/bootstrap` “all 1032 tests passed, each exactly once, in its own shard (262 + 255 + 245 + 270)”；其余 222 个包退出 0；墙钟 10 分 39 秒（含建库） |
| `CI=true make ai-eval PG_PORT=56840`（脚本化） | 0 | 运行 `20261210T045345Z`：17 族 × 5 次，85／85 通过；执行包 `q01.agent` 的哈希是钉住的 `145cf2ae…251c21`。`summary.md` 与 `report.json` 原样在 `05_scripted_eval-20261210T045345Z/`。运行自己写明没有执行的：AN12、AN02、负责人操作的试次、真实模型套件。这是脚本化运行，不是真实模型评测 |

**更早的树（不是最后的门禁）。** 评审之前，代码单元在 `a7b8cb2` 上跑过同样的门禁：`make check` 0，集成 1032 个 bootstrap 测试与 222 个包退出 0（墙钟 10 分 57 秒），脚本化评测运行 `20261210T034351Z` 85／85。评审轮里，在 `55e99d9` 上 `make check` 0、集成 1032 ＋ 222 退出 0——那时负责人关于库存流水的决定还没有到，所以不是最后的门禁。

**评审轮的修正被证明在起作用**（代码单元把旧文件放回去跑，事后复原）：

- 看不见的索赔答得与不存在的一样：`unseenAsMissing` 经 HTTP 比较一个调用者看不见的对象与一个不存在的对象的整份回答（去掉关联 ID）——五条按 ID 读取（委外加工单、协作计划、流水、结存、索赔）与三个按号码、`q` 和一个引用过滤收窄的列表。在 `9259a51` 之前的代码上，它在索赔上失败（`path:/args/claim_id` 对 `/claim_id`）。
- 流水时间段的零时刻：`until=0001-01-01T00:00:00Z` 列出空，`from=0001-01-01T00:00:00Z` 列出全部，`from = until`（零与非零）和 `from > until` 在 `/until` 被拒。在 `b50fe29` 之前的代码上，这些情形失败。

**在演示数据上的一次运行（不是测试）。** 主导者用 `scripts/pg-prepare.sh` 把 `mfg/000003`、`stk/000003`、`clm/000003` 应用到负责人演示数据库的一份副本上：第一次 3 个已应用，第二次 0 个。主导者另外说明：在演示数据里，只有持有包含 `mfg.read`、`stk.read`、`clm.read` 的岗位模板的操作者能用这些读取；手工授权的演示操作者不能。（十五个人工岗位模板都持有这三项权限，档案单元对照了 `internal/foundation/authorization/roles_gen.go`。）

## 这些门禁里证明了什么（测试在 `internal/bootstrap` 的 `mfg_list_`、`stk_list_`、`clm_list_`、`document_read_schema_` 各文件与 `internal/transport/httpapi/lists_test.go`）

- **列表与按 ID 读取看到的一样**：三个上下文各一个性质测试，对每个调用者（公司、团队与本人数据范围，另一个租户的同名公司，团队范围的 AI 身份，公司范围的系统身份）比较列表与按 ID 读取，顺序、逐成员相等、每个过滤（MFG 18 种、STK 23 种、CLM 13 种情形）、过滤不放宽可见范围、逐页翻；没有团队的所有人的对象，团队范围的调用者看不见。团队范围而没有团队的身份不能建立（授权与数据库约束都拒绝）。
- **库存流水按它自己的所有人可见**（`1f770a4`）：看得见一份结存的人读得到结存，读不到别人在上面的流水——按 ID、列表与进程内的“一份结存的流水”都是；出运出库与交接的各段对看不见它们所有人的调用者是 NOT_FOUND，进程内与经 HTTP 都是，回答与不存在的相同；从别人的入库层出库的流水给层 ID 而不给 `layer_movement_id`，经 HTTP 它的分配恰好有 `amount_minor、currency、layer_id、minor_units、quantity` 五个成员；看得见那条入库的调用者得到它的 ID。
- **号码**：在测试的编号规则下，入库单、出库单、库存调整单取 GRN、GIN、SAJ 开头的号，出运出库与交接没有号；三个列表按号精确过滤。
- **经 HTTP 合乎它们的 schema**：每个列表整体、所有过滤同时收窄、空的、逐页带游标；每条按 ID 读取对每个对象；每个回答对照 OpenAPI 的 200 schema（没有未命名的成员、必需的都在、类型、没有空字符串）；schema 里每个成员都在某个真实回答里出现过。
- **传输层**：没有装配上下文时八条路由答 404；装配了要令牌（401）；三个列表在问上下文之前拒绝别的列表的过滤、未知、重复或空的参数与 1—200 之外的 `limit`（422 `SCHEMA_INVALID`，不记审计）；上下文拒绝的查询记入审计；没有读取权限答 `PERMISSION_DENIED`。

## 没有执行

GitHub Actions（这条分支没有推送）；`make race`、`make load`、`make drill`、`make ai-eval-live`、`make eer-live`；在租户自己的数据库上发布这三个迁移；工作台页面（在前端仓库）。进程日志与评测的 `trials/` 不进本目录。

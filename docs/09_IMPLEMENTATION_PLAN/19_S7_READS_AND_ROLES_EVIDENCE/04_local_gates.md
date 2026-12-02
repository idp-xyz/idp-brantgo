# 档案 V1.17 归档之前的本机命令（分支 s7/08-ext-read-and-catalogue）

本版的 Go 改动：`internal/foundation/authorization/roles_gen.go`（由 `make roles` 从岗位模板文件重新生成）、四个新测试、`cmd/brant-admin/main.go` 的一段使用说明（只有注释）。基于 `main` `84139d1`。其余都是设计源与档案。下表是档案单元在写本目录之前自己执行的命令。环境：WSL Ubuntu 24.04，Go 1.26.8（go.mod 的 toolchain 指令是 go1.26.5），PostgreSQL 16 容器 `brant-pg16-s708`，端口 56770，只为本版建立。时间是 UTC，2026-12-02。

| 命令 | 退出 | 记录 |
|---|---|---|
| `python3 docs/00_START_HERE/tools/build_archive.py`，在 `84139d1` 上，改动之前 | 1 | 两项失败：读取目录缺 #25 的六条读取；18 号目录的源码快照与 #25 之后的源码不一致。这是本版要改正的起点 |
| `BRANT_PG_CONTAINER=brant-pg16-s708 BRANT_PG_PORT=56770 scripts/dev-postgres.sh` | 0 | 新建容器并应用全部 137 个迁移 |
| 三个新测试，在岗位模板改动**之前** | 1、1、1 | `TestEveryHumanTemplateReadsThePluginState`：14 个模板不持有 `ext.read`；`TestATemplateChangeReachesAnActorWhenItsRolesAreAssignedAgain`：重新分配后仍不持有；`TestEveryHumanTemplateReadsThePluginStateAndOnlyTheAdministratorChangesIt`：14 个模板的持有人读 `/ext/plugins` 得 403 `PERMISSION_DENIED` |
| 同样三个测试与 `TestTheQ01AgentTemplateIsWhatItsPinsWereTakenOn`，改动**之后** | 0 | 15 个模板的持有人都读到管理员设定的状态（`disabled`、`active`、`draining_readonly`）；其余 14 个执行 `plugin.enable`、`plugin.enter_readonly`、`plugin.disable` 得 403 `PERMISSION_DENIED`，激活行不变；持 `ai_q01_agent` 的 AI 身份读 `/ext/plugins` 得 403 |
| 变异检查：临时给 `merchandiser` 加 `plugin.enable` 后重新生成 | 1、1 | 目录测试与 HTTP 测试都失败（跟单启用了插件）；随后恢复，生成文件与恢复前逐字节相同 |
| `ai_q01_agent` 改动前后的比较 | — | 源文件里它的那一段与 `roles_gen.go` 里它的那一行，改动前后 SHA-256 相同（值在 `01_environment.json`）；`git diff 84139d1 HEAD -- internal/ai tests/ai-evaluation` 为空 |
| 钉住值测试，改动之前与之后各一次 | 0、0 | `TestQ01ToolListIsPinned`、`TestGenericQ01BundleHashIsTheOneTasksInFlightRecorded`、`TestGenericQ01BundleHashOfTheLiveProfileIsUnchanged`、`TestApparelToolListAgainstQ01`（服装工具清单与执行包两个值）、`TestAnApparelTaskStopsWhenThePluginIsNotTheOneItStartedUnderAPPT09`、`TestQ01IsTheAgentTemplate`、`TestSchemaStatesWhatADraftNeeds`；三个放钉住值的测试文件没有改 |
| `CI=true make check`，在 `b5aa626` 的 Go 树上 | 0 | 06:11 UTC；lint 0 issues，152 个包 ok。此前一次因新测试的 gofmt 格式退出 2，改正后通过 |

本目录最初写成之后，在档案提交 `d42dbd9` 上执行的（同日追加记录；此后本版只有下面那一次文档提交，Go 源码与测试读取的三份设计 JSON 没有再变）：

| 命令 | 退出 | 记录 |
|---|---|---|
| `python3 docs/00_START_HERE/tools/build_archive.py`，在 `d42dbd9` 上 | 0 | 58 项检查全部 PASS，工作树无改动；此前在未提交的同一份源上连续两次构建，`docs/` 下全部文件逐个相同 |
| `CI=true make check`，在 `d42dbd9` 上 | 0 | lint 0 issues，152 个包 ok |
| `CI=true make integration PG_PORT=56770 SHARDS=4`，在 `d42dbd9` 上 | 0 | 06:17—06:26 UTC；`internal/bootstrap` 887 个测试分 4 片（232＋212＋207＋236）全部通过，每个恰好一次；其余 221 个包退出 0；没有 SKIP；墙钟 8 分 54 秒 |
| `CI=true make ai-eval PG_PORT=56770`（脚本化），在 `d42dbd9` 上 | 0 | 运行 `20261202T062637Z`，17 族 85 次试次 85 次通过。这是脚本化运行，不是真实模型评测；它的 `summary.md` 与 `report.json` 没有复制进本目录 |

容器 `brant-pg16-s708` 与它的卷在这些运行之后已删除。追加的文档提交上只执行了连续两次构建档案与 `CI=true make check`，退出状态在单元报告里。

**同日追加（设计 5.1 的插件门禁，只改文档）。** 依据有两个，都不是档案单元自己的运行：一是工作台 2026-12-02 在一个真实租户上的走查（由主导者转述：插件 `disabled` 时 `cost_bom.save_draft`、`cost_bom.verify`、`item.save_draft`、`item.confirm`、`sample.save_draft`、`sample.approve` 提交成功，`rfq.save_draft` 答 422 `PLUGIN_NOT_ENABLED`，路径 `/args/document_profile`），走查的记录不在本档案里；二是档案单元逐命令读代码，核对 `plugin.RequireActive` 与 `plugin.ReadActivation` 的全部调用点，结果写在设计文件 5.5 的表里，与走查看到的一致。档案单元**没有**为此执行新的测试，也没有在停用插件的公司上重放这些命令；仓库里已有的测试覆盖其中两条拒绝（`rfq.save_draft` 与 `cost_scenario.evaluate`，见 `s7_apparel_chain_http_integration_test.go` 的 `newApparelWork`）。没有改 Go 代码、测试或迁移，本目录的源码快照不变。

没有执行：`make race`、`make ai-eval-live`、`make eer-live`。没有读取或使用模型服务密钥。没有在真实租户的数据库上演练“升级后重新分配岗位”：它由上表的集成测试证明。工作台在另一个仓库，它的页面、测试与浏览器回归都不是本目录的证据。进程日志与 `trace/` 不进本目录。

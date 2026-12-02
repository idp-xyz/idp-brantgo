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

在本目录写成之后、在本版最后一个提交上执行的：`CI=true make check`、`CI=true make integration PG_PORT=56770 SHARDS=4`、`CI=true make ai-eval PG_PORT=56770`（脚本化）与连续两次构建档案。它们的退出状态在单元报告里，**不在档案里**。

没有执行：`make race`、`make ai-eval-live`、`make eer-live`。没有读取或使用模型服务密钥。没有在真实租户的数据库上演练“升级后重新分配岗位”：它由上表的集成测试证明。工作台在另一个仓库，它的页面、测试与浏览器回归都不是本目录的证据。进程日志与 `trace/` 不进本目录。

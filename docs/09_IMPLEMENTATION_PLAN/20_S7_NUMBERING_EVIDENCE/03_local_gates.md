# 代码单元在 `31dd7b3` 上的本机门禁（分支 s7/10-platform-numbering）

以下命令由代码单元在 2026-12-02 执行，环境是这台主机上的 WSL Ubuntu 24.04、Go 1.26.8 工具链（go.mod 的 toolchain 指令是 go1.26.5，CI 用的也是 1.26.5，代码单元没有这个版本）、PostgreSQL 16 容器 `brant-pg16-s710`（端口 56780，评审轮里因迁移文件改动而重建，事后已删除）。三项门禁都在评审轮之后的最后一个提交 `31dd7b3`、干净的工作树上执行。**档案单元没有重跑集成与评测**；结果取自代码单元的报告，并核对了它三份日志的结尾。评审之前在 `40c041c` 上的同样三项门禁也都退出 0（集成 897 个测试），不再细列。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check` | 0 | lint `0 issues.`；153 个包 `ok`；dependency-check 223 个包、85 条关系、无违规，其中有评审轮新加的规则：平台库只许 `adapters/docnumber` 引用。主导者在 `31dd7b3` 上另跑了一次，退出 0 |
| `CI=true make integration PG_PORT=56780 SHARDS=4` | 0 | `internal/bootstrap` 900 个测试分 4 片（236＋213＋211＋240）全部通过，每个恰好一次；其余 222 个包退出 0；墙钟 8 分 54 秒 |
| `CI=true make ai-eval PG_PORT=56780`（脚本化） | 0 | 85 次试次 85 次通过；执行包 `q01.agent` 的哈希是钉住的 `145cf2ae…251c21`；没有钉住值移动。这是脚本化运行，不是真实模型评测 |

## 证明旧号不变的测试（都在上面的门禁里）

- `docnumber.TestPrefixSequencesFormTheNumbersTheOldCodeFormed`：2,430 个向量由 `3361089` 的旧代码在被删除之前写出；平台库逐字节形成同样的号，POL 在同一个值上以同样的代码与路径答耗尽。
- `TestNumbersContinueAcrossThePeriodMigration`（PostgreSQL 16）：由 `3361089` 的命令写入、逐行导出的数据（3 个已发布的序列、3 个按年的计数、13 个号；装进两个租户的三家公司）经迁移之后，每一行发号记录相同，计数只差列的类型；13 个号按业务引用都找得回；下一个号是 `QT-2026-000010`、`CI-2026-0004`、`PO-2-2026-000000000002`；修订的哈希与内容不变。迁移按 `brant-migrate` 的方式应用。
- 前缀＋位宽写法的请求哈希与内容哈希同 `main`：`TestPrefixSequenceDraftsHashAsBeforeTemplates`、`TestPublishedPrefixSequencesHashAsStored`。

## 评审轮新增的测试

- `config.TestFormatsThatCanFormTheSameNumber`：判定规则的 23 对，正反两个方向。
- `TestFormatsThatCanFormTheSameNumberAreNotPublished`（PostgreSQL 16）：会相撞的规则不予发布，被取代与已退役的修订仍然算数，允许的几种情形照常发布，两份会相撞的草稿同时发布时只有一份成功。
- `TestFormatsThatCollidedBeforeTheRuleKeepIssuing`（PostgreSQL 16）：规则之前就已相撞的三份规则不再以 `VERSION_CONFLICT` 卡住，各自取下一个空号，事件记下跳过的数与占着的规则；上限与容量；同样的格式不再予以发布。
- `TestNumberIssueRefusesAnUnregisteredDocumentType`、`TestPeriodMigrationWaitsForAnIssueInFlight`（迁移等待正在进行的发号）、`docnumber.TestTheLibrarysNumbersAreTheTextsOfTheirFormat`（领域里的位置就是平台库渲染的号码，924 个号）、`dependency-check.TestConfinedModulesHaveOneImporter`。
- 去掉的：`TestADocumentNumberIsUniqueInTheCompany`（它把“相撞即卡死”当作预期）。

## 两次用旧代码做的升级演练（临时测试，没有提交；在评审之前的 `40c041c` 上）

`3361089` 的源码树发布三个序列、发出 13 个号；本分支的 `brant-migrate` 应用 `000010`；本分支的代码按 13 个业务引用取回同样的号，并接着发出上面三个新号。两次都退出 0。评审轮里迁移文件加了两条 `LOCK TABLE`，这两次演练没有在改后的文件上重做；改后的文件由上面的连续性测试与等待测试覆盖。

## 26 个默认模板的相撞核对（档案单元，2026-12-02）

设计文件第 02 章的 26 个默认模板（按年 `前缀-{yyyy}-{seq:6}`，按月 `前缀-{yyyy}{mm}-{seq:5}`）用两个**没有提交**的临时单元测试核对过：领域包里对每个模板调用 `checkNumberTemplate`、对 325 对调用 `config.CanCollide`（两个方向），0 对相撞，并用一对同模板不同类型的规则确认该函数确实报相撞；适配器包里对每个模板调用 `docnumber.Check`（平台库接受模板，推出的重置周期与表里写的相同），并确认页面上印的示例号是该格式的号码。两个测试都退出 0，之后删除。构建器另有一项检查按同样的位置规则在每次构建时重比。

## 升级须知（迁移 `pol/000010`）

迁移把计数与发号记录的列 `year` 原地改成 `period`（类型由整数变文本并改名），这是仓库里第一次给列改名。

- 应用它时 `brant-api` 与全部 `brant-worker` 必须停着。
- 迁移之前的二进制读写 `year`，在新结构上发不出号；带着迁移的二进制读写 `period`，在旧结构上发不出号。两者不能混用，要一起部署。
- 迁移之后要把二进制退回去，只能恢复数据库。
- 迁移先后以 `ACCESS EXCLUSIVE` 锁住 `number_counter` 与 `issued_number` 并重写两张表；`brant-migrate` 不设 `lock_timeout`。
- 仓库里没有一份写明“先停服务”的部署流程，所以写在迁移文件的开头、设计文件第 03 章与这里。

## 依赖

`go.idp.xyz/idp-platform-go v0.1.0-rc.1`，`h1:o+oytSOn+EC5/3iiiSWOdL+CzXTwUeol1Br0ERLH1VQ=`，go.mod 的 `h1:GNtiWs3x+t02hdq6QfuTCKebZwGrlcNiWK5QyEhnTks=`。代码单元以 `GOPROXY=direct`、空的模块缓存下载过一次（前两次因本机代理 502 失败），校验和与 `go.sum`、CI 工作流里钉住的一致。它不带入别的模块。模块里没有许可证文件。

## 没有执行

GitHub Actions（没有推送；工作流里钉住平台库版本的那一步在任何地方都没有跑过）；`make race`、`make ai-eval-live`、`make eer-live`；Go 1.26.5 下的任何门禁；在真实租户的数据库上应用迁移 `pol/000010`。

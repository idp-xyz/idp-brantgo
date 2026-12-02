# 代码单元在 `7ce1556` 上的本机门禁（分支 s7/11-numbering-config）

以下命令由代码单元在 2026-12-02 执行，环境是这台主机上的 WSL Ubuntu 24.04、Go 1.26.8 工具链（go.mod 的 toolchain 指令是 go1.26.5）、PostgreSQL 16 容器 `brant-pg16-s711`（端口 56790，只为这次建立，事后已删除）。三项门禁都在最后一个提交 `7ce1556`、干净的工作树上执行。**档案单元没有重跑其中任何一项**；结果取自代码单元的报告，并核对了它三份日志的结尾。

| 命令 | 退出 | 见到的 |
|---|---|---|
| `CI=true make check` | 0 | `go mod verify` 通过；`go mod tidy -diff` 为空；lint `0 issues.`；153 个包 `ok`；dependency-check 无违规 |
| `BRANT_PG_CONTAINER=brant-pg16-s711 BRANT_PG_PORT=56790 scripts/dev-postgres.sh` | 0 | 第二次运行应用了 `brant:000011_pol_number_listing` |
| `CI=true make integration PG_PORT=56790 SHARDS=4` | 0 | `internal/bootstrap` 910 个测试分 4 片（237＋215＋214＋244）全部通过，每个恰好一次；其余 222 个包退出 0；墙钟 9 分 49 秒 |
| `CI=true make ai-eval PG_PORT=56790`（脚本化） | 0 | 85 次试次 85 次通过；执行包 `q01.agent` 的哈希是钉住的 `145cf2ae…251c21`；没有钉住值移动。这是脚本化运行，不是真实模型评测 |

## 这些门禁里证明了什么（测试名见代码单元的报告与 `internal/bootstrap/pol_numbering_reads_integration_test.go`）

- **预览说的就是发号发出的**：`TestThePreviewSaysWhatTheNextIssueIs`——五种规则各发三次，每次预览给出的号就是随后发出的号；本期最后一个号就是最后发出的号，再发即耗尽，两边同样的代码、路径与理由；下一期起点的前一微秒仍是旧周期；预览不动计数、不存号、不写事件。
- 草稿、过期与已退役修订的预览给出的拒绝就是 `number.issue` 的拒绝；格式早先相撞的规则，预览给出的跳号数与占用者就是发号与事件里的；预览对会否相撞的判断与 `config.publish` 随后的回答逐例相同（17 例）。
- 标准方案按目录读取给出的参数保存并由第二人发布（24 份草稿）；另一家公司看不到。
- 计数与已发号码的读取：顺序、过滤、翻页、成员；没有 `pol.read` 时四条读取都是 `PERMISSION_DENIED`，只有 `pol.read` 时四条都答。
- 经 HTTP：每个回答满足它在 OpenAPI 里的 schema；目录读到的 `standard_draft` 原样被 `config.save_draft` 接受。
- 岗位：九个持有 `number.issue` 的岗位模板各自取得一个号，其余六个人工岗位与 Q01 代理被拒（经 HTTP 与 OIDC 令牌，岗位按租户的方式分配）。
- 目录与代码一致：登记的 26 个类型就是目录的 26 行，并与设计文件的数据逐行相等；“今天取号”的类型就是代码里调用 `IssueNumber` 的那几个上下文的类型。

## 没有执行

GitHub Actions（这条分支没有推送）；`make race`、`make ai-eval-live`、`make eer-live`；Go 1.26.5 下的任何门禁；在真实租户的数据库上应用迁移 `pol/000011` 或重新分配岗位；工作台页面的任何运行。

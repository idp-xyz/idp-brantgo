# 本机门禁与演练

WSL2 Ubuntu，20 核、62 GiB 内存（#67 时为 31 GiB）；测试容器 `max_connections` 100，事后删除。#48—#63 用 Go 1.26.5／1.26.8 与 PostgreSQL 16.12，#64 起用 PostgreSQL 16.16，#65 起用 Go 1.26.12。同一台机器上同时有别的项目在运行。

| 树 | 命令 | 退出 | 见到的 |
|---|---|---|---|
| `943dd6f` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,106 个测试各一次，其余包 224 个；0 失败，0 跳过 |
| `333ffdc6` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,119 个测试各一次，其余包 1,821 个测试；0 失败，0 跳过 |
| `d52e6c9` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,137 个测试各一次，其余包 230 个；0 失败，0 跳过。测的是最后一处修正（长附件名折行）之前的树，之后重跑了邮件的测试 |
| `749c956` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,155 个测试各一次，其余包全部；0 失败，0 跳过 |
| `2c1256de` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,172 个测试各一次，其余包 233 个；0 失败，0 跳过 |
| `8a2eb25c` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,185 个测试各一次，其余包 235 个；0 失败，0 跳过 |
| `0c6cbbb` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,197 个测试各一次，其余包 247 个；0 失败，0 跳过；ICO 的 12 个集成测试另在 `-race` 下通过 |
| `6ec70df4` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,197 个测试各一次，其余包 1,975 个测试；0 失败，0 跳过 |
| `d19f2cb5` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,214 个测试各一次，其余包 1,992 个测试；0 失败，0 跳过 |
| `80f00f07` | `CI=true make check`；全量集成 | 1 | 3,355 通过，**8 失败**，0 跳过。八个断言的是这一批改掉的规则或没有算进新成员；`cab4635e` 只改这些测试，八个在它上面通过，全量由 GitHub Actions 在 `cab4635e` 上再跑一次（34/34） |
| `37f99b5a` | `CI=true make check`；全量集成 | 1 | 3,418 通过，**3 失败**，0 跳过。一个是订单快照的读取测试没有算进期初订单的两个成员；两个是合成演示里发布银行账户的人缺新要求的权限。`688a8c7b` 改了这两处，三个在它上面通过，全量由 GitHub Actions 在 `688a8c7b` 上再跑一次（34/34） |
| `883171cc` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,295 个测试各一次，其余包 2,152 个测试；0 失败，0 跳过。测的是整理提交之前的同一棵树 |
| `cab4635e` | `govulncheck ./...` | 0 | 代码够得着的公开漏洞 0 个（升级 Go 与三个模块之前 23 个） |
| `68938abb` | `make ai-eval`；`make ai-eval-rehearsal` | 0 | 脚本化 17 族 85/85；实跑程序对着按手写规则应答的假服务排练通过，没有问过模型 |
| `e6bbf0ad` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,303 个测试各一次，其余包 2,163 个测试；0 失败，0 跳过。前一次在 `e54d79ee` 上 1,301／1,303：一项是新成员没有登记进读取的结构检查，一项是两个人同时导入同一份银行流水时理由说错，都已改正 |
| `497c0e02` | `CI=true make check`；全部停止测试，竞态检测，12 遍 | 0 | 0 失败。只改一个测试；全量集成没有在本机重跑，GitHub 上 34／34（含全部竞态分片） |
| `b8387e6d` | `govulncheck ./...`（2026-12-23） | 0 | No vulnerabilities found |
| `ef8472d（idp-brant-web）` | 锁文件里 241 个公开包和版本，对 npm 的公告查（2026-12-23）；自带的 `@idpxyz` 组件包没有查 | 0 | 0 条公告 |
| `2f868f5` | `CI=true make check`；golangci-lint 带 `eerlive` 标签 | 0 | 0 个问题。只加实跑测试并改一处注释；全量集成没有在本机重跑，GitHub 上 34／34 |
| `bdad0f0` | `go test ./internal/kernel/ -fuzz …`，两个模糊测试各 30 秒 | 0 | 25,500,966 次与 15,342,551 次，没有反例 |
| `bdad0f0` | `CI=true make check` | 0 | 0 个问题。只改了帮助文字与运行手册，全量集成没有在本机重跑 |
| `e0a0f91` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,304 个测试各一次，其余包 2,165 个测试；0 失败，0 跳过 |
| `7f4d2b7` | `make ai-eval-rehearsal`；`make ai-eval`，每族 2 次 | 0 | 12／12；34／34。排练第一次没有启动（端口被占），重跑通过 |
| `7f4d2b7` | `make ai-eval-live`，gpt-5.5 | 0 | 12 个适用族都是 5／5，两次运行合起来（第一次在 eaafde7）；在 10_live_model |
| `773df0b2` | `CI=true make check`；全量集成（第一次） | 1 | `internal/bootstrap` 1,306 个测试里 1,304 个通过，2 个失败；其余包 2,175 个测试通过。失败的是两处读取接口与响应结构的核对：新字段没有登记为样例走不到，也没有别处核对。远程检查同样失败。5c04f8c2 改了这两处测试，并在来料加工的整条链上核对新字段；产品代码没有改 |
| `5c04f8c` | `CI=true make check`；全量集成 | 0 | `internal/bootstrap` 1,306 个测试各一次，其余包 2,175 个测试；0 失败，0 跳过 |
| `bbc8727（idp-brant-web）` | `pnpm run e2e`，后端 `53c3204` | 0 | 393 项通过，0 项失败，4 项 NOT EXECUTED；12 分 31 秒；在 11_browser_regression_v1.46 |
| `5240422` | `make check`；全量集成 | 0 | `internal/bootstrap` 1,307 个测试各一次，其余包 2,176 个测试；0 失败，0 跳过。此前一次因为终端断线被挂断，没有跑完，不算 |
| `2a5fa69（idp-brant-web）` | `pnpm run e2e`，后端 `5240422` | 0 | 402 项通过，0 项失败，4 项 NOT EXECUTED；13 分 18 秒；在 12_browser_regression_v1.47。此前一次走了 6 项，因为本机网络接口变动停下（见执行报告第 13.1 节） |
| `0c53415` | `make check`；全量集成 | 0 | `internal/bootstrap` 1,307 个测试各一次，其余包 2,176 个测试；0 失败，0 跳过 |
| `c55b63e（idp-brant-web）` | `pnpm run e2e`，后端 `0c53415` | 0 | 403 项通过，0 项失败，4 项 NOT EXECUTED；14 分 45 秒；在 13_browser_regression_v1.48 |
| `fa16fc8` | `make check`；全量集成 | 0 | `internal/bootstrap` 1,308 个测试各一次，其余包 2,176 个测试；0 失败，0 跳过 |
| `59ad7c9（idp-brant-web）` | `pnpm run e2e`，后端 `fa16fc8` | 0 | 404 项通过，0 项失败，4 项 NOT EXECUTED；13 分 42 秒；在 14_browser_regression_v1.49 |

## 演练

| 做了什么 | 树 | 见到的 |
|---|---|---|
| 中继的参照负载（16+16 用户，2 个 worker，50 秒，本机，主机上有别的任务） | `fc95ff6` | 改之前 P95 9.456 s；每个 worker 8 条通道 0.845 s，4 条 0.932 s；0 失败，0 死信 |
| `make oidc-drill`（Keycloak 26.8.2） | `d19f2cb5` | 35 种情形全部通过 |
| 发布包 `0.9.0-batch2` | `cab4635e` | 做两遍字节相同，sha256 `5c797bd2…00f5`，37.4 MiB |
| `scripts/dr-drill.sh run`：整套丢失再装回来 | `cab4635e` | 45.4 秒后第一条命令成功；8,604 条已应答的命令丢了 504 条（最后 5.3 秒）；没有一个单据号指两张单据，跳过 58 个号；静止时的副本与原库 352 张表 23,015 行逐行相等 |
| `brant-admin tenant`：合成租户退场 | `cab4635e` | 导出 22,806 行、350 张表、530 份原件并逐行核对；到期前清除被拒绝，写明理由后清除 104 张表的 22,806 行；另一家租户的 25 条授权与 713 张订单没有少 |
| 工作台的浏览器回归 `pnpm run e2e`（网页 `f775ac6`，合并后 `402c6fd`） | `1a49e263` | 283 项通过，0 项失败，35 项按计划 NOT EXECUTED，428 秒；报告在 05_browser_regression |
| 中继的参照负载重跑：全新的 PostgreSQL 16.16，16＋16 三次、32＋32、64＋64（2 个 worker），8＋8、16＋16（1 个 worker），每档 50 秒，本机，主机上有别的任务 | `1a49e263` | 16＋16 的中继 P95 0.825、0.829、0.847 秒；32＋32 1.030 秒；64＋64 1.850 秒；1 个 worker 0.966、0.968 秒；失败 0，死信 0；报告在 06_relay_load |
| 工作台的浏览器回归 `pnpm run e2e`（网页 `ea75642`，合并后 `b0f6efa`） | `084e22fb` | 381 项通过，0 项失败，4 项按计划 NOT EXECUTED，642 秒；报告在 07_browser_regression_v1.40 |
| 工作台的浏览器回归 `pnpm run e2e`（网页 `ce4ee95`，合并后 `4cf26af`） | `6b891c33` | 389 项通过，0 项失败，4 项按计划 NOT EXECUTED，643 秒；报告在 08_browser_regression_v1.41 |
| 从 `idp-brant-web` 的私有远端新克隆一份，装依赖、类型检查、单元测试、构建 | `4cf26af` | 171 个文件 1,952 项测试通过，构建成功；CI 的第一次运行 51476568722 与合并后 `main`（`ef8472d`）的运行 51476901948 成功 |
| `make eer-live`，对自己的一套 EER | `2f868f5` | 退出 0：对真实 EER 的 10 项全部通过，没有跳过；摘要在 09_eer_own_runtime.md |

没有执行：

- AN12（真实脱敏询价与人工基线）与负责人亲自操作的试次；`gpt-5.5` 以外的模型的全部族
- EER 运行 Brant 自己的步骤：Brant 没有供它调用的连接器；没有在共用的 TELOS 平台上重跑
- 独立 Linux 与 NVMe 主机上的 16+16 参照负载
- 客户自己的登录服务、真实邮件服务商、真实银行的流水文件、金税、单一窗口、外汇申报
- 真实客户的迁入、试点与退场
- 第二个机房里的恢复

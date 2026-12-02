# S7 本机门禁（2026-11-26 19:10—19:20 UTC，UTC+8 为 2026-11-27，分支 s7/03-apparel-plugin，尖端 4e0926b）

`4e0926b` ＝ `main`（`6d3e9a2`）＋ S7-03 的单元 A、B、C 及其评审修复 ＋ S7-04 及其评审修复。**它没有推送，也不在 `main` 上**（2026-12-01 复核：GitHub 上没有这个提交，也没有这个分支，`main` 仍是 `6d3e9a2`）。 所以下表全部是本机结果（E2），没有任何远程 CI 记录。

环境：WSL Ubuntu 24.04，Go 1.26.8（go.mod 的 toolchain 指令是 go1.26.5），PostgreSQL 16 容器 `brant-pg16-s703m`，端口 56748。门禁由 S7-04 单元在集成分支上执行，主导者记录。档案单元没有重跑集成与评测，也没有动这个容器；数字取自主导者的记录与 S7-04 单元报告（补记 3），并与交接目录里的运行摘要核对过。进程日志不在本目录。

| 门禁 | 退出 | 记录 |
|---|---|---|
| `CI=true make check` | 0 | golangci-lint 0 项；dependency-check 222 个包，无违规（当时允许清单为 82 条关系） |
| `CI=true make integration PG_PORT=56748 SHARDS=4` | 0 | 19:10—19:18 UTC。881 个 bootstrap 测试各恰好一次（228＋212＋206＋235），另 221 个包；0 FAIL，0 SKIP；墙钟 7 分 56 秒 |
| `CI=true make ai-eval PG_PORT=56748` | 0 | 运行 20261126T191836Z：17 族 × 5 次，85／85 通过。见 `05_scripted_eval-20261126T191836Z/` |

各单元在自己的分支上还各跑过一次完整门禁（单元报告里有）：单元 A `78a152c`（823 个 bootstrap 测试）、单元 B `cb5bcbf`（831）、单元 C `fe004da`（860）与 `46977dd`（867）、S7-04 `66f7552`（857）、`44e0b10`（868）、`a8566b8`（874）。这些是中间树，不是本目录快照的树。

脚本化评测的归属：

- 17 族里，13 族适用于真实模型（normal、an01、an03、an04、an05、an06、an07、an09、an10、an11、ct14、apparel、apparel_sample），4 族只在脚本上成立（an08、reads、feedback、apparel_ct14）。
- 三个新族 apparel、apparel_sample、apparel_ct14 **只有这次脚本化运行**。没有任何一次真实模型运行包含它们：`make ai-eval-live` 自 S7-04 起没有执行过。
- `ct14` 与 `apparel_ct14` 一样，按构造不发起模型调用（任务在询问模型之前暂停）。`apparel_ct14` 因此登记为只在脚本上成立；`ct14` 仍登记为适用，因为已归档的真实模型证据（`11_S4_EVIDENCE`、`15_S6_EVIDENCE`）把它计为适用族，那些证据不改。是否把 `ct14` 也改为只在脚本上成立，待负责人决定。
- 脚本化运行用的是脚本模型 `scripted-q01-v1`，执行包 `q01.agent` 的 SHA-256 是 `145cf2ae0bfa319c568745adfdb43f49fd849f56432ee307da32dc5776251c21`（与 S7 之前相同）；worker 另登记了 `q01.agent.apparel` `78516810c80fcd7a799d657dbc325ecfad661cf138ad80a40a00d1a08c5cc095`（见 S7-04 单元报告；摘要文件只写第一个）。

没有执行：GitHub Actions（S7-03、S7-04 的任何提交）、`make race`、`make ai-eval-live`、`make eer-live`、工作台的浏览器回归、真实服装客户与真人签核。

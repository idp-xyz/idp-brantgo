# 对自己的一套 EER 的实跑（S4-05）

2026-12-23（UTC 12-24 01:0x），本机，WSL2。树：`2f868f5`（拉取请求 #74）。命令：`make eer-live PG_PORT=55471`，退出 0；对真实 EER 的 10 项全部通过，没有跳过。

## 条件

- EER 是 IDP TELOS 的执行运行时，用它自己项目构建的镜像，在自己的容器里另起：PostgreSQL 16、Temporal、API、执行进程、投影进程，测试用的签发者，租户 `brant`。事后全部删除。和别的项目共用的 TELOS 平台没有碰过，也没有读它的凭证。
- 执行进程按真实的 HTTP 连接器方式运行；连接器是测试里的合成替身，一个幂等键只生效一次。
- 跑的是 EER 的试点计划，输入是合成的。它的步骤名和原始日志不收进公开的档案，和 2026-11-13 那次的规矩一样。

## 结果

| 测试 | 见到的 | 秒 |
|---|---|---|
| `TestLiveSubmissionIsIdempotentByOperation` | 同一个操作只有一个执行 | 0.56 |
| `TestLiveLostAnswersAreReconciled` | 回答丢失后先查，不重复提交 | 0.83 |
| `TestLiveStopBarrierCancelsAndWaits` | 停止屏障等到执行显示已取消 | 0.79 |
| `TestLiveRecoveryByAFreshProcess` | 新的 Brant 进程按稳定的编号找到执行并走完 | 1.59 |
| `TestLiveIdentityIsTheTokens` | 不能用别人的名义，也不能写别的租户 | 0.81 |
| `TestLiveWorkerCrashRepeatsNoEffect` | 一步生效后、回答读到前，执行进程收到 SIGKILL；3 秒内执行没有结束；重启后同一个幂等键再问一次，答“已做过”；三步各生效一次，执行完成 | 12.34 |
| `TestLiveStopWaitsForADeadWorker` | 执行进程停着时，停止屏障 8 次都没有算停住；重启后才取消；连接器没有收到任何一步 | 10.83 |
| `TestLiveApprovalExpires` | 30 秒没有人批准，以“过期”结束；连接器没有收到任何一步；迟到的批准被拒绝 | 30.22 |
| `TestLiveHumanTaskIsWorkedOn` | 同样的请求只开一个任务；认领、完成与拒绝都在历史里；执行仍在等批准 | 0.57 |
| `TestEERLiveStopBarrierOfATask` | PostgreSQL 16 上的一个 Brant 任务：接管后等 EER 停住才算停 | 2.69 |

没有配置自己的 EER 时，后四项适配器测试报 NOT EXECUTED；名字不以 `brant-eer-` 开头的容器，测试拒绝去停。两样都试过。

## 没有执行

- EER 运行 Brant 自己的步骤：Brant 没有供它调用的连接器。
- 在共用的 TELOS 平台上重跑。
- EER 的数据库、Temporal 或 API 进程崩溃；只停过执行进程。

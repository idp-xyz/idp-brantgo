# 五个页面的读取进入 main：拉取请求 #41 的运行与合并提交的推送运行

时间都是 UTC，用 `gh pr view 41` 与 `gh run view` 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| 拉取请求 | [#41](https://github.com/idp-xyz/idp-brantgo/pull/41)，分支 `ui/ui-reads-cd-docs`，目标 `main`，状态 MERGED |
| 头提交 | `2add56540d53e1db97f9730678484440d21453e5`（档案 V1.32 的提交，其下是代码的 `9d06d01`）；32 项检查全部成功 |
| 分支的推送运行 | [50800780787](https://github.com/idp-xyz/idp-brantgo/actions/runs/50800780787)（2026-12-21T12:29:03Z—12:39:04Z）：第一次尝试即 success，16 项作业 |
| 拉取请求运行 | [50800825930](https://github.com/idp-xyz/idp-brantgo/actions/runs/50800825930)（12:29:19Z—12:45:22Z）：第一次尝试即 success，16 项作业 |
| 合并 | 2026-12-21T12:46:03Z，合并提交 `84718eb47cb41a06a20ac2b20cee6233ae7d100a` |
| `main` 上的推送运行 | [50803718763](https://github.com/idp-xyz/idp-brantgo/actions/runs/50803718763)（12:46:06Z—12:56:12Z）：第一次尝试即 success，16 项作业 |

档案 V1.33 与它所记的代码写入时没有推送，没有远程运行。

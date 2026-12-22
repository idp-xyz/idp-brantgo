# 拉取请求 #46 与 #47 的运行

时间都是 UTC，用 `gh` 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| [#46](https://github.com/idp-xyz/idp-brantgo/pull/46) | 头提交 `eed41555eb68261c3087cbcfb4499b8b599fdf7c`（档案 V1.36）；32 项检查全部成功，来自运行 [51004448890](https://github.com/idp-xyz/idp-brantgo/actions/runs/51004448890) 与 [51004465360](https://github.com/idp-xyz/idp-brantgo/actions/runs/51004465360) |
| 合并 | 2026-12-22T08:09:12Z，合并提交 `5a22e530dd449b9ba42677d99912c1fb83986a89` |
| `main` 上的推送运行 | [51007399380](https://github.com/idp-xyz/idp-brantgo/actions/runs/51007399380)（08:09:15Z—08:19:01Z）：第一次尝试 failure，16 项作业成功 14 项。失败的是“other packages (load smoke, consistency spikes)”的 Race detector 一步，`openaicompat_test.go:746: the service read a request whose writing failed: HTTP/2, 32768 bytes`；汇总作业 brant-ci 随之失败。没有重跑 |
| [#47](https://github.com/idp-xyz/idp-brantgo/pull/47) | 头提交 `20691fb5149aabcaa9430a7ad64e7f9fe7a8b611`；32 项检查全部成功，来自运行 [51014103597](https://github.com/idp-xyz/idp-brantgo/actions/runs/51014103597) 与 [51014131017](https://github.com/idp-xyz/idp-brantgo/actions/runs/51014131017) |
| 合并 | 2026-12-22T08:59:01Z，合并提交 `31d0cd31603b59afe6f3b2b13931c425eaf451e3` |
| `main` 上的推送运行 | [51016602796](https://github.com/idp-xyz/idp-brantgo/actions/runs/51016602796)（2026-12-22T08:59:04Z—2026-12-22T09:09:00Z）：第 1 次尝试 success，16/16 项作业 |

档案 V1.37 写入时没有推送，没有远程运行。

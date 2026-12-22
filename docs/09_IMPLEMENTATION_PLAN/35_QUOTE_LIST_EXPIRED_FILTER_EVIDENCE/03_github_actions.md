# 拉取请求 #42 与 #43 的运行

时间都是 UTC，用 `gh` 查得。作业日志不复制进本目录。

| 事项 | 值 |
|---|---|
| [#42](https://github.com/idp-xyz/idp-brantgo/pull/42) | 分支 `ui/quote-list-expiry`，头提交 `8c4271f64a24ca46f4b4b76641195b270ae9a33e`（档案 V1.33，其下是代码的 `f1bd94e`） |
| 分支的推送运行 | [50975508433](https://github.com/idp-xyz/idp-brantgo/actions/runs/50975508433)：**第一次尝试失败**于作业“other packages (load smoke, consistency spikes)”，`TestOnHTTP2AFailedWriteAfterTheRequestIsNotARequestNotSent`（“the service read a request whose writing failed: HTTP/2, 262214 bytes”）；只重跑失败的作业，第二次尝试 success |
| 拉取请求运行 | [50975558004](https://github.com/idp-xyz/idp-brantgo/actions/runs/50975558004)：第一次尝试即 success |
| 合并 | 2026-12-22T05:05:06Z，合并提交 `093df72e564c771d9e7cb943ea3861025bc5c818`；32 项检查全部成功 |
| `main` 上的推送运行 | [50977695347](https://github.com/idp-xyz/idp-brantgo/actions/runs/50977695347)（05:05:10Z—05:16:13Z）：第一次尝试即 success，16 项作业 |
| [#43](https://github.com/idp-xyz/idp-brantgo/pull/43) | 分支 `fix/http2-write-test-race`，头提交 `c3850b0e0087c6cb206785443c89779ab9f5e3ac`，只改那个测试；推送运行 [50977999727](https://github.com/idp-xyz/idp-brantgo/actions/runs/50977999727)、拉取请求运行 [50978013181](https://github.com/idp-xyz/idp-brantgo/actions/runs/50978013181)，32 项检查全部成功 |
| 合并 | 2026-12-22T05:25:22Z，合并提交 `59fa40c8bf139177119f50b907eb656c15fadf8f`；它在 `main` 上的推送运行写入时没有等 |

**失败的原因**：测试让连接在请求体发送途中写失败，而失败由另一个 goroutine 在拿到连接之后布置；整个请求先发完时没有写会失败。把布置推迟 100 毫秒，本机 5 次都同样失败；#43 改为在 `GotConn` 回调里布置（HTTP/2 下 `net/http` 在写请求之前调用它）。产品代码没有问题，没有改。

档案 V1.34 与它所记的代码写入时没有推送，没有远程运行。

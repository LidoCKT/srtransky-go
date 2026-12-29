# TODO / 后续考虑

## 需要注意的三点
1. 旧提交里的二进制仍在 git 历史中（`.git` ≈18MB）。如需瘦身要 `git filter-repo` 并强制推送，暂缓。
2. `download/index.html` 仍链接 `download/` 下已不入库的二进制，需改为指向 GitHub Releases。
3. `scripts/build.ps1` 尚未注入版本号（需加 `-X main.version=...`）。

## 暂未做（阅读 recorder.go 后的评估）
- 拆分 `recorder.go`（~840 行）：建议 `decrypt.go`（getKey/decrypt/pkcs7）、`download.go`（downloadOne/downloadBatch/backoff）、`backfill.go`（probeExists/findEarliestAvailable）、`follow.go`（follow）、`finalize.go`。纯移动，风险低，可随时做。
- 用 `httptest` 做端到端测试：模拟 HLS 直播窗口滚动、AES-128 分片、404 过期、播放列表连续 404 结束。
- 续录：`downloadOne` 已会跳过 outdir 中已有的非空分片，所以复用 `--outdir` 已能续录；缺的是文档说明和“自动选择上次目录”。
- 退避增加抖动（jitter）。
- 迁移到 `log/slog`，加 `--verbose/--quiet`；进度条用 `fmt.Printf("\r…")` 与日志混在 stdout。
- `follow` 里用错误字符串正则 `HTTP (403|404|410)` 判断停播，较脆弱，建议 httpx 返回带状态码的错误类型；`regexp.MustCompile` 也应提到包级。
- 英文 README、常见错误排查。

# TODO / 后续考虑

## 需要注意的三点
1. 旧提交里的二进制仍在 git 历史中（`.git` ≈18MB）。如需瘦身要 `git filter-repo` 并强制推送，暂缓。
2. `download/index.html` 仍链接 `download/` 下已不入库的二进制，需改为指向 GitHub Releases。
3. `scripts/build.ps1` 尚未注入版本号（需加 `-X main.version=...`）。

## 暂未做（阅读 recorder.go 后的评估）
- ~~拆分 `recorder.go`~~ 已完成纯搬家（decrypt/download/state/backfill/follow/finalize）。后续小重构：`Run` 的回溯段落移入 backfill.go；`follow` 循环体拆成 pollPlaylist/planTasks/handleFailures，合并 liveRetry 与 liveGoneAttempts。
- 端到端测试已补主路径（滑动窗口、AES 并发、连续 404 判停、500 不判停）；仍缺：分片 404 过期、回溯二分、`--outdir` 续录。
- 续录：`downloadOne` 已会跳过 outdir 中已有的非空分片，所以复用 `--outdir` 已能续录；缺的是文档说明和“自动选择上次目录”。
- 退避增加抖动（jitter）。
- 迁移到 `log/slog`，加 `--verbose/--quiet`；进度条用 `fmt.Printf("\r…")` 与日志混在 stdout。
- ~~停播判断改用 FetchError~~ 已完成。
- 英文 README、常见错误排查。

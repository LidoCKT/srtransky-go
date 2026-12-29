# TODO / 后续考虑

## 需要注意的三点
1. 旧提交里的二进制仍在 git 历史中（`.git` ≈18MB）。如需瘦身要 `git filter-repo` 并强制推送，暂缓。
2. ~~`download/index.html` 链接~~ 已改为指向 GitHub Releases（需先发布 v* tag 才有可下载文件）。
3. ~~`scripts/build.ps1` 版本号~~ 已注入（取 `$env:VERSION` 或 `git describe`）。

## 暂未做（阅读 recorder.go 后的评估）
- ~~拆分 `recorder.go`~~ 已完成；`follow` 已拆成 handlePlaylistError/refreshURLBuilder/planTasks/recordResults。剩余：`Run` 的回溯段落移入 backfill.go；把 liveRetry 与 liveGoneAttempts 合并为一个结构体（需改 follow/Run/测试签名）。
- 端到端测试已覆盖：滑动窗口、AES 并发、连续 404 判停、500 不判停、回溯二分、分片 404 放弃、`--outdir` 续录。
- 续录：`downloadOne` 已会跳过 outdir 中已有的非空分片，所以复用 `--outdir` 已能续录；缺的是文档说明和“自动选择上次目录”。
- ~~退避增加抖动~~ 已完成（httpx.Backoff + Jitter ±20%）。
- 迁移到 `log/slog`，加 `--verbose/--quiet`；进度条用 `fmt.Printf("\r…")` 与日志混在 stdout。
- ~~停播判断改用 FetchError~~ 已完成。
- ~~英文 README、常见错误排查~~ 已完成（README.en.md 与“续录与常见问题”）。

# TODO / 后续考虑

## 需要注意的三点
1. 旧提交里的二进制仍在 git 历史中（`.git` ≈18MB）。如需瘦身要 `git filter-repo` 并强制推送，**暂不做**。
2. ~~`download/index.html` 链接与文案~~ 已改为指向 GitHub Releases 与源码 zip。
3. ~~`scripts/build.ps1` 版本号~~ 已注入（取 `$env:VERSION` 或 `git describe`）。

## 评估与处理状态
- ~~拆分 `recorder.go`~~ 已完成；`follow` 已拆成 handlePlaylistError/refreshURLBuilder/planTasks/recordResults。**暂不做**：`Run` 的回溯段落移入 backfill.go；合并 `liveRetry` 与 `liveGoneAttempts`（需改函数签名，收益有限）。
- ~~端到端测试~~ 已覆盖：滑动窗口、AES 并发、连续 404 判停、500 不判停、回溯二分、分片 404 放弃、`--outdir` 续录、verbose+progress 汇总、worker 上限。
- ~~续录说明~~ `downloadOne` 会跳过 outdir 中已有的非空分片，复用 `--outdir` 即可续录（已写入中英文 README）。
- ~~退避增加抖动~~ 已完成（`httpx.Backoff` + `Jitter` ±20%），`recorder`、`httpx.FetchText`、`minyami.waitPlaylistReady` 均已复用。
- ~~日志整理与 CLI 体验~~ 已完成：`--verbose/--quiet`、非终端及 verbose 时进度改为汇总行、去掉全局可变 `log` 变量、启动时检查 `ffmpeg` 缺失并提示。未迁移到 `slog`（调用点多、收益有限，**暂不做**）。
- ~~稳定性与资源清理~~ 已完成：`downloadOne` 失败清理 `.part`、`downloadBatch` 派发响应取消、worker 上限 64、`MaxIdleConnsPerHost: 32`、WebSocket 写互斥锁与连接清理。
- ~~停播判断改用 FetchError~~ 已完成。
- ~~英文 README、常见错误排查~~ 已完成（`README.en.md` 与“续录与常见问题”）。

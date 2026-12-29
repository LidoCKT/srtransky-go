# Srtransky-Go

[English](README.en.md) | 中文

`Srtransky-Go` 改编自 [srtransky](https://github.com/zyzsdy/srtransky)。原项目是 SHOWROOM 直播录制器：等开播、取 HLS 地址，再用内置 HLS 录制器或外部 `minyami` 下载。

本仓库提供可直接运行的静态二进制：

| 平台 | 文件 |
| --- | --- |
| Windows x64 | [Releases](https://github.com/LidoCKT/srtransky-go/releases) 中的 `srtransky-win-x64.exe` |
| Linux x64 | [Releases](https://github.com/LidoCKT/srtransky-go/releases) 中的 `srtransky-linux-x64` |
| Linux arm64 | [Releases](https://github.com/LidoCKT/srtransky-go/releases) 中的 `srtransky-linux-arm64` |

合并分片需要本机安装 `ffmpeg`。`minyami` 后端需要系统 PATH 中有 `minyami`。

## 功能

- 查询 SHOWROOM 房间状态；未开播时通过 WebSocket 等待 `t=104`，心跳 `PING\tshowroom`，断线重连
- 优先选择 `hls_all`，否则取最高 `quality` 的 `hls`
- 内置录制器（默认）：
  - 解析 master 播放列表并选最高画质
  - 按分片文件名编号回溯仍存活的历史分片
  - 跟随直播，播放列表窗口跨片时按编号补漏
  - 失败重试；404/403/410 视为过期
  - AES-128 加密分片自动解密
  - 按 Q 或 Ctrl+C 停止后检查缺块，可用 ffmpeg concat 合并
- 可选 `minyami` 后端：先解析最高画质媒体播放列表，再启动外部 minyami
- SOCKS5 代理覆盖 API、分片下载和 WebSocket
- 无房间名且在终端中运行时，会提示输入房间名或直播间链接

## 用法

```bat
srtransky-win-x64.exe 46_OTA_MIZUKI
srtransky-win-x64.exe 46_OTA_MIZUKI -o OUT.ts -t 16
srtransky-win-x64.exe --recorder minyami -o OUT.ts -r 999
```

Linux：

```bash
chmod +x srtransky-linux-x64
./srtransky-linux-x64 46_OTA_MIZUKI -o OUT.ts
```

Windows 也可双击 `record.bat`，按提示输入房间名。

主要选项：

| 选项 | 说明 |
| --- | --- |
| `-o, --output <文件>` | 输出文件（默认 `output.ts`） |
| `-p, --proxy <socks5>` | Socks5 代理（`host:port` 或 `user:pass@host:port`） |
| `-t, --threads <n>` | 并发数 / minyami 线程（默认 20） |
| `-r, --retries <n>` | 失败重试次数（默认 8） |
| `--recorder internal\|minyami` | 后端（默认 internal） |
| `--minyami <路径>` | 指定 minyami 可执行文件 |
| `--retry-interval <秒>` | 重试基础间隔（默认 5） |
| `--outdir <目录>` | 分片输出目录（默认 `hls_<时间戳>`） |
| `--poll <秒>` | 跟随轮询间隔（默认 0=按分片时长自适应） |
| `--live-404-retries <n>` | 实时分片 404 跨轮重试次数（默认 20） |
| `--end-after-404 <n>` | 播放列表连续 404 多少次后结束（默认 5，0=不自动结束） |
| `--no-follow` | 只下载当前播放列表 |
| `--backfill-only` | 只回溯历史分片 |
| `--backfill-max <n>` | 回溯最多向前查找的分片数（默认 120） |
| `--merge ask\|yes\|no` | 结束后是否 ffmpeg 合并（默认 ask） |
| `--merge-output <文件>` | 合并输出文件名 |
| `--wait-timeout <秒>` | 等待开播最长时间（默认 0=无限） |
| `-v, --verbose` | 逐个输出分片下载结果（internal 后端） |
| `-q, --quiet` | 只输出警告、错误和最终结果（`[!]` / `[+]` / `[?]` 行） |

输出重定向到文件或管道时，进度行不再用 `\r` 原地刷新，改为每批输出一行汇总。

## 续录与常见问题

**中断后续录**：用 `--outdir` 指向上次的分片目录再运行一次即可。已存在且非空的分片会被跳过，只补下载缺的部分（目录名默认为 `hls_<时间戳>`，见启动时打印的“输出目录”）。

| 现象 | 原因与处理 |
| --- | --- |
| 提示“未找到 ffmpeg，无法合并” | 分片已保存在输出目录。安装 ffmpeg 并加入 PATH 后，用 `--merge yes` 重新运行（配合同一个 `--outdir`），或手动合并。 |
| 一直停在等待开播 | 房间未开播时程序会通过 WebSocket 等待，属正常。可用 `--wait-timeout <秒>` 限制等待时间。 |
| 录制突然结束 | 播放列表连续返回 403/404/410 达到 `--end-after-404`（默认 5）次，会判定直播已结束。如需更宽容，调大该值；0 表示不自动结束。 |
| 合并时提示缺块 | 缺块多为分片已过期或直播信号中断，无法补回。可适当调大 `--live-404-retries`。 |
| 网络不通或被限制 | 使用 `-p 127.0.0.1:1080` 指定 SOCKS5 代理，API、分片下载和 WebSocket 都会走代理。 |
| 使用 minyami 后端报错 | 确认 `minyami` 在 PATH 中，或用 `--minyami <路径>` 指定。 |

## 从源码构建

需要 Go 1.22 或更高版本。

```bash
go test ./...
```

推送到 GitHub 后，`.github/workflows/build.yml` 会自动测试并交叉编译 Windows x64、Linux x64、Linux arm64。编译产物在该次 Action 运行的 Artifacts 里，名称为 `srtransky-binaries`。推送 `v*` 标签（如 `v1.1.0`）时，还会自动创建 GitHub Release，并附上三个平台的二进制和 `SHA256SUMS`。

Windows 上一键交叉编译三个平台：

```powershell
powershell -File scripts\build.ps1
```

手动交叉编译：

```bash
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=dev" -o dist/srtransky-win-x64.exe ./cmd/srtransky
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=dev" -o dist/srtransky-linux-x64 ./cmd/srtransky
CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.version=dev" -o dist/srtransky-linux-arm64 ./cmd/srtransky
```

## 目录

```
cmd/srtransky/          入口
internal/cli/           命令行解析
internal/showroom/      SHOWROOM API 与 WebSocket
internal/m3u8/          master/media 解析与最高画质选择
internal/recorder/      内置 HLS 回溯、跟随、解密与 ffmpeg 合并
internal/minyami/       minyami 后端
internal/httpx/         HTTP 与 SOCKS5
dist/                   本地构建输出（不入库，发布见 GitHub Releases）
```

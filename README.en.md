# Srtransky-Go

[English] | [中文](README.md)

`Srtransky-Go` is a Go port of [srtransky](https://github.com/zyzsdy/srtransky), a SHOWROOM live-stream recorder: it waits for a room to go live, fetches the HLS URL, then downloads with the built-in HLS recorder or the external `minyami`.

Prebuilt static binaries are on the [Releases](https://github.com/LidoCKT/srtransky-go/releases) page (`srtransky-win-x64.exe`, `srtransky-linux-x64`, `srtransky-linux-arm64`, plus `SHA256SUMS`).

Merging segments requires `ffmpeg` on your machine. The `minyami` backend requires `minyami` on your PATH.

## Features

- Checks room status; when offline, waits over WebSocket and reconnects on drop
- Picks `hls_all` if present, otherwise the highest-`quality` `hls`
- Built-in recorder (default): picks the highest-quality variant, backfills still-alive earlier segments by number, follows the live playlist and fills gaps, retries with exponential backoff and jitter, treats 404/403/410 as expired, decrypts AES-128 segments, and can merge via ffmpeg after you stop with Q or Ctrl+C
- Optional `minyami` backend
- SOCKS5 proxy for the API, segment downloads and WebSocket

## Usage

```bash
srtransky-win-x64.exe 46_OTA_MIZUKI
srtransky-win-x64.exe 46_OTA_MIZUKI -o OUT.ts -t 16
srtransky-win-x64.exe --recorder minyami -o OUT.ts -r 999
```

```bash
chmod +x srtransky-linux-x64
./srtransky-linux-x64 46_OTA_MIZUKI -o OUT.ts
```

The room name is the key in the SHOWROOM URL (`https://www.showroom-live.com/46_OTA_MIZUKI` → `46_OTA_MIZUKI`). Run `srtransky --help` for the full option list (flags are the same as in the Chinese README).

Use `-v` / `--verbose` to log every segment download (internal backend), or `-q` / `--quiet` to keep only warnings, errors, results and prompts (`[!]` / `[+]` / `[?]`). When stdout is not a terminal (or when `--verbose` is enabled), the in-place `\r` progress line is replaced by one summary line per batch.

## Resuming and troubleshooting

**Resume after an interruption:** run again with `--outdir` pointing at the previous segment directory (default `hls_<timestamp>`, printed at startup). Existing non-empty segments are skipped; only missing ones are downloaded.

| Symptom | Cause / fix |
| --- | --- |
| "ffmpeg not found" (shown in Chinese) | Segments are kept in the output dir. Install ffmpeg, then rerun with `--merge yes` and the same `--outdir`, or merge manually. |
| Stuck waiting for the room | Normal while the room is offline. Use `--wait-timeout <seconds>` to bound it. |
| Recording ended unexpectedly | The playlist returned 403/404/410 `--end-after-404` times in a row (default 5), which is treated as end of stream. Raise it, or use 0 to disable. |
| Missing chunks reported | Usually expired segments or a signal drop; they cannot be recovered. Consider raising `--live-404-retries`. |
| Network restricted | Use `-p 127.0.0.1:1080` (SOCKS5). |
| `minyami` errors | Make sure `minyami` is on PATH or pass `--minyami <path>`. |

## Build from source

Go 1.22+.

```bash
go test ./...
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=dev" -o dist/srtransky ./cmd/srtransky
```

Pushing a `v*` tag makes GitHub Actions test, cross-compile, and publish a Release.

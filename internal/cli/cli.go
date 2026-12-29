package cli

import (
	"fmt"
	"strconv"
	"strings"
)

const Help = `srtransky (Go) — Showroom 直播录制器

用法:
  srtransky <房间名> [选项]
  srtransky                  交互输入房间名（可粘贴直播间链接）

房间名即 Showroom URL 中的 key，例如 https://www.showroom-live.com/46_OTA_MIZUKI
对应 <房间名> = 46_OTA_MIZUKI

基本选项:
  -o, --output <文件>        输出文件名（默认 output.ts）
  -p, --proxy <socks5>       Socks5 代理地址，例如 127.0.0.1:1080（支持 user:pass@host:port）
                             内置后端与 WebSocket 均已支持；minyami 后端会透传
  -t, --threads <数量>       并发下载数 / minyami 线程数（默认 20）
  -r, --retries <次数>       失败重试次数（默认 8）

录制后端:
      --recorder <internal|minyami>   下载器（默认 internal）
      --minyami <路径>         指定 minyami 可执行文件（默认读取系统 PATH）
      --retry-interval <秒>    重试基础间隔（internal 指数退避 / minyami 启动等待，默认 5）

内置下载器（internal）:
      --outdir <目录>          分片输出目录（默认 hls_<时间戳>）
      --poll <秒>             跟随轮询间隔（默认 0=按分片时长自动，最低 0.25s）
      --live-404-retries <n>   实时分片 404 跨轮重试次数（默认 20）
      --end-after-404 <n>      播放列表连续 404 多少次后结束（默认 5，0=不自动结束）
      --playlist-timeout <秒>  播放列表单次请求超时（默认 15）
      --no-follow              只下载当前播放列表，不持续跟随
      --backfill-only          只回溯历史分片
      --backfill-max <n>       回溯最多向前查找的分片数（默认 120，避免盲目探测）
      --merge <ask|yes|no>     结束后是否用 ffmpeg 合并（默认 ask）
      --merge-output <文件>    合并输出文件名

其他:
  -v, --verbose                逐个输出分片下载结果（internal 后端）
  -q, --quiet                  只输出警告、错误和最终结果（[!] / [+] 行）
      --wait-timeout <秒>      等待开播的最长时间（默认 0=无限等待）
  -h, --help                   显示帮助
  -V, --version                显示版本

示例:
  srtransky 46_OTA_MIZUKI
  srtransky 46_OTA_MIZUKI -o OUT.ts -t 16
  srtransky 46_OTA_MIZUKI --recorder minyami -o OUT.ts -r 999
`

type Options struct {
	Room            string
	Output          string
	Proxy           string
	Threads         int
	Retries         int
	Recorder        string
	MinyamiPath     string
	RetryInterval   float64
	Outdir          string
	Poll            float64
	Live404Retries  int
	EndAfter404     int
	PlaylistTimeout float64
	Follow          bool
	BackfillOnly    bool
	BackfillMax     int
	Merge           string
	MergeOutput     string
	WaitTimeout     float64
	Verbose         bool
	Quiet           bool
	Help            bool
	Version         bool
}

func ParseArgs(argv []string) (Options, error) {
	opts := Options{
		Output:          "output.ts",
		Threads:         20,
		Retries:         8,
		Recorder:        "internal",
		RetryInterval:   5,
		Live404Retries:  20,
		EndAfter404:     5,
		PlaylistTimeout: 15,
		Follow:          true,
		BackfillMax:     120,
		Merge:           "ask",
	}

	takeValue := func(i int, inline *string) (string, int, error) {
		if inline != nil {
			return *inline, i, nil
		}
		if i+1 >= len(argv) {
			return "", i, fmt.Errorf("选项缺少参数")
		}
		return argv[i+1], i + 1, nil
	}
	num := func(v string) (float64, error) {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, fmt.Errorf("无效数字: %s", v)
		}
		return n, nil
	}

	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		var inline *string
		if strings.HasPrefix(arg, "--") {
			if idx := strings.Index(arg, "="); idx >= 0 {
				v := arg[idx+1:]
				inline = &v
				arg = arg[:idx]
			}
		}

		switch arg {
		case "-h", "--help":
			opts.Help = true
		case "-v", "--verbose":
			opts.Verbose = true
		case "-q", "--quiet":
			opts.Quiet = true
		case "-V", "--version":
			opts.Version = true
		case "-o", "--output":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			opts.Output = v
			i = next
		case "-p", "--proxy":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			opts.Proxy = v
			i = next
		case "-t", "--threads":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.Threads = int(n)
			i = next
		case "-r", "--retries":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.Retries = int(n)
			i = next
		case "--recorder":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			opts.Recorder = v
			i = next
		case "--minyami":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			opts.MinyamiPath = v
			i = next
		case "--retry-interval":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.RetryInterval = n
			i = next
		case "--outdir":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			opts.Outdir = v
			i = next
		case "--poll":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.Poll = n
			i = next
		case "--live-404-retries":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.Live404Retries = int(n)
			i = next
		case "--end-after-404":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.EndAfter404 = int(n)
			i = next
		case "--playlist-timeout":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.PlaylistTimeout = n
			i = next
		case "--no-follow":
			opts.Follow = false
		case "--backfill-only":
			opts.BackfillOnly = true
		case "--backfill-max":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.BackfillMax = int(n)
			i = next
		case "--merge":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			opts.Merge = v
			i = next
		case "--merge-output":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			opts.MergeOutput = v
			i = next
		case "--wait-timeout":
			v, next, err := takeValue(i, inline)
			if err != nil {
				return opts, err
			}
			n, err := num(v)
			if err != nil {
				return opts, err
			}
			opts.WaitTimeout = n
			i = next
		default:
			if strings.HasPrefix(arg, "-") {
				return opts, fmt.Errorf("未知选项: %s", arg)
			}
			if opts.Room == "" {
				opts.Room = arg
			} else {
				return opts, fmt.Errorf("多余的参数: %s", arg)
			}
		}
	}

	if opts.Recorder != "internal" && opts.Recorder != "minyami" {
		return opts, fmt.Errorf("--recorder 只能是 internal 或 minyami")
	}
	if opts.Verbose && opts.Quiet {
		return opts, fmt.Errorf("--verbose 和 --quiet 不能同时使用")
	}
	if opts.Merge != "ask" && opts.Merge != "yes" && opts.Merge != "no" {
		return opts, fmt.Errorf("--merge 只能是 ask / yes / no")
	}
	return opts, nil
}

// RoomKey accepts a bare room key or a full Showroom URL.
func RoomKey(input string) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "/")
	var filtered []string
	for _, p := range parts {
		if p != "" {
			filtered = append(filtered, p)
		}
	}
	if len(filtered) == 0 {
		return ""
	}
	return filtered[len(filtered)-1]
}

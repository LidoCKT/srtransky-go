package minyami

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"srtransky/internal/httpx"
	"srtransky/internal/m3u8"
	"srtransky/internal/util"
)

type Options struct {
	Output        string
	Threads       int
	Retries       int
	Proxy         string
	RetryInterval time.Duration
	MinyamiPath   string
	Log           func(string)
}

func FindMinyami(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return util.LookPath("minyami")
}

func waitPlaylistReady(ctx context.Context, rawURL string, retryInterval time.Duration, log func(string)) bool {
	maxDelay := 60 * time.Second
	maxAttempts := 30
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		_, err := httpx.FetchText(ctx, rawURL, httpx.FetchOptions{
			Retries:       1,
			Timeout:       10 * time.Second,
			RetryInterval: retryInterval,
		})
		if err == nil {
			return true
		}
		delay := retryInterval * time.Duration(1<<uint(attempt-1))
		if delay > maxDelay {
			delay = maxDelay
		}
		log(fmt.Sprintf("M3U8 暂不可用（%s），%s 后重试（%d/%d）…", err.Error(), delay, attempt, maxAttempts))
		if err := httpx.Sleep(ctx, delay); err != nil {
			return false
		}
	}
	return false
}

func commandFor(exe string, args []string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		ext := strings.ToLower(filepath.Ext(exe))
		if ext == ".cmd" || ext == ".bat" {
			quoted := make([]string, 0, len(args)+1)
			quoted = append(quoted, quoteCmd(exe))
			for _, a := range args {
				quoted = append(quoted, quoteCmd(a))
			}
			line := strings.Join(quoted, " ")
			comspec := os.Getenv("ComSpec")
			if comspec == "" {
				comspec = "cmd.exe"
			}
			cmd := exec.Command(comspec, "/d", "/s", "/c", `"`+line+`"`)
			return cmd
		}
	}
	return exec.Command(exe, args...)
}

func quoteCmd(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// Record downloads a live stream via an external minyami process.
func Record(ctx context.Context, hlsURL string, opts Options) (bool, error) {
	log := opts.Log
	if log == nil {
		log = func(msg string) { fmt.Println(msg) }
	}
	if opts.Output == "" {
		opts.Output = "output.ts"
	}
	if opts.Threads <= 0 {
		opts.Threads = 20
	}
	if opts.Retries <= 0 {
		opts.Retries = 999
	}
	if opts.RetryInterval <= 0 {
		opts.RetryInterval = 5 * time.Second
	}

	exe := FindMinyami(opts.MinyamiPath)
	if exe == "" {
		log("[!] 未在系统 PATH 中找到 minyami。请先 `npm install -g minyami`，或用 --minyami 指定路径。")
		return false, nil
	}
	log("[*] 使用 minyami: " + exe)

	mediaURL := hlsURL
	fetch := func(ctx context.Context, u string) (string, error) {
		retries := opts.Retries
		if retries > 5 {
			retries = 5
		}
		return httpx.FetchText(ctx, u, httpx.FetchOptions{
			Retries:       retries,
			Timeout:       15 * time.Second,
			RetryInterval: opts.RetryInterval,
		})
	}
	resolved, _, err := m3u8.ResolveMediaPlaylist(ctx, hlsURL, fetch, log)
	if err != nil {
		log("[!] 解析最高画质失败，直接使用原始地址: " + err.Error())
	} else {
		mediaURL = resolved
	}
	log("[*] 已选取最高画质媒体播放列表: " + mediaURL)

	waitPlaylistReady(ctx, mediaURL, opts.RetryInterval, log)

	out := opts.Output
	lower := strings.ToLower(out)
	if !strings.HasSuffix(lower, ".ts") && !strings.HasSuffix(lower, ".mkv") {
		log(fmt.Sprintf("[!] minyami 只支持 .ts/.mkv 输出，已将 %q 改为 %q", out, out+".ts"))
		out += ".ts"
	}

	args := []string{
		"-d", mediaURL,
		"--output", out,
		"--live",
		"--threads", fmt.Sprintf("%d", opts.Threads),
		"--retries", fmt.Sprintf("%d", opts.Retries),
	}
	if opts.Proxy != "" {
		args = append(args, "--proxy", opts.Proxy)
	}
	shown := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t") {
			shown[i] = fmt.Sprintf("%q", a)
		} else {
			shown[i] = a
		}
	}
	log("[*] 启动 minyami: minyami " + strings.Join(shown, " "))

	cmd := commandFor(exe, args)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Start(); err != nil {
		return false, err
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case <-ctx.Done():
		_ = cmd.Process.Signal(os.Interrupt)
		err := <-done
		code := 1
		if err == nil {
			code = 0
		}
		log(fmt.Sprintf("minyami 退出，code=%d", code))
		return code == 0, nil
	case <-sigCh:
		_ = cmd.Process.Signal(os.Interrupt)
		err := <-done
		code := 1
		if err == nil {
			code = 0
		}
		log(fmt.Sprintf("minyami 退出，code=%d", code))
		return code == 0, nil
	case err := <-done:
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				return false, err
			}
		}
		log(fmt.Sprintf("minyami 退出，code=%d", code))
		return code == 0, nil
	}
}

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"srtransky/internal/cli"
	"srtransky/internal/console"
	"srtransky/internal/httpx"
	"srtransky/internal/minyami"
	"srtransky/internal/recorder"
	"srtransky/internal/showroom"
	"srtransky/internal/util"
)

var version = "dev"

// quietLog keeps only warnings/errors ([!]), results ([+]) and prompts ([?]).
func quietLog(msg string) {
	t := strings.TrimLeft(msg, "\r\n ")
	if strings.HasPrefix(t, "[!]") || strings.HasPrefix(t, "[+]") || strings.HasPrefix(t, "[?]") {
		fmt.Println(msg)
	}
}

func timestamp() string {
	return time.Now().Format("20060102_150405")
}

func main() {
	console.EnableUTF8()
	code := run(os.Args[1:])
	os.Exit(code)
}

func run(args []string) int {
	opts, err := cli.ParseArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[!] "+err.Error())
		fmt.Fprint(os.Stderr, "\n"+cli.Help)
		return 2
	}
	if opts.Help {
		fmt.Print(cli.Help)
		return 0
	}
	if opts.Version {
		fmt.Printf("srtransky %s\n", version)
		return 0
	}

	logFn := func(msg string) { fmt.Println(msg) }
	if opts.Quiet {
		logFn = quietLog
	}

	interactive := false
	if opts.Room == "" {
		if !console.IsTerminal() {
			fmt.Fprint(os.Stderr, "[!] 缺少房间名。\n\n"+cli.Help)
			return 2
		}
		interactive = true
		answer := console.Ask("请输入房间名（可直接粘贴直播间链接，直接回车取消）: ")
		opts.Room = cli.RoomKey(answer)
		if opts.Room == "" {
			fmt.Println("未输入房间名，已取消。")
			return 1
		}
	} else {
		opts.Room = cli.RoomKey(opts.Room)
	}

	logFn(fmt.Sprintf("srtransky %s", version))
	logFn(fmt.Sprintf("房间: %s  后端: %s", opts.Room, opts.Recorder))

	if opts.Recorder == "internal" && (opts.Merge == "yes" || (opts.Merge == "ask" && console.IsTerminal())) && util.LookPath("ffmpeg") == "" {
		logFn("[!] 未在 PATH 中找到 ffmpeg，录制结束后将无法自动合并（分片仍会保留）。")
	}

	if opts.Proxy != "" {
		proxy, err := httpx.ParseProxy(opts.Proxy)
		if err != nil {
			logFn("[!] 代理地址无效: " + err.Error())
			return 2
		}
		httpx.SetProxy(proxy)
		logFn("[*] 使用 socks5 代理: " + opts.Proxy)
	}

	ctx := context.Background()
	wait := time.Duration(opts.WaitTimeout * float64(time.Second))
	live, err := showroom.WaitForLive(ctx, opts.Room, wait, logFn)
	if err != nil {
		if _, ok := err.(*showroom.TimeoutError); ok {
			logFn("[!] " + err.Error())
		} else {
			logFn("[!] 无法获取直播 HLS 地址: " + err.Error())
			logFn("    （直播可能尚未开始、已结束或地址已失效）")
		}
		return 1
	}
	logFn("[*] HLS URL: " + live.HLSURL)

	exitCode := 0
	if opts.Recorder == "minyami" {
		ok, err := minyami.Record(ctx, live.HLSURL, minyami.Options{
			Output:        opts.Output,
			Threads:       opts.Threads,
			Retries:       opts.Retries,
			Proxy:         opts.Proxy,
			RetryInterval: time.Duration(opts.RetryInterval * float64(time.Second)),
			MinyamiPath:   opts.MinyamiPath,
			Log:           logFn,
		})
		if err != nil {
			logFn("[!] 录制过程中出错: " + err.Error())
			exitCode = 1
		} else if !ok {
			exitCode = 1
		}
	} else {
		if err := recordInternal(live.HLSURL, opts, logFn); err != nil {
			logFn("[!] 录制过程中出错: " + err.Error())
			exitCode = 1
		}
	}

	if interactive && console.IsTerminal() {
		console.Ask("按回车键退出...")
	}
	return exitCode
}

func recordInternal(hlsURL string, opts cli.Options, log func(string)) error {
	outdir := opts.Outdir
	if outdir == "" {
		outdir = "hls_" + timestamp()
	}
	recCtx, cancel := context.WithCancel(context.Background())
	stopper := console.NewStopper(cancel, log)
	defer stopper.Dispose()
	defer cancel()

	rec := recorder.New(hlsURL, recorder.Options{
		Outdir:          outdir,
		Retries:         opts.Retries,
		Workers:         opts.Threads,
		Poll:            opts.Poll,
		RetryInterval:   time.Duration(opts.RetryInterval * float64(time.Second)),
		Live404Retries:  opts.Live404Retries,
		EndAfter404:     opts.EndAfter404,
		PlaylistTimeout: time.Duration(opts.PlaylistTimeout * float64(time.Second)),
		Follow:          opts.Follow,
		BackfillOnly:    opts.BackfillOnly,
		BackfillMax:     opts.BackfillMax,
		Progress:        !opts.Quiet && !opts.Verbose && console.IsStdoutTerminal(),
		Verbose:         opts.Verbose,
		Log:             log,
	})
	files, dir, err := rec.Run(recCtx)
	stopper.Dispose()
	if err != nil && recCtx.Err() == nil {
		return err
	}
	if len(files) == 0 {
		log("没有录制到任何分片。")
		return nil
	}

	doMerge := opts.Merge == "yes"
	if opts.Merge == "ask" {
		if !console.IsTerminal() {
			doMerge = false
		} else {
			ans := strings.ToLower(console.Ask("[?] 是否用 ffmpeg 合并分片？[y/N] "))
			doMerge = ans == "y" || ans == "yes"
		}
	}
	if !doMerge {
		abs, _ := filepath.Abs(dir)
		log("[*] 未合并。分片保存在: " + abs)
		return nil
	}

	first := strings.ToLower(files[0])
	ext := ".mp4"
	if strings.HasSuffix(first, ".ts") {
		ext = ".ts"
	}
	output := opts.MergeOutput
	if output == "" {
		output = opts.Output
	}
	if output == "" {
		output = filepath.Join(dir, "merged"+ext)
	}
	if recorder.MergeWithFFmpeg(dir, files, output, log) {
		abs, _ := filepath.Abs(output)
		log("[+] 合并完成: " + abs)
	} else {
		abs, _ := filepath.Abs(dir)
		log("[!] 合并失败，分片仍在: " + abs)
	}
	return nil
}

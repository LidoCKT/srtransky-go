package recorder

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"srtransky/internal/httpx"
	"srtransky/internal/m3u8"
	"srtransky/internal/util"
)

var mediaExts = map[string]bool{
	".ts": true, ".m4s": true, ".mp4": true, ".aac": true, ".m2ts": true,
}

type Options struct {
	Outdir          string
	Retries         int
	Workers         int
	Poll            float64
	RetryInterval   time.Duration
	MaxRetryDelay   time.Duration
	Live404Retries  int
	EndAfter404     int
	Follow          bool
	BackfillOnly    bool
	BackfillMax     int
	PlaylistTimeout time.Duration
	// Progress enables the in-place \r progress line (terminals only).
	// Without it each batch logs a single summary line instead.
	Progress bool
	// Verbose logs the outcome of every segment download.
	Verbose bool
	Log     func(string)
}

type task struct {
	Seq  int
	URL  string
	Key  *m3u8.KeyInfo
	Name string
}

type downloadResult struct {
	OK      bool
	Skip    bool
	Gone    bool
	Aborted bool
	Seq     int
	Name    string
	Msg     string
}

type Recorder struct {
	mediaURL string
	opts     Options
	log      func(string)

	keyMu      sync.Mutex
	keyCache   map[string][]byte
	downloaded map[int]string
	saved      map[int]struct{}
	buildURL   func(int) string
	pattern    *NumberPattern
	offset     *int
}

const maxWorkers = 64

func New(mediaURL string, opts Options) *Recorder {
	if opts.Retries <= 0 {
		opts.Retries = 8
	}
	if opts.Workers <= 0 {
		opts.Workers = 8
	}
	if opts.Workers > maxWorkers {
		opts.Workers = maxWorkers
	}
	if opts.RetryInterval <= 0 {
		opts.RetryInterval = 3 * time.Second
	}
	if opts.MaxRetryDelay <= 0 {
		opts.MaxRetryDelay = 20 * time.Second
	}
	if opts.Live404Retries <= 0 {
		opts.Live404Retries = 20
	}
	if opts.BackfillMax <= 0 {
		opts.BackfillMax = 120
	}
	if opts.PlaylistTimeout <= 0 {
		opts.PlaylistTimeout = 15 * time.Second
	}
	log := opts.Log
	if log == nil {
		log = func(msg string) { fmt.Println(msg) }
	}
	return &Recorder{
		mediaURL:   mediaURL,
		opts:       opts,
		log:        log,
		keyCache:   map[string][]byte{},
		downloaded: map[int]string{},
		saved:      map[int]struct{}{},
	}
}

func (r *Recorder) fetchPlaylist(ctx context.Context, retries int, timeout time.Duration) (m3u8.MediaPlaylist, error) {
	text, err := httpx.FetchText(ctx, r.mediaURL, httpx.FetchOptions{
		Retries:       retries,
		Timeout:       timeout,
		RetryInterval: r.opts.RetryInterval,
		MaxRetryDelay: r.opts.MaxRetryDelay,
	})
	if err != nil {
		return m3u8.MediaPlaylist{}, err
	}
	return m3u8.ParseMedia(text, r.mediaURL), nil
}

func (r *Recorder) Run(ctx context.Context) ([]string, string, error) {
	if err := os.MkdirAll(r.opts.Outdir, 0o755); err != nil {
		return nil, r.opts.Outdir, err
	}
	abs, _ := filepath.Abs(r.opts.Outdir)
	r.log("输出目录: " + abs)

	fetch := func(ctx context.Context, u string) (string, error) {
		return httpx.FetchText(ctx, u, httpx.FetchOptions{
			Retries:       r.opts.Retries,
			Timeout:       r.opts.PlaylistTimeout,
			RetryInterval: r.opts.RetryInterval,
			MaxRetryDelay: r.opts.MaxRetryDelay,
		})
	}
	resolved, _, err := m3u8.ResolveMediaPlaylist(ctx, r.mediaURL, fetch, r.log)
	if err != nil {
		r.log("解析 master 播放列表失败（尝试按媒体列表处理）: " + err.Error())
	} else {
		if resolved != r.mediaURL {
			r.log("媒体播放列表: " + resolved)
		}
		r.mediaURL = resolved
	}

	playlist, err := r.fetchPlaylist(ctx, r.opts.Retries, r.opts.PlaylistTimeout)
	if err != nil {
		r.log("媒体播放列表获取失败: " + err.Error())
		return nil, r.opts.Outdir, err
	}
	segments := playlist.Segments
	if len(segments) == 0 {
		r.log("播放列表为空（直播可能尚未开始或已结束）。")
		return nil, r.opts.Outdir, nil
	}
	firstSeq := segments[0].Seq
	lastSeq := segments[len(segments)-1].Seq
	r.log(fmt.Sprintf("当前播放列表: 分片 %d ~ %d，targetduration=%gs", firstSeq, lastSeq, playlist.Target))

	urls := make([]string, len(segments))
	for i, s := range segments {
		urls[i] = s.URL
	}
	pattern := DetectNumberPattern(urls)
	if pattern != nil {
		r.pattern = pattern
		var sample *m3u8.Segment
		for i := range segments {
			if pattern.Regex.MatchString(util.Basename(segments[i].URL)) {
				sample = &segments[i]
				break
			}
		}
		if sample != nil {
			r.buildURL = MakeNumberedURLBuilder(sample.URL, pattern.Prefix, pattern.Suffix, pattern.Width)
			if off, ok := InferSequenceNumberOffset(segments, pattern.Regex); ok {
				r.offset = &off
			}
		}
	} else {
		r.log("未识别出连续编号模式，跳过回溯，仅下载播放列表中的分片。")
	}

	liveRetry := map[int]task{}
	liveGoneAttempts := map[int]int{}
	downloadCurrent := func(label string, segs []m3u8.Segment) {
		if r.opts.BackfillOnly {
			return
		}
		var tasks []task
		for _, seg := range segs {
			if _, ok := r.downloaded[seg.Seq]; ok {
				continue
			}
			tasks = append(tasks, r.taskFor(seg.Seq, seg.URL, seg.Key))
		}
		if len(tasks) == 0 {
			return
		}
		_, fails := r.downloadBatch(ctx, tasks, label, r.opts.Retries, true)
		for _, t := range tasks {
			r.markSaved(t)
		}
		for _, f := range fails {
			if f.Aborted || ctx.Err() != nil {
				continue
			}
			r.log(fmt.Sprintf("    [-] #%d %s: %s", f.Seq, f.Name, f.Msg))
			for _, t := range tasks {
				if t.Seq == f.Seq {
					liveRetry[f.Seq] = t
					if f.Gone {
						liveGoneAttempts[f.Seq] = 1
					}
					break
				}
			}
		}
	}

	// Grab the live window first. On short target-duration streams the playlist
	// can rotate while historical backfill is still probing.
	downloadCurrent("当前", segments)

	if pattern != nil && r.buildURL != nil {
		firstNum := pattern.Numbers[0]
		lo := firstNum - r.opts.BackfillMax
		if lo < 0 {
			lo = 0
		}
		if firstNum > lo {
			r.log(fmt.Sprintf("编号模式: %s<N>%s，当前最早为 #%d，正在二分定位最早存活分片 (%d ~ %d)…",
				pattern.Prefix, pattern.Suffix, firstNum, lo, firstNum-1))
			earliest := findEarliestAvailable(ctx, r.buildURL, lo, firstNum-1, r.opts.Retries, r.opts.RetryInterval)
			if earliest == nil {
				r.log(fmt.Sprintf("%d ~ 当前之前的分片均已过期，无法回溯。", lo))
			} else {
				r.log(fmt.Sprintf("最早可回溯到 #%d（共 %d 个历史分片）", *earliest, firstNum-*earliest))
				var tasks []task
				for n := *earliest; n < firstNum; n++ {
					tasks = append(tasks, r.taskFor(n, r.buildURL(n), nil))
				}
				_, fails := r.downloadBatch(ctx, tasks, "回溯", r.opts.Retries, true)
				for _, t := range tasks {
					r.markSaved(t)
				}
				for _, f := range fails {
					if f.Aborted || ctx.Err() != nil {
						continue
					}
					r.log(fmt.Sprintf("    [-] #%d %s: %s", f.Seq, f.Name, f.Msg))
				}
			}
		} else {
			r.log("播放列表已从 0 号开始，无需回溯。")
		}
	}

	if refreshed, err := r.fetchPlaylist(ctx, r.opts.Retries, r.opts.PlaylistTimeout); err != nil {
		r.log("回溯后刷新播放列表失败，沿用旧列表: " + err.Error())
	} else {
		playlist = refreshed
		segments = playlist.Segments
		downloadCurrent("当前", segments)
	}

	if r.opts.Follow && !playlist.Endlist && ctx.Err() == nil {
		r.follow(ctx, playlist, liveRetry, liveGoneAttempts)
	}

	if len(liveRetry) > 0 && ctx.Err() == nil {
		finalTasks := make([]task, 0, len(liveRetry))
		for _, t := range liveRetry {
			finalTasks = append(finalTasks, t)
		}
		sort.Slice(finalTasks, func(i, j int) bool { return finalTasks[i].Seq < finalTasks[j].Seq })
		r.log(fmt.Sprintf("停止前最终补漏：重试 %d 个仍未保存的实时分片…", len(finalTasks)))
		r.downloadBatch(ctx, finalTasks, "补漏", r.opts.Retries, true)
		for _, t := range finalTasks {
			r.markSaved(t)
		}
	}

	return r.finalize()
}

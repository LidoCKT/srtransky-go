package recorder

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
	Log             func(string)
}

type task struct {
	Seq  int
	URL  string
	Key  *m3u8.KeyInfo
	Name string
}

type downloadResult struct {
	OK   bool
	Skip bool
	Gone bool
	Seq  int
	Name string
	Msg  string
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

func New(mediaURL string, opts Options) *Recorder {
	if opts.Retries <= 0 {
		opts.Retries = 8
	}
	if opts.Workers <= 0 {
		opts.Workers = 8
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

func (r *Recorder) getKey(ctx context.Context, uri string) ([]byte, error) {
	r.keyMu.Lock()
	key, ok := r.keyCache[uri]
	r.keyMu.Unlock()
	if ok {
		return key, nil
	}
	res := httpx.Get(ctx, uri, httpx.Options{Timeout: 15 * time.Second})
	if res.Status != 200 {
		if res.Err != nil {
			return nil, res.Err
		}
		return nil, fmt.Errorf("key HTTP %d", res.Status)
	}
	r.keyMu.Lock()
	r.keyCache[uri] = res.Body
	r.keyMu.Unlock()
	return res.Body, nil
}

func ivFromSeq(seq int) []byte {
	buf := make([]byte, 16)
	u := uint64(seq)
	for i := 0; i < 8; i++ {
		buf[15-i] = byte(u >> (8 * i))
	}
	return buf
}

func pkcs7Unpad(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("invalid padding size")
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(data) {
		return nil, fmt.Errorf("invalid padding")
	}
	for i := 0; i < pad; i++ {
		if data[len(data)-1-i] != byte(pad) {
			return nil, fmt.Errorf("invalid padding")
		}
	}
	return data[:len(data)-pad], nil
}

func (r *Recorder) decrypt(ctx context.Context, data []byte, keyInfo *m3u8.KeyInfo, seq int) ([]byte, error) {
	key, err := r.getKey(ctx, keyInfo.URI)
	if err != nil {
		return nil, err
	}
	if len(key) != 16 {
		return nil, fmt.Errorf("AES-128 key length %d", len(key))
	}
	var iv []byte
	if keyInfo.IV != "" {
		hexIV := strings.TrimPrefix(strings.TrimPrefix(keyInfo.IV, "0x"), "0X")
		iv, err = hex.DecodeString(hexIV)
		if err != nil {
			return nil, err
		}
	} else {
		iv = ivFromSeq(seq)
	}
	if len(iv) != aes.BlockSize {
		return nil, fmt.Errorf("invalid IV length %d", len(iv))
	}
	if len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("ciphertext is not a multiple of block size")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	return pkcs7Unpad(out)
}

func (r *Recorder) downloadOne(ctx context.Context, t task, retries int) downloadResult {
	file := filepath.Join(r.opts.Outdir, t.Name)
	if st, err := os.Stat(file); err == nil && st.Size() > 0 {
		return downloadResult{OK: true, Skip: true, Seq: t.Seq, Name: t.Name}
	}
	last := ""
	for attempt := 1; attempt <= retries; attempt++ {
		if ctx.Err() != nil {
			return downloadResult{Seq: t.Seq, Name: t.Name, Msg: ctx.Err().Error()}
		}
		res := httpx.Get(ctx, t.URL, httpx.Options{Timeout: 30 * time.Second})
		if res.Status == 200 && len(res.Body) > 0 {
			data := res.Body
			if t.Key != nil {
				plain, err := r.decrypt(ctx, data, t.Key, t.Seq)
				if err != nil {
					last = "decrypt: " + err.Error()
					if attempt < retries {
						_ = httpx.Sleep(ctx, backoff(r.opts.RetryInterval, r.opts.MaxRetryDelay, attempt))
						continue
					}
					return downloadResult{Seq: t.Seq, Name: t.Name, Msg: last}
				}
				data = plain
			}
			if len(data) > 0 {
				tmp := file + ".part"
				if err := os.WriteFile(tmp, data, 0o644); err != nil {
					return downloadResult{Seq: t.Seq, Name: t.Name, Msg: err.Error()}
				}
				if err := os.Rename(tmp, file); err != nil {
					return downloadResult{Seq: t.Seq, Name: t.Name, Msg: err.Error()}
				}
				return downloadResult{OK: true, Seq: t.Seq, Name: t.Name}
			}
			last = "empty body"
		} else if util.GoneStatus(res.Status) {
			return downloadResult{Gone: true, Seq: t.Seq, Name: t.Name, Msg: fmt.Sprintf("HTTP %d", res.Status)}
		} else if res.Status != 0 {
			last = fmt.Sprintf("HTTP %d", res.Status)
		} else if res.Err != nil {
			last = res.Err.Error()
		} else {
			last = "network error"
		}
		if attempt < retries {
			_ = httpx.Sleep(ctx, backoff(r.opts.RetryInterval, r.opts.MaxRetryDelay, attempt))
		}
	}
	return downloadResult{Seq: t.Seq, Name: t.Name, Msg: last}
}

func backoff(base, max time.Duration, attempt int) time.Duration {
	// Cap the shift: a large attempt count (e.g. -r 999) would otherwise
	// overflow to 0 and turn retries into a busy loop.
	shift := attempt - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 30 {
		return max
	}
	d := base * time.Duration(int64(1)<<uint(shift))
	if d <= 0 || d > max {
		return max
	}
	return d
}

func (r *Recorder) downloadBatch(ctx context.Context, tasks []task, label string, retries int, showProgress bool) (ok int, fails []downloadResult) {
	total := len(tasks)
	if total == 0 {
		return 0, nil
	}
	workers := r.opts.Workers
	if workers < 1 {
		workers = 1
	}
	if workers > total {
		workers = total
	}
	jobs := make(chan int)
	var mu sync.Mutex
	var done int
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				res := r.downloadOne(ctx, tasks[i], retries)
				mu.Lock()
				done++
				if res.OK {
					ok++
				} else {
					fails = append(fails, res)
				}
				if showProgress {
					fmt.Printf("\r[%s] %d/%d 完成，成功 %d，失败 %d   ", label, done, total, ok, len(fails))
				}
				mu.Unlock()
			}
		}()
	}
	for i := range tasks {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if showProgress {
		fmt.Println()
	}
	return ok, fails
}

func (r *Recorder) taskFor(seq int, rawURL string, key *m3u8.KeyInfo) task {
	return task{Seq: seq, URL: rawURL, Key: key, Name: util.Pad6(seq) + "_" + util.Basename(rawURL)}
}

func (r *Recorder) collectSaved() map[int]struct{} {
	seqs := map[int]struct{}{}
	names, err := os.ReadDir(r.opts.Outdir)
	if err != nil {
		return seqs
	}
	re := regexp.MustCompile(`^(\d{6})_`)
	for _, ent := range names {
		m := re.FindStringSubmatch(ent.Name())
		if m == nil {
			continue
		}
		full := filepath.Join(r.opts.Outdir, ent.Name())
		st, err := os.Stat(full)
		if err != nil || st.IsDir() || st.Size() == 0 {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		seqs[n] = struct{}{}
	}
	return seqs
}

func (r *Recorder) markSaved(t task) bool {
	p := filepath.Join(r.opts.Outdir, t.Name)
	st, err := os.Stat(p)
	if err != nil || st.Size() == 0 {
		return false
	}
	r.saved[t.Seq] = struct{}{}
	r.downloaded[t.Seq] = t.Name
	return true
}

func (r *Recorder) printFollowStatus(added []int) {
	if len(r.saved) == 0 {
		return
	}
	arr := make([]int, 0, len(r.saved))
	for n := range r.saved {
		arr = append(arr, n)
	}
	sort.Ints(arr)
	first, last := arr[0], arr[len(arr)-1]
	var missing []int
	for n := first; n <= last; n++ {
		if _, ok := r.saved[n]; !ok {
			missing = append(missing, n)
		}
	}
	status := fmt.Sprintf("[跟随] 新增 %s（%d 片）｜累计 #%d-#%d，共 %d 片｜",
		util.FormatRanges(added, 8), len(added), first, last, len(r.saved))
	if len(missing) > 0 {
		status += fmt.Sprintf("缺块 %d：%s", len(missing), util.FormatRanges(missing, 8))
	} else {
		status += "连续，无缺块"
	}
	r.log(status)
}

func probeExists(ctx context.Context, rawURL string, retries int, retryInterval time.Duration) *bool {
	for attempt := 1; attempt <= retries; attempt++ {
		res := httpx.Get(ctx, rawURL, httpx.Options{Timeout: 10 * time.Second, RangeProbe: true})
		if res.Status == 200 || res.Status == 206 {
			v := true
			return &v
		}
		if util.GoneStatus(res.Status) {
			v := false
			return &v
		}
		if attempt < retries {
			_ = httpx.Sleep(ctx, backoff(retryInterval, 8*time.Second, attempt))
		}
	}
	return nil
}

func findEarliestAvailable(ctx context.Context, buildURL func(int) string, lo, hi, retries int, retryInterval time.Duration) *int {
	if exists := probeExists(ctx, buildURL(hi), retries, retryInterval); exists == nil || !*exists {
		return nil
	}
	if lo == hi {
		return &lo
	}
	if exists := probeExists(ctx, buildURL(lo), retries, retryInterval); exists != nil && *exists {
		return &lo
	}
	left, right := lo, hi
	for right-left > 1 {
		mid := (left + right) >> 1
		res := probeExists(ctx, buildURL(mid), retries, retryInterval)
		if res != nil && *res {
			right = mid
		} else if res != nil && !*res {
			left = mid
		} else {
			right = mid
		}
	}
	return &right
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
			ext := pattern.Suffix
			if i := strings.LastIndex(ext, "."); i >= 0 {
				ext = ext[i+1:]
			}
			r.log(fmt.Sprintf("编号模式: %s<N>%s，当前最早为 #%d，正在二分定位最早存活分片 (%d ~ %d)…",
				pattern.Prefix, ext, firstNum, lo, firstNum-1))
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

func (r *Recorder) follow(ctx context.Context, playlist m3u8.MediaPlaylist, liveRetry map[int]task, liveGoneAttempts map[int]int) {
	interval := r.opts.Poll
	mode := "手动"
	if interval <= 0 {
		interval = RecommendedPollInterval(playlist)
		mode = "自动"
	} else if interval < 0.25 {
		interval = 0.25
	}
	gonePlaylistFailures := 0
	playlistErrorStreak := 0
	r.saved = r.collectSaved()
	lastSeenSeq := playlist.Segments[len(playlist.Segments)-1].Seq
	nextPoll := time.Now()
	r.log(fmt.Sprintf("跟随录制中（%s每 %.2fs 轮询；实时分片 404 跨轮重试最多 %d 次；按 Q 或 Ctrl+C 结束）…",
		mode, interval, r.opts.Live404Retries))

	for ctx.Err() == nil {
		wait := time.Until(nextPoll)
		if wait > 0 {
			if err := httpx.Sleep(ctx, wait); err != nil {
				r.log("已请求停止跟随录制，开始最终缺块检查。")
				return
			}
		}
		if ctx.Err() != nil {
			r.log("已请求停止跟随录制，开始最终缺块检查。")
			return
		}
		pollStarted := time.Now()
		pl, err := r.fetchPlaylist(ctx, 1, r.opts.PlaylistTimeout)
		if err != nil {
			if ctx.Err() != nil || httpx.IsAborted(err) {
				r.log("已请求停止跟随录制，开始最终缺块检查。")
				return
			}
			msg := err.Error()
			playlistErrorStreak++
			goneMatch := regexp.MustCompile(`HTTP (403|404|410)\b`).FindStringSubmatch(msg)
			if goneMatch != nil {
				gonePlaylistFailures++
				code := goneMatch[1]
				limit := r.opts.EndAfter404
				if limit > 0 && gonePlaylistFailures >= limit {
					r.log(fmt.Sprintf("播放列表连续 %d 次返回 HTTP %s，判定直播已结束。", gonePlaylistFailures, code))
					return
				}
				count := strconv.Itoa(gonePlaylistFailures)
				if limit > 0 {
					count = fmt.Sprintf("%d/%d", gonePlaylistFailures, limit)
				}
				r.log(fmt.Sprintf("播放列表返回 HTTP %s（连续 %s 次），可能已停播；按 Q 可立即结束。", code, count))
			} else {
				gonePlaylistFailures = 0
				r.log("播放列表获取失败: " + msg + "，继续等待；按 Q 可结束。")
			}
			shift := playlistErrorStreak - 1
			if shift > 4 {
				shift = 4
			}
			backoffSec := interval * float64(int(1)<<uint(shift))
			if backoffSec > 10 {
				backoffSec = 10
			}
			nextPoll = time.Now().Add(time.Duration(backoffSec * float64(time.Second)))
			continue
		}
		gonePlaylistFailures = 0
		playlistErrorStreak = 0

		if r.pattern != nil {
			var currentSample *m3u8.Segment
			for i := range pl.Segments {
				if r.pattern.Regex.MatchString(util.Basename(pl.Segments[i].URL)) {
					currentSample = &pl.Segments[i]
					break
				}
			}
			currentOffset, ok := InferSequenceNumberOffset(pl.Segments, r.pattern.Regex)
			if currentSample != nil && ok && r.offset != nil && currentOffset == *r.offset {
				r.buildURL = MakeNumberedURLBuilder(currentSample.URL, r.pattern.Prefix, r.pattern.Suffix, r.pattern.Width)
			}
		}

		latestSeq := lastSeenSeq
		if len(pl.Segments) > 0 {
			latestSeq = pl.Segments[0].Seq
			for _, s := range pl.Segments {
				if s.Seq > latestSeq {
					latestSeq = s.Seq
				}
			}
		}
		if latestSeq-lastSeenSeq > 12 {
			r.log(fmt.Sprintf("播放列表恢复后跳过约 %d 个编号；这些较早分片可能已过期，不再盲目构造 URL。", latestSeq-lastSeenSeq-1))
		}

		candidates, latest, skipped := BuildFollowCandidates(pl.Segments, &lastSeenSeq, r.buildURL, r.offset, 12)
		lastSeenSeq = latest
		if len(skipped) > 0 {
			r.log("[补漏] 播放列表已跨过 " + util.FormatRanges(skipped, 8) + "，已按编号构造 URL 加入下载队列。")
		}

		tasksBySeq := map[int]task{}
		for seq, t := range liveRetry {
			tasksBySeq[seq] = t
		}
		for _, c := range candidates {
			if _, ok := r.downloaded[c.Seq]; ok {
				continue
			}
			tasksBySeq[c.Seq] = r.taskFor(c.Seq, c.URL, c.Key)
		}
		var newTasks []task
		for _, t := range tasksBySeq {
			if _, ok := r.downloaded[t.Seq]; ok {
				continue
			}
			newTasks = append(newTasks, t)
		}
		sort.Slice(newTasks, func(i, j int) bool { return newTasks[i].Seq < newTasks[j].Seq })

		if len(newTasks) > 0 {
			_, fails := r.downloadBatch(ctx, newTasks, "跟随", 1, false)
			var added []int
			for _, t := range newTasks {
				if r.markSaved(t) {
					added = append(added, t.Seq)
					delete(liveRetry, t.Seq)
					delete(liveGoneAttempts, t.Seq)
				}
			}
			for _, f := range fails {
				var found *task
				for i := range newTasks {
					if newTasks[i].Seq == f.Seq {
						found = &newTasks[i]
						break
					}
				}
				if found == nil {
					continue
				}
				if f.Gone {
					attempts := liveGoneAttempts[f.Seq] + 1
					liveGoneAttempts[f.Seq] = attempts
					if attempts >= r.opts.Live404Retries {
						delete(liveRetry, f.Seq)
						r.log(fmt.Sprintf("    [-] #%d %s: %s（跨轮重试 %d 次后放弃）", f.Seq, f.Name, f.Msg, attempts))
					} else {
						liveRetry[f.Seq] = *found
						r.log(fmt.Sprintf("    [-] #%d %s: %s（后台重试 %d/%d）", f.Seq, f.Name, f.Msg, attempts, r.opts.Live404Retries))
					}
				} else {
					liveRetry[f.Seq] = *found
					r.log(fmt.Sprintf("    [-] #%d %s: %s（将在下轮重试）", f.Seq, f.Name, f.Msg))
				}
			}
			if len(added) > 0 {
				r.printFollowStatus(added)
			}
		}

		nextPoll = pollStarted.Add(time.Duration(interval * float64(time.Second)))
		if pl.Endlist {
			r.log("检测到 #EXT-X-ENDLIST，直播已结束。")
			return
		}
	}
	r.log("已请求停止跟随录制，开始最终缺块检查。")
}

func (r *Recorder) finalize() ([]string, string, error) {
	entries, err := os.ReadDir(r.opts.Outdir)
	if err != nil {
		return nil, r.opts.Outdir, err
	}
	var allFiles []string
	for _, ent := range entries {
		name := ent.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if mediaExts[ext] && !strings.HasPrefix(name, "merged") {
			allFiles = append(allFiles, name)
		}
	}
	sort.Strings(allFiles)

	bySeq := map[int][]string{}
	re := regexp.MustCompile(`^(\d{6})_`)
	for _, name := range allFiles {
		m := re.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		seq, _ := strconv.Atoi(m[1])
		bySeq[seq] = append(bySeq[seq], name)
	}
	excluded := map[string]struct{}{}
	for seq, choices := range bySeq {
		if len(choices) <= 1 {
			continue
		}
		preferred := r.downloaded[seq]
		keep := choices[0]
		for _, name := range choices {
			if name == preferred {
				keep = preferred
				break
			}
		}
		for _, name := range choices {
			if name != keep {
				excluded[name] = struct{}{}
			}
		}
		r.log(fmt.Sprintf("[!] 序号 #%d 有 %d 个分片，合并采用: %s", seq, len(choices), keep))
	}
	var files []string
	for _, name := range allFiles {
		if _, skip := excluded[name]; !skip {
			files = append(files, name)
		}
	}
	if len(excluded) > 0 {
		r.log(fmt.Sprintf("已为合并排除 %d 个重复序号文件（原文件保留不删除）", len(excluded)))
	}
	abs, _ := filepath.Abs(r.opts.Outdir)
	r.log(fmt.Sprintf("输出目录共有 %d 个分片，合并使用 %d 个: %s", len(allFiles), len(files), abs))
	if len(files) == 0 {
		return nil, r.opts.Outdir, nil
	}

	var seqs []int
	for _, f := range files {
		m := re.FindStringSubmatch(f)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		seqs = append(seqs, n)
	}
	sort.Ints(seqs)
	if len(seqs) > 0 {
		have := map[int]struct{}{}
		for _, n := range seqs {
			have[n] = struct{}{}
		}
		var missing []int
		for n := seqs[0]; n <= seqs[len(seqs)-1]; n++ {
			if _, ok := have[n]; !ok {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			r.log(fmt.Sprintf("[!] 缺块 %d 个: %s", len(missing), util.FormatRanges(missing, 999)))
			r.log("    （多为已过期或直播信号中断；缺块时段无法挽回）")
		} else {
			r.log(fmt.Sprintf("[+] 分片连续 (#%d ~ #%d)，无缺块。", seqs[0], seqs[len(seqs)-1]))
		}
	}
	return files, r.opts.Outdir, nil
}

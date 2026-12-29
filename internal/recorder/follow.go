package recorder

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"srtransky/internal/httpx"
	"srtransky/internal/m3u8"
	"srtransky/internal/util"
	"strconv"
	"time"
)

const stopFollowMsg = "已请求停止跟随录制，开始最终缺块检查。"

// pollState tracks consecutive playlist failures between polls.
type pollState struct {
	gone      int // consecutive 403/404/410 responses
	errStreak int // consecutive failures of any kind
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
	var st pollState
	r.saved = r.collectSaved()
	lastSeenSeq := playlist.Segments[len(playlist.Segments)-1].Seq
	nextPoll := time.Now()
	r.log(fmt.Sprintf("跟随录制中（%s每 %.2fs 轮询；实时分片 404 跨轮重试最多 %d 次；按 Q 或 Ctrl+C 结束）…",
		mode, interval, r.opts.Live404Retries))

	for ctx.Err() == nil {
		if wait := time.Until(nextPoll); wait > 0 {
			if err := httpx.Sleep(ctx, wait); err != nil {
				r.log(stopFollowMsg)
				return
			}
		}
		if ctx.Err() != nil {
			r.log(stopFollowMsg)
			return
		}
		pollStarted := time.Now()
		pl, err := r.fetchPlaylist(ctx, 1, r.opts.PlaylistTimeout)
		if err != nil {
			end, next := r.handlePlaylistError(ctx, err, &st, interval)
			if end {
				return
			}
			nextPoll = time.Now().Add(next)
			continue
		}
		st = pollState{}

		r.refreshURLBuilder(pl)
		newTasks := r.planTasks(pl, &lastSeenSeq, liveRetry)
		if len(newTasks) > 0 {
			_, fails := r.downloadBatch(ctx, newTasks, "跟随", 1, false)
			r.recordResults(ctx, newTasks, fails, liveRetry, liveGoneAttempts)
		}

		nextPoll = pollStarted.Add(time.Duration(interval * float64(time.Second)))
		if pl.Endlist {
			r.log("检测到 #EXT-X-ENDLIST，直播已结束。")
			return
		}
	}
	r.log(stopFollowMsg)
}

// handlePlaylistError classifies a failed playlist fetch. It reports whether
// following should end and otherwise how long to wait before the next poll.
func (r *Recorder) handlePlaylistError(ctx context.Context, err error, st *pollState, interval float64) (end bool, next time.Duration) {
	if ctx.Err() != nil || httpx.IsAborted(err) {
		r.log(stopFollowMsg)
		return true, 0
	}
	st.errStreak++
	var fe *httpx.FetchError
	if errors.As(err, &fe) && fe.Gone {
		st.gone++
		code := strconv.Itoa(fe.Status)
		limit := r.opts.EndAfter404
		if limit > 0 && st.gone >= limit {
			r.log(fmt.Sprintf("播放列表连续 %d 次返回 HTTP %s，判定直播已结束。", st.gone, code))
			return true, 0
		}
		count := strconv.Itoa(st.gone)
		if limit > 0 {
			count = fmt.Sprintf("%d/%d", st.gone, limit)
		}
		r.log(fmt.Sprintf("播放列表返回 HTTP %s（连续 %s 次），可能已停播；按 Q 可立即结束。", code, count))
	} else {
		st.gone = 0
		r.log("播放列表获取失败: " + err.Error() + "，继续等待；按 Q 可结束。")
	}
	shift := st.errStreak - 1
	if shift > 4 {
		shift = 4
	}
	backoffSec := interval * float64(int(1)<<uint(shift))
	if backoffSec > 10 {
		backoffSec = 10
	}
	return false, time.Duration(backoffSec * float64(time.Second))
}

// refreshURLBuilder re-anchors the numbered URL builder on the latest playlist
// so constructed URLs follow any token/path changes.
func (r *Recorder) refreshURLBuilder(pl m3u8.MediaPlaylist) {
	if r.pattern == nil {
		return
	}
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

// planTasks returns the sorted segments to download this round: new ones from
// the playlist (including numbers it skipped over) plus pending retries.
func (r *Recorder) planTasks(pl m3u8.MediaPlaylist, lastSeenSeq *int, liveRetry map[int]task) []task {
	latestSeq := *lastSeenSeq
	if len(pl.Segments) > 0 {
		latestSeq = pl.Segments[0].Seq
		for _, s := range pl.Segments {
			if s.Seq > latestSeq {
				latestSeq = s.Seq
			}
		}
	}
	if latestSeq-*lastSeenSeq > 12 {
		r.log(fmt.Sprintf("播放列表恢复后跳过约 %d 个编号；这些较早分片可能已过期，不再盲目构造 URL。", latestSeq-*lastSeenSeq-1))
	}

	candidates, latest, skipped := BuildFollowCandidates(pl.Segments, lastSeenSeq, r.buildURL, r.offset, 12)
	*lastSeenSeq = latest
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
	var tasks []task
	for _, t := range tasksBySeq {
		if _, ok := r.downloaded[t.Seq]; ok {
			continue
		}
		tasks = append(tasks, t)
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Seq < tasks[j].Seq })
	return tasks
}

// recordResults updates saved state and the retry bookkeeping after a batch.
func (r *Recorder) recordResults(ctx context.Context, tasks []task, fails []downloadResult, liveRetry map[int]task, liveGoneAttempts map[int]int) {
	var added []int
	for _, t := range tasks {
		if r.markSaved(t) {
			added = append(added, t.Seq)
			delete(liveRetry, t.Seq)
			delete(liveGoneAttempts, t.Seq)
		}
	}
	bySeq := make(map[int]task, len(tasks))
	for _, t := range tasks {
		bySeq[t.Seq] = t
	}
	for _, f := range fails {
		if f.Aborted || ctx.Err() != nil {
			continue
		}
		t, ok := bySeq[f.Seq]
		if !ok {
			continue
		}
		switch {
		case !f.Gone:
			liveRetry[f.Seq] = t
			r.log(fmt.Sprintf("    [-] #%d %s: %s（将在下轮重试）", f.Seq, f.Name, f.Msg))
		default:
			attempts := liveGoneAttempts[f.Seq] + 1
			liveGoneAttempts[f.Seq] = attempts
			if attempts >= r.opts.Live404Retries {
				delete(liveRetry, f.Seq)
				r.log(fmt.Sprintf("    [-] #%d %s: %s（跨轮重试 %d 次后放弃）", f.Seq, f.Name, f.Msg, attempts))
			} else {
				liveRetry[f.Seq] = t
				r.log(fmt.Sprintf("    [-] #%d %s: %s（后台重试 %d/%d）", f.Seq, f.Name, f.Msg, attempts, r.opts.Live404Retries))
			}
		}
	}
	if len(added) > 0 {
		r.printFollowStatus(added)
	}
}

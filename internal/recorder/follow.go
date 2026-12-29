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
			var fe *httpx.FetchError
			if errors.As(err, &fe) && fe.Gone {
				gonePlaylistFailures++
				code := strconv.Itoa(fe.Status)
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

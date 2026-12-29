package recorder

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"srtransky/internal/httpx"
	"srtransky/internal/m3u8"
	"srtransky/internal/util"
	"sync"
	"time"
)

func (r *Recorder) downloadOne(ctx context.Context, t task, retries int) downloadResult {
	file := filepath.Join(r.opts.Outdir, t.Name)
	if st, err := os.Stat(file); err == nil && st.Size() > 0 {
		return downloadResult{OK: true, Skip: true, Seq: t.Seq, Name: t.Name}
	}
	last := ""
	for attempt := 1; attempt <= retries; attempt++ {
		if ctx.Err() != nil {
			return downloadResult{Aborted: true, Seq: t.Seq, Name: t.Name, Msg: ctx.Err().Error()}
		}
		res := httpx.Get(ctx, t.URL, httpx.Options{Timeout: 30 * time.Second})
		if ctx.Err() != nil || httpx.IsAborted(res.Err) {
			msg := ""
			if ctx.Err() != nil {
				msg = ctx.Err().Error()
			} else if res.Err != nil {
				msg = res.Err.Error()
			}
			return downloadResult{Aborted: true, Seq: t.Seq, Name: t.Name, Msg: msg}
		}
		if res.Status == 200 && len(res.Body) > 0 {
			data := res.Body
			if t.Key != nil {
				plain, err := r.decrypt(ctx, data, t.Key, t.Seq)
				if err != nil {
					if ctx.Err() != nil || httpx.IsAborted(err) {
						return downloadResult{Aborted: true, Seq: t.Seq, Name: t.Name, Msg: err.Error()}
					}
					last = "decrypt: " + err.Error()
					if attempt < retries {
						if err := httpx.Sleep(ctx, httpx.Jitter(httpx.Backoff(r.opts.RetryInterval, r.opts.MaxRetryDelay, attempt))); err != nil {
							return downloadResult{Aborted: true, Seq: t.Seq, Name: t.Name, Msg: err.Error()}
						}
						continue
					}
					return downloadResult{Seq: t.Seq, Name: t.Name, Msg: last}
				}
				data = plain
			}
			if len(data) > 0 {
				tmp := file + ".part"
				if err := os.WriteFile(tmp, data, 0o644); err != nil {
					_ = os.Remove(tmp)
					return downloadResult{Seq: t.Seq, Name: t.Name, Msg: err.Error()}
				}
				if err := os.Rename(tmp, file); err != nil {
					_ = os.Remove(tmp)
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
			if err := httpx.Sleep(ctx, httpx.Jitter(httpx.Backoff(r.opts.RetryInterval, r.opts.MaxRetryDelay, attempt))); err != nil {
				return downloadResult{Aborted: true, Seq: t.Seq, Name: t.Name, Msg: err.Error()}
			}
		}
	}
	return downloadResult{Seq: t.Seq, Name: t.Name, Msg: last}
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
	useBar := showProgress && r.opts.Progress && !r.opts.Verbose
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
				if r.opts.Verbose {
					switch {
					case res.Skip:
						r.log(fmt.Sprintf("    [v] #%d %s 已存在，跳过", res.Seq, res.Name))
					case res.OK:
						r.log(fmt.Sprintf("    [v] #%d %s 完成", res.Seq, res.Name))
					}
				}
				if useBar {
					fmt.Printf("\r[%s] %d/%d 完成，成功 %d，失败 %d   ", label, done, total, ok, len(fails))
				}
				mu.Unlock()
			}
		}()
	}
dispatch:
	for i := range tasks {
		select {
		case <-ctx.Done():
			break dispatch
		case jobs <- i:
		}
	}
	close(jobs)
	wg.Wait()
	if showProgress {
		if useBar {
			fmt.Println()
		} else {
			r.log(fmt.Sprintf("[%s] %d/%d 完成，成功 %d，失败 %d", label, done, total, ok, len(fails)))
		}
	}
	return ok, fails
}

func (r *Recorder) taskFor(seq int, rawURL string, key *m3u8.KeyInfo) task {
	return task{Seq: seq, URL: rawURL, Key: key, Name: util.Pad6(seq) + "_" + util.Basename(rawURL)}
}

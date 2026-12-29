package recorder

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"srtransky/internal/m3u8"
)

func segBody(n int) []byte { return []byte(fmt.Sprintf("segment-%d-payload", n)) }

func playlist(first, last int, end bool) string {
	lines := []string{"#EXTM3U", "#EXT-X-TARGETDURATION:1", fmt.Sprintf("#EXT-X-MEDIA-SEQUENCE:%d", first)}
	for i := first; i <= last; i++ {
		lines = append(lines, "#EXTINF:1.0,", fmt.Sprintf("media-abc_%d.ts", i))
	}
	if end {
		lines = append(lines, "#EXT-X-ENDLIST")
	}
	return strings.Join(lines, "\n")
}

// A live stream whose window slides one segment per poll and ends with ENDLIST.
func TestFollowRollingWindowDownloadsEverything(t *testing.T) {
	var polls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/live/index.m3u8", func(w http.ResponseWriter, r *http.Request) {
		n := int(atomic.AddInt32(&polls, 1))
		// Window of 2 segments sliding by one per poll; ENDLIST once past 7.
		first := n - 1
		if first < 0 {
			first = 0
		}
		last := first + 1
		_, _ = w.Write([]byte(playlist(first, last, last >= 7)))
	})
	mux.HandleFunc("/live/", func(w http.ResponseWriter, r *http.Request) {
		var n int
		if _, err := fmt.Sscanf(r.URL.Path, "/live/media-abc_%d.ts", &n); err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(segBody(n))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	outdir := t.TempDir()
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir: outdir, Retries: 2, Workers: 3, Poll: 0.25,
		RetryInterval: 50 * time.Millisecond, Follow: true, Log: func(string) {},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	files, _, err := rec.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 8 {
		t.Fatalf("want 8 segments (0..7), got %d: %v", len(files), files)
	}
	for n := 0; n <= 7; n++ {
		got, err := os.ReadFile(filepath.Join(outdir, fmt.Sprintf("%06d_media-abc_%d.ts", n, n)))
		if err != nil || !bytes.Equal(got, segBody(n)) {
			t.Fatalf("segment %d: err=%v body=%q", n, err, got)
		}
	}
}

// Many segments downloaded concurrently with AES-128 exercise the shared key
// cache; run with -race.
func TestAES128ConcurrentDecrypt(t *testing.T) {
	key := []byte("0123456789abcdef")
	const count = 24
	var keyHits int32
	lines := []string{"#EXTM3U", "#EXT-X-TARGETDURATION:1", "#EXT-X-MEDIA-SEQUENCE:0", `#EXT-X-KEY:METHOD=AES-128,URI="key.bin"`}
	for i := 0; i < count; i++ {
		lines = append(lines, "#EXTINF:1.0,", fmt.Sprintf("media-abc_%d.ts", i))
	}
	lines = append(lines, "#EXT-X-ENDLIST")
	pl := strings.Join(lines, "\n")

	encrypt := func(seq int, plain []byte) []byte {
		pad := aes.BlockSize - len(plain)%aes.BlockSize
		data := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
		block, _ := aes.NewCipher(key)
		cipher.NewCBCEncrypter(block, ivFromSeq(seq)).CryptBlocks(data, data)
		return data
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/live/index.m3u8", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(pl)) })
	mux.HandleFunc("/live/key.bin", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&keyHits, 1)
		_, _ = w.Write(key)
	})
	mux.HandleFunc("/live/", func(w http.ResponseWriter, r *http.Request) {
		var n int
		if _, err := fmt.Sscanf(r.URL.Path, "/live/media-abc_%d.ts", &n); err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(encrypt(n, segBody(n)))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	outdir := t.TempDir()
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir: outdir, Retries: 2, Workers: 8, RetryInterval: 50 * time.Millisecond,
		Follow: false, Log: func(string) {},
	})
	files, _, err := rec.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != count {
		t.Fatalf("want %d files, got %d", count, len(files))
	}
	for n := 0; n < count; n++ {
		got, err := os.ReadFile(filepath.Join(outdir, fmt.Sprintf("%06d_media-abc_%d.ts", n, n)))
		if err != nil || !bytes.Equal(got, segBody(n)) {
			t.Fatalf("segment %d not decrypted correctly: err=%v body=%q", n, err, got)
		}
	}
}

func TestFollowEndsAfterRepeatedPlaylistGone(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	var mu sync.Mutex
	var logs []string
	rec := New(srv.URL+"/live.m3u8", Options{
		Outdir: t.TempDir(), EndAfter404: 3, Poll: 0.25, PlaylistTimeout: 2 * time.Second,
		Log: func(m string) { mu.Lock(); logs = append(logs, m); mu.Unlock() },
	})
	done := make(chan struct{})
	go func() {
		rec.follow(context.Background(), m3u8.MediaPlaylist{
			Target:   1,
			Segments: []m3u8.Segment{{Seq: 1, Dur: 1, URL: "http://x/1.ts"}},
		}, map[int]task{}, map[int]int{})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("follow did not end after repeated 404")
	}
	if got := atomic.LoadInt32(&hits); got != 3 {
		t.Fatalf("want exactly 3 playlist requests, got %d", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(strings.Join(logs, "\n"), "判定直播已结束") {
		t.Fatalf("missing end log: %v", logs)
	}
}

// A non-gone failure (500) must not be treated as stream end.
func TestFollowDoesNotEndOnServerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	var mu sync.Mutex
	var logs []string
	rec := New(srv.URL+"/live.m3u8", Options{
		Outdir: t.TempDir(), EndAfter404: 2, Poll: 0.25, PlaylistTimeout: time.Second,
		Log: func(m string) { mu.Lock(); logs = append(logs, m); mu.Unlock() },
	})
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	rec.follow(ctx, m3u8.MediaPlaylist{
		Target:   1,
		Segments: []m3u8.Segment{{Seq: 1, Dur: 1, URL: "http://x/1.ts"}},
	}, map[int]task{}, map[int]int{})
	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(strings.Join(logs, "\n"), "判定直播已结束") {
		t.Fatalf("500s must not end the stream: %v", logs)
	}
}

func newSegServer(t *testing.T, pl func(hit int) string, alive func(n int) bool, hits map[int]*int32) *httptest.Server {
	t.Helper()
	var polls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/live/index.m3u8", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(pl(int(atomic.AddInt32(&polls, 1)))))
	})
	mux.HandleFunc("/live/", func(w http.ResponseWriter, r *http.Request) {
		var n int
		if _, err := fmt.Sscanf(r.URL.Path, "/live/media-abc_%d.ts", &n); err != nil {
			http.NotFound(w, r)
			return
		}
		if c, ok := hits[n]; ok {
			atomic.AddInt32(c, 1)
		}
		if !alive(n) {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(segBody(n))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func seqsOf(t *testing.T, files []string) map[int]bool {
	t.Helper()
	out := map[int]bool{}
	for _, f := range files {
		var n int
		if _, err := fmt.Sscanf(f, "%06d_", &n); err != nil {
			t.Fatalf("bad name %s", f)
		}
		out[n] = true
	}
	return out
}

// Backfill must binary-search the earliest surviving segment and stop there.
func TestBackfillFindsEarliestAliveSegment(t *testing.T) {
	srv := newSegServer(t,
		func(int) string { return playlist(20, 21, true) },
		func(n int) bool { return n >= 14 }, nil)
	var mu sync.Mutex
	var logs []string
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir: t.TempDir(), Retries: 2, Workers: 4, RetryInterval: 20 * time.Millisecond,
		BackfillMax: 12, Log: func(m string) { mu.Lock(); logs = append(logs, m); mu.Unlock() },
	})
	files, _, err := rec.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := seqsOf(t, files)
	for n := 14; n <= 21; n++ {
		if !got[n] {
			t.Fatalf("missing #%d in %v", n, files)
		}
	}
	if len(got) != 8 {
		t.Fatalf("expected exactly 14..21, got %v", files)
	}
	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "<N>.ts") {
		t.Fatalf("expected pattern log to keep dot (<N>.ts), got:\n%s", joined)
	}
}

// A live segment that stays 404 must be given up on without stalling the rest.
func TestFollowGivesUpOnExpiredSegment(t *testing.T) {
	srv := newSegServer(t,
		func(hit int) string {
			first := hit - 1
			return playlist(first, first+1, first+1 >= 5)
		},
		func(n int) bool { return n != 2 }, nil)
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir: t.TempDir(), Retries: 2, Workers: 2, Poll: 0.25, Live404Retries: 2,
		RetryInterval: 20 * time.Millisecond, Follow: true, Log: func(string) {},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	files, _, err := rec.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := seqsOf(t, files)
	for _, n := range []int{0, 1, 3, 4, 5} {
		if !got[n] {
			t.Fatalf("missing #%d in %v", n, files)
		}
	}
	if got[2] {
		t.Fatalf("#2 is 404 and must be absent: %v", files)
	}
}

// Re-running with the same outdir resumes: existing non-empty segments are kept
// and not downloaded again.
func TestResumeSkipsExistingSegments(t *testing.T) {
	hits := map[int]*int32{0: new(int32), 1: new(int32), 2: new(int32)}
	srv := newSegServer(t,
		func(int) string { return playlist(0, 2, true) },
		func(int) bool { return true }, hits)
	outdir := t.TempDir()
	existing := filepath.Join(outdir, "000000_media-abc_0.ts")
	if err := os.WriteFile(existing, []byte("keep-me"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir: outdir, Retries: 2, Workers: 2, RetryInterval: 20 * time.Millisecond,
		Follow: false, Log: func(string) {},
	})
	files, _, err := rec.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("files=%v", files)
	}
	if b, _ := os.ReadFile(existing); string(b) != "keep-me" {
		t.Fatalf("existing segment overwritten: %q", b)
	}
	if n := atomic.LoadInt32(hits[0]); n != 0 {
		t.Fatalf("segment 0 should not be fetched again, hits=%d", n)
	}
	if atomic.LoadInt32(hits[1]) == 0 || atomic.LoadInt32(hits[2]) == 0 {
		t.Fatal("missing segments should be fetched")
	}
}

func TestVerboseAndNonTerminalSummary(t *testing.T) {
	srv := newSegServer(t,
		func(int) string { return playlist(0, 1, true) },
		func(int) bool { return true }, nil)
	var mu sync.Mutex
	var logs []string
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir: t.TempDir(), Retries: 2, Workers: 2, RetryInterval: 20 * time.Millisecond,
		Follow: false, Verbose: true, Progress: false,
		Log: func(m string) { mu.Lock(); logs = append(logs, m); mu.Unlock() },
	})
	if _, _, err := rec.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "[当前] 2/2 完成，成功 2，失败 0") {
		t.Fatalf("missing summary line: %s", joined)
	}
	if strings.Count(joined, "[v] #") != 2 {
		t.Fatalf("want 2 verbose lines: %s", joined)
	}
}

func TestVerboseWithProgressEmitsSummary(t *testing.T) {
	srv := newSegServer(t,
		func(int) string { return playlist(0, 1, true) },
		func(int) bool { return true }, nil)
	var mu sync.Mutex
	var logs []string
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir: t.TempDir(), Retries: 2, Workers: 2, RetryInterval: 20 * time.Millisecond,
		Follow: false, Verbose: true, Progress: true,
		Log: func(m string) { mu.Lock(); logs = append(logs, m); mu.Unlock() },
	})
	if _, _, err := rec.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "[当前] 2/2 完成，成功 2，失败 0") {
		t.Fatalf("missing summary line when Verbose+Progress: %s", joined)
	}
	if strings.Count(joined, "[v] #") != 2 {
		t.Fatalf("want 2 verbose lines: %s", joined)
	}
}

func TestNewCapsWorkers(t *testing.T) {
	rec := New("http://example.com/index.m3u8", Options{Workers: 999})
	if rec.opts.Workers != maxWorkers {
		t.Fatalf("got workers=%d want %d", rec.opts.Workers, maxWorkers)
	}
}

func TestFollowCancelSuppressesCanceledSegmentLog(t *testing.T) {
	segStarted := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/live/index.m3u8", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(playlist(1, 2, false)))
	})
	mux.HandleFunc("/live/", func(w http.ResponseWriter, r *http.Request) {
		select {
		case segStarted <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var logs []string
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir: t.TempDir(), Workers: 1, Poll: 0.25, PlaylistTimeout: 5 * time.Second,
		Log: func(m string) { mu.Lock(); logs = append(logs, m); mu.Unlock() },
	})
	go func() {
		select {
		case <-segStarted:
			time.Sleep(30 * time.Millisecond)
		case <-time.After(2 * time.Second):
		}
		cancel()
	}()
	rec.follow(ctx, m3u8.MediaPlaylist{
		Target:   1,
		Segments: []m3u8.Segment{{Seq: 1, Dur: 1, URL: srv.URL + "/live/media-abc_1.ts"}},
	}, map[int]task{}, map[int]int{})

	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "已请求停止跟随录制") {
		t.Fatalf("expected clean stop log, got:\n%s", joined)
	}
	if strings.Contains(joined, "将在下轮重试") || strings.Contains(joined, "context canceled") {
		t.Fatalf("expected canceled segment retry log to be suppressed, got:\n%s", joined)
	}
}

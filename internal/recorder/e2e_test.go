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

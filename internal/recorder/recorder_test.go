package recorder

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"srtransky/internal/m3u8"
)

func TestRecorderDownloadsPlaylist(t *testing.T) {
	media := strings.Join([]string{
		"#EXTM3U",
		"#EXT-X-MEDIA-SEQUENCE:0",
		"#EXT-X-TARGETDURATION:6",
		"#EXTINF:6.0,",
		"media-abc_0.ts",
		"#EXTINF:6.0,",
		"media-abc_1.ts",
		"#EXT-X-ENDLIST",
	}, "\n")

	mux := http.NewServeMux()
	mux.HandleFunc("/live/index.m3u8", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(media))
	})
	mux.HandleFunc("/live/media-abc_0.ts", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte{0x47, 0x40, 0x00, 0x11})
	})
	mux.HandleFunc("/live/media-abc_1.ts", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte{0x47, 0x40, 0x00, 0x12})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	outdir := t.TempDir()
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir:        outdir,
		Retries:       2,
		Workers:       2,
		RetryInterval: 100 * time.Millisecond,
		Follow:        false,
		BackfillMax:   8,
		Log:           func(string) {},
	})
	files, _, err := rec.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 2 {
		t.Fatalf("files=%v", files)
	}
	for _, name := range []string{"000000_media-abc_0.ts", "000001_media-abc_1.ts"} {
		st, err := os.Stat(filepath.Join(outdir, name))
		if err != nil || st.Size() == 0 {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
}

func TestRecorderKeepsSegmentsThatRotateDuringBackfill(t *testing.T) {
	var playlistHits int
	mux := http.NewServeMux()
	mux.HandleFunc("/live/index.m3u8", func(w http.ResponseWriter, r *http.Request) {
		playlistHits++
		if playlistHits <= 2 {
			_, _ = w.Write([]byte(strings.Join([]string{
				"#EXTM3U",
				"#EXT-X-MEDIA-SEQUENCE:10",
				"#EXT-X-TARGETDURATION:2",
				"#EXTINF:2.0,",
				"media-abc_10.ts",
				"#EXTINF:2.0,",
				"media-abc_11.ts",
			}, "\n")))
			return
		}
		_, _ = w.Write([]byte(strings.Join([]string{
			"#EXTM3U",
			"#EXT-X-MEDIA-SEQUENCE:12",
			"#EXT-X-TARGETDURATION:2",
			"#EXTINF:2.0,",
			"media-abc_12.ts",
			"#EXTINF:2.0,",
			"media-abc_13.ts",
			"#EXT-X-ENDLIST",
		}, "\n")))
	})
	for _, n := range []int{8, 9, 10, 11, 12, 13} {
		name := fmt.Sprintf("/live/media-abc_%d.ts", n)
		mux.HandleFunc(name, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte{0x47, 0x40, 0x00, 0x11})
		})
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()

	outdir := t.TempDir()
	rec := New(srv.URL+"/live/index.m3u8", Options{
		Outdir:        outdir,
		Retries:       2,
		Workers:       2,
		RetryInterval: 50 * time.Millisecond,
		Follow:        false,
		BackfillMax:   2,
		Log:           func(string) {},
	})
	files, _, err := rec.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, name := range files {
		have[name] = true
	}
	for _, name := range []string{
		"000010_media-abc_10.ts",
		"000011_media-abc_11.ts",
		"000012_media-abc_12.ts",
		"000013_media-abc_13.ts",
	} {
		if !have[name] {
			t.Fatalf("missing %s in %v", name, files)
		}
	}
}

func TestFollowStopsOnCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	var logs []string
	rec := New(srv.URL+"/live.m3u8", Options{
		Outdir:          t.TempDir(),
		PlaylistTimeout: 10 * time.Second,
		Log:             func(m string) { logs = append(logs, m) },
	})
	started := time.Now()
	go func() {
		time.Sleep(80 * time.Millisecond)
		cancel()
	}()
	rec.follow(ctx, m3u8.MediaPlaylist{
		Target:   2,
		Segments: []m3u8.Segment{{Seq: 1, Dur: 2, URL: "http://x/1.ts"}},
	}, map[int]task{}, map[int]int{})
	if time.Since(started) > 2*time.Second {
		t.Fatal("follow should stop promptly")
	}
	joined := strings.Join(logs, "\n")
	if strings.Contains(joined, "播放列表获取失败") {
		t.Fatalf("should not log fetch failure on stop: %s", joined)
	}
	if !strings.Contains(joined, "已请求停止跟随录制") {
		t.Fatalf("should log clean stop: %s", joined)
	}
}

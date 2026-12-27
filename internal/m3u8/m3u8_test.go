package m3u8

import (
	"context"
	"testing"
)

func TestParseMasterAndPickHighest(t *testing.T) {
	text := stringsJoin(
		"#EXTM3U",
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360",
		"low/index.m3u8",
		`#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1920x1080,CODECS="avc1.640028,mp4a.40.2"`,
		"high/index.m3u8",
		"#EXT-X-STREAM-INF:BANDWIDTH=1500000,RESOLUTION=1280x720",
		"mid/index.m3u8",
	)
	variants := ParseMaster(text, "https://cdn.example.com/live/master.m3u8")
	if len(variants) != 3 {
		t.Fatalf("variants=%d", len(variants))
	}
	best := PickHighestVariant(variants)
	if best.Width != 1920 || best.Height != 1080 {
		t.Fatalf("best=%+v", best)
	}
	if best.URL != "https://cdn.example.com/live/high/index.m3u8" {
		t.Fatalf("url=%s", best.URL)
	}
}

func TestParseMedia(t *testing.T) {
	text := stringsJoin(
		"#EXTM3U",
		"#EXT-X-MEDIA-SEQUENCE:10",
		"#EXT-X-TARGETDURATION:6",
		"#EXTINF:5.5,",
		"seg_10.ts",
		"#EXTINF:6.0,",
		"seg_11.ts",
		"#EXT-X-ENDLIST",
	)
	pl := ParseMedia(text, "https://cdn.example.com/x/playlist.m3u8")
	if pl.MediaSequence != 10 || pl.Target != 6 || !pl.Endlist {
		t.Fatalf("%+v", pl)
	}
	if len(pl.Segments) != 2 || pl.Segments[0].Seq != 10 || pl.Segments[1].Seq != 11 {
		t.Fatalf("%+v", pl.Segments)
	}
	if pl.Segments[0].Dur != 5.5 {
		t.Fatalf("dur=%v", pl.Segments[0].Dur)
	}
	if pl.Segments[0].URL != "https://cdn.example.com/x/seg_10.ts" {
		t.Fatalf("url=%s", pl.Segments[0].URL)
	}
}

func TestParseMediaAES(t *testing.T) {
	text := stringsJoin(
		"#EXTM3U",
		`#EXT-X-KEY:METHOD=AES-128,URI="key.bin",IV=0x0000000000000000000000000000000a`,
		"#EXTINF:6,",
		"seg0.ts",
	)
	pl := ParseMedia(text, "https://cdn.example.com/x/playlist.m3u8")
	if len(pl.Segments) != 1 || pl.Segments[0].Key == nil {
		t.Fatalf("%+v", pl.Segments)
	}
	if pl.Segments[0].Key.URI != "https://cdn.example.com/x/key.bin" {
		t.Fatalf("uri=%s", pl.Segments[0].Key.URI)
	}
	if pl.Segments[0].Key.IV != "0x0000000000000000000000000000000a" {
		t.Fatalf("iv=%s", pl.Segments[0].Key.IV)
	}
}

func TestResolveMediaPlaylist(t *testing.T) {
	pages := map[string]string{
		"https://cdn/master.m3u8": stringsJoin(
			"#EXT-X-STREAM-INF:BANDWIDTH=1000,RESOLUTION=640x360",
			"low.m3u8",
			"#EXT-X-STREAM-INF:BANDWIDTH=9000,RESOLUTION=1920x1080",
			"high.m3u8",
		),
		"https://cdn/high.m3u8": "#EXTM3U\n#EXTINF:6,\nseg0.ts\n",
	}
	fetch := func(ctx context.Context, u string) (string, error) {
		text, ok := pages[u]
		if !ok {
			t.Fatalf("missing %s", u)
		}
		return text, nil
	}
	got, _, err := ResolveMediaPlaylist(context.Background(), "https://cdn/master.m3u8", fetch, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://cdn/high.m3u8" {
		t.Fatalf("got %s", got)
	}
}

func stringsJoin(lines ...string) string {
	out := ""
	for i, l := range lines {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}

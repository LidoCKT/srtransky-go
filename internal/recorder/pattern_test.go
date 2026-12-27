package recorder

import (
	"testing"

	"srtransky/internal/m3u8"
)

func TestDetectNumberPatternLeadingOdd(t *testing.T) {
	urls := []string{
		"https://c/media-u7i3rotmd_0.ts",
		"https://c/media-u25ckyd5g_1.ts",
		"https://c/media-u25ckyd5g_2.ts",
		"https://c/media-u25ckyd5g_3.ts",
		"https://c/media-u25ckyd5g_4.ts",
	}
	p := DetectNumberPattern(urls)
	if p == nil {
		t.Fatal("pattern should be detected")
	}
	if p.Numbers[0] != 1 || p.Numbers[len(p.Numbers)-1] != 4 {
		t.Fatalf("numbers=%v", p.Numbers)
	}
}

func TestMakeNumberedURLBuilder(t *testing.T) {
	build := MakeNumberedURLBuilder("https://cdn.example.com/live/media-abc_7.ts?token=xyz", "media-abc_", ".ts", 1)
	if build(0) != "https://cdn.example.com/live/media-abc_0.ts?token=xyz" {
		t.Fatalf("got %s", build(0))
	}
	if build(42) != "https://cdn.example.com/live/media-abc_42.ts?token=xyz" {
		t.Fatalf("got %s", build(42))
	}
}

func TestInferSequenceNumberOffset(t *testing.T) {
	p := DetectNumberPattern([]string{
		"https://c/media-abc_100.ts",
		"https://c/media-abc_101.ts",
		"https://c/media-abc_102.ts",
	})
	segs := []m3u8.Segment{
		{Seq: 90, URL: "https://c/media-abc_100.ts"},
		{Seq: 91, URL: "https://c/media-abc_101.ts"},
		{Seq: 92, URL: "https://c/media-abc_102.ts"},
	}
	off, ok := InferSequenceNumberOffset(segs, p.Regex)
	if !ok || off != 10 {
		t.Fatalf("off=%d ok=%v", off, ok)
	}
}

func TestBuildFollowCandidates(t *testing.T) {
	build := MakeNumberedURLBuilder("https://c/media-abc_5.ts", "media-abc_", ".ts", 1)
	segs := []m3u8.Segment{
		{Seq: 5, URL: "https://c/media-abc_5.ts", Dur: 6},
		{Seq: 9, URL: "https://c/media-abc_9.ts", Dur: 6},
	}
	last := 5
	offset := 0
	cands, latest, skipped := BuildFollowCandidates(segs, &last, build, &offset, 12)
	if latest != 9 {
		t.Fatalf("latest=%d", latest)
	}
	if len(cands) != 5 {
		t.Fatalf("cands=%v", cands)
	}
	for i, seq := range []int{5, 6, 7, 8, 9} {
		if cands[i].Seq != seq {
			t.Fatalf("cands=%v", cands)
		}
	}
	if len(skipped) != 3 || skipped[0] != 6 || skipped[2] != 8 {
		t.Fatalf("skipped=%v", skipped)
	}
}

func TestRecommendedPollInterval(t *testing.T) {
	pl := m3u8.MediaPlaylist{
		Target: 6,
		Segments: []m3u8.Segment{
			{Dur: 6},
			{Dur: 6},
		},
	}
	iv := RecommendedPollInterval(pl)
	if iv < 0.5 || iv > 2.0 {
		t.Fatalf("poll interval out of range: %v", iv)
	}
}

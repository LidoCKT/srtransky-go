package util

import "testing"

func TestFormatRanges(t *testing.T) {
	if got := FormatRanges(nil, 8); got != "无" {
		t.Fatalf("empty: %q", got)
	}
	got := FormatRanges([]int{1, 2, 3, 7, 9, 10}, 8)
	if got != "#1-#3、#7、#9-#10" {
		t.Fatalf("got %q", got)
	}
}

func TestBasename(t *testing.T) {
	if got := Basename("https://cdn.example.com/live/seg_10.ts?token=1"); got != "seg_10.ts" {
		t.Fatalf("got %q", got)
	}
}

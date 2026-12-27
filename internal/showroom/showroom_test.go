package showroom

import "testing"

func TestSelectHLSURL(t *testing.T) {
	got := SelectHLSURL([]StreamingURL{
		{Type: "hls", Quality: 1, URL: "q1"},
		{Type: "hls_all", URL: "all"},
	})
	if got != "all" {
		t.Fatalf("got %s", got)
	}
	got = SelectHLSURL([]StreamingURL{
		{Type: "hls", Quality: 3, URL: "q3"},
		{Type: "hls", Quality: 1, URL: "q1"},
		{Type: "hls", Quality: 2, URL: "q2"},
	})
	if got != "q3" {
		t.Fatalf("got %s", got)
	}
	if SelectHLSURL(nil) != "" {
		t.Fatal("empty list should return empty")
	}
}

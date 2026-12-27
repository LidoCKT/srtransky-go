package minyami

import "testing"

func TestFindMinyamiExplicit(t *testing.T) {
	if got := FindMinyami("/custom/minyami"); got != "/custom/minyami" {
		t.Fatalf("got %q", got)
	}
}

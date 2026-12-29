package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestQuietLogFilter(t *testing.T) {
	r, w, _ := os.Pipe()
	old := os.Stdout
	os.Stdout = w
	for _, m := range []string{"[*] info", "[!] warn", "[+] done", "    [-] seg", "\n[!] after newline", "plain"} {
		quietLog(m)
	}
	w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	got := strings.TrimSpace(string(b))
	want := "[!] warn\n[+] done\n\n[!] after newline"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

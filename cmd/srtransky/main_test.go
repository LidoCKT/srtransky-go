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

func TestRunVersion(t *testing.T) {
	r, w, _ := os.Pipe()
	old := os.Stdout
	os.Stdout = w
	code := run([]string{"--version"})
	w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	if code != 0 {
		t.Fatalf("exit code=%d want 0", code)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(b)), "srtransky ") {
		t.Fatalf("unexpected version output: %q", string(b))
	}
}

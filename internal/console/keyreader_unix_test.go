//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

package console

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStartKeyReaderStopReleasesFD(t *testing.T) {
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer unix.Close(p[0])
	defer unix.Close(p[1])

	got := make(chan byte, 4)
	stop, err := startKeyReader(p[0], func(b byte) bool {
		got <- b
		return true
	})
	if err != nil {
		t.Fatalf("startKeyReader: %v", err)
	}

	if _, err := unix.Write(p[1], []byte{'x'}); err != nil {
		t.Fatalf("write x: %v", err)
	}
	select {
	case b := <-got:
		if b != 'x' {
			t.Fatalf("got byte %q, want %q", b, 'x')
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for byte from key reader")
	}

	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not return promptly")
	}

	if _, err := unix.Write(p[1], []byte("y\n")); err != nil {
		t.Fatalf("write y\\n: %v", err)
	}
	buf := make([]byte, 8)
	n, err := unix.Read(p[0], buf)
	if err != nil {
		t.Fatalf("read after stop: %v", err)
	}
	if string(buf[:n]) != "y\n" {
		t.Fatalf("read %q after stop, want %q", string(buf[:n]), "y\n")
	}
}

func TestStartKeyReaderExitsWhenCallbackReturnsFalse(t *testing.T) {
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer unix.Close(p[0])
	defer unix.Close(p[1])

	got := make(chan byte, 4)
	stop, err := startKeyReader(p[0], func(b byte) bool {
		got <- b
		return b != 'q'
	})
	if err != nil {
		t.Fatalf("startKeyReader: %v", err)
	}

	if _, err := unix.Write(p[1], []byte{'q'}); err != nil {
		t.Fatalf("write q: %v", err)
	}
	select {
	case b := <-got:
		if b != 'q' {
			t.Fatalf("got byte %q, want %q", b, 'q')
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for q")
	}

	stop()

	if _, err := unix.Write(p[1], []byte("y\n")); err != nil {
		t.Fatalf("write y\\n: %v", err)
	}
	buf := make([]byte, 8)
	n, err := unix.Read(p[0], buf)
	if err != nil {
		t.Fatalf("read after q: %v", err)
	}
	if string(buf[:n]) != "y\n" {
		t.Fatalf("read %q after q, want %q", string(buf[:n]), "y\n")
	}
}

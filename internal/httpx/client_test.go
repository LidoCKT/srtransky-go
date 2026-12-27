package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFetchTextAbortsPromptly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(80 * time.Millisecond)
		cancel()
	}()
	started := time.Now()
	_, err := FetchText(ctx, srv.URL+"/slow.m3u8", FetchOptions{Retries: 3, Timeout: 10 * time.Second})
	if err == nil || !IsAborted(err) {
		t.Fatalf("expected abort, got %v", err)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatal("should abort promptly")
	}
}

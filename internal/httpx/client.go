package httpx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/net/proxy"

	"srtransky/internal/util"
)

// Result is an HTTP GET outcome. Status 0 means a network-level failure.
type Result struct {
	Status int
	Body   []byte
	Err    error
}

type Options struct {
	Timeout    time.Duration
	RangeProbe bool
	NoCache    bool
	Headers    map[string]string
	Proxy      *Proxy
	UseProxy   bool // when true, Proxy overrides the process-wide proxy (nil means direct)
}

type FetchError struct {
	Msg     string
	Gone    bool
	Status  int
	Aborted bool
}

func (e *FetchError) Error() string { return e.Msg }

var (
	mu          sync.RWMutex
	globalProxy *Proxy
	clients     = map[string]*http.Client{}
)

func SetProxy(p *Proxy) {
	mu.Lock()
	defer mu.Unlock()
	globalProxy = p
	clients = map[string]*http.Client{}
}

func GetProxy() *Proxy {
	mu.RLock()
	defer mu.RUnlock()
	return globalProxy
}

func proxyKey(p *Proxy) string {
	if p == nil {
		return ""
	}
	return p.Addr() + "|" + p.Username + "|" + p.Password
}

func clientFor(p *Proxy) (*http.Client, error) {
	key := proxyKey(p)
	mu.Lock()
	defer mu.Unlock()
	if c, ok := clients[key]; ok {
		return c, nil
	}
	transport := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     p == nil,
		MaxIdleConns:          64,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
	}
	if p != nil {
		var auth *proxy.Auth
		if p.HasAuth {
			auth = &proxy.Auth{User: p.Username, Password: p.Password}
		}
		dialer, err := proxy.SOCKS5("tcp", p.Addr(), auth, proxy.Direct)
		if err != nil {
			return nil, err
		}
		if cd, ok := dialer.(proxy.ContextDialer); ok {
			transport.DialContext = cd.DialContext
		} else {
			transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialer.Dial(network, addr)
			}
		}
		transport.ForceAttemptHTTP2 = false
	}
	c := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	clients[key] = c
	return c, nil
}

func resolveProxy(opts Options) *Proxy {
	if opts.UseProxy {
		return opts.Proxy
	}
	return GetProxy()
}

// DialContext dials through the process-wide SOCKS5 proxy when one is set.
func DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	p := GetProxy()
	if p == nil {
		d := net.Dialer{Timeout: 15 * time.Second}
		return d.DialContext(ctx, network, addr)
	}
	var auth *proxy.Auth
	if p.HasAuth {
		auth = &proxy.Auth{User: p.Username, Password: p.Password}
	}
	dialer, err := proxy.SOCKS5("tcp", p.Addr(), auth, proxy.Direct)
	if err != nil {
		return nil, err
	}
	if cd, ok := dialer.(proxy.ContextDialer); ok {
		return cd.DialContext(ctx, network, addr)
	}
	return dialer.Dial(network, addr)
}

// Get performs an HTTP GET. Network failures return Status 0 and Err set.
func Get(ctx context.Context, rawURL string, opts Options) Result {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Result{Status: 0, Err: err}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	p := resolveProxy(opts)
	client, err := clientFor(p)
	if err != nil {
		return Result{Status: 0, Err: err}
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Result{Status: 0, Err: err}
	}
	req.Header.Set("User-Agent", util.DefaultUA)
	req.Header.Set("Accept", "*/*")
	if opts.RangeProbe {
		req.Header.Set("Range", "bytes=0-0")
	}
	if opts.NoCache {
		req.Header.Set("Cache-Control", "no-cache")
		req.Header.Set("Pragma", "no-cache")
	}
	for k, v := range opts.Headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Result{Status: 0, Err: ctx.Err()}
		}
		return Result{Status: 0, Err: err}
	}
	defer resp.Body.Close()

	if opts.RangeProbe {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64))
		return Result{Status: resp.StatusCode}
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		if ctx.Err() != nil {
			return Result{Status: 0, Err: ctx.Err()}
		}
		return Result{Status: 0, Err: err}
	}
	return Result{Status: resp.StatusCode, Body: body}
}

type FetchOptions struct {
	Retries       int
	Timeout       time.Duration
	RetryInterval time.Duration
	MaxRetryDelay time.Duration
	Proxy         *Proxy
	UseProxy      bool
}

// FetchText downloads a URL as text with exponential backoff.
func FetchText(ctx context.Context, rawURL string, opts FetchOptions) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	retries := opts.Retries
	if retries <= 0 {
		retries = 5
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	retryInterval := opts.RetryInterval
	if retryInterval <= 0 {
		retryInterval = 3 * time.Second
	}
	maxRetryDelay := opts.MaxRetryDelay
	if maxRetryDelay <= 0 {
		maxRetryDelay = 20 * time.Second
	}

	last := ""
	for attempt := 1; attempt <= retries; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", &FetchError{Msg: err.Error(), Aborted: true}
		}
		r := Get(ctx, rawURL, Options{
			Timeout:  timeout,
			NoCache:  true,
			Proxy:    opts.Proxy,
			UseProxy: opts.UseProxy,
		})
		if err := ctx.Err(); err != nil {
			return "", &FetchError{Msg: err.Error(), Aborted: true}
		}
		if r.Status == 200 {
			return string(r.Body), nil
		}
		if util.GoneStatus(r.Status) {
			return "", &FetchError{Msg: fmt.Sprintf("HTTP %d", r.Status), Gone: true, Status: r.Status}
		}
		if r.Status != 0 {
			last = fmt.Sprintf("HTTP %d", r.Status)
		} else if r.Err != nil {
			last = r.Err.Error()
		} else {
			last = "network error"
		}
		if attempt < retries {
			// Cap the shift so huge retry counts cannot overflow to a zero delay.
			delay := maxRetryDelay
			if attempt-1 < 30 {
				if d := retryInterval * time.Duration(int64(1)<<uint(attempt-1)); d > 0 && d < maxRetryDelay {
					delay = d
				}
			}
			if err := Sleep(ctx, delay); err != nil {
				return "", &FetchError{Msg: err.Error(), Aborted: true}
			}
		}
	}
	return "", &FetchError{Msg: fmt.Sprintf("fetch failed after %d attempts: %s", retries, last)}
}

func Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func IsAborted(err error) bool {
	var fe *FetchError
	if errors.As(err, &fe) {
		return fe.Aborted
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

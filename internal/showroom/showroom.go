package showroom

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"srtransky/internal/httpx"
	"srtransky/internal/util"
)

const APIBase = "https://www.showroom-live.com"

type RoomStatus struct {
	IsLive        flexInt `json:"is_live"`
	RoomID        flexInt `json:"room_id"`
	BroadcastKey  string  `json:"broadcast_key"`
	BroadcastHost string  `json:"broadcast_host"`
}

type StreamingURL struct {
	Type    string  `json:"type"`
	URL     string  `json:"url"`
	Quality flexInt `json:"quality"`
}

type streamingResponse struct {
	StreamingURLList []StreamingURL `json:"streaming_url_list"`
}

type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		*f = 0
		return nil
	}
	if s == "true" {
		*f = 1
		return nil
	}
	if s == "false" {
		*f = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	n, err := strconv.Atoi(s)
	if err != nil {
		fv, ferr := strconv.ParseFloat(s, 64)
		if ferr != nil {
			return err
		}
		*f = flexInt(fv)
		return nil
	}
	*f = flexInt(n)
	return nil
}

type LiveResult struct {
	HLSURL string
	RoomID int
	Status RoomStatus
}

type TimeoutError struct {
	Msg string
}

func (e *TimeoutError) Error() string { return e.Msg }

func getJSON(ctx context.Context, rawURL string, dest any) error {
	r := httpx.Get(ctx, rawURL, httpx.Options{
		Timeout: 15 * time.Second,
		Headers: map[string]string{"Accept": "application/json"},
	})
	if r.Status != 200 {
		if r.Err != nil {
			return r.Err
		}
		return fmt.Errorf("HTTP %d for %s", r.Status, rawURL)
	}
	return json.Unmarshal(r.Body, dest)
}

func GetRoomStatus(ctx context.Context, roomURLKey string) (RoomStatus, error) {
	var status RoomStatus
	u := APIBase + "/api/room/status?room_url_key=" + url.QueryEscape(roomURLKey)
	err := getJSON(ctx, u, &status)
	return status, err
}

func GetStreamingURL(ctx context.Context, roomID int) ([]StreamingURL, error) {
	var resp streamingResponse
	u := fmt.Sprintf("%s/api/live/streaming_url?room_id=%d&abr_available=1", APIBase, roomID)
	err := getJSON(ctx, u, &resp)
	return resp.StreamingURLList, err
}

// SelectHLSURL prefers hls_all; otherwise the highest-quality hls entry.
func SelectHLSURL(list []StreamingURL) string {
	if len(list) == 0 {
		return ""
	}
	for _, u := range list {
		if u.Type == "hls_all" && u.URL != "" {
			return u.URL
		}
	}
	bestURL := ""
	bestQ := -1
	found := false
	for _, u := range list {
		if u.Type != "hls" || u.URL == "" {
			continue
		}
		q := int(u.Quality)
		if !found || q > bestQ {
			bestURL = u.URL
			bestQ = q
			found = true
		}
	}
	return bestURL
}

// RoomWatcher subscribes to a Showroom broadcast WebSocket.
type RoomWatcher struct {
	Host  string
	Key   string
	Log   func(string)
	Proxy *httpx.Proxy

	mu             sync.Mutex
	writeMu        sync.Mutex
	running        bool
	conn           *websocket.Conn
	reconnectDelay time.Duration
	cancel         context.CancelFunc
	done           chan struct{}

	OnOpen      func()
	OnLiveStart func()
	OnLiveStop  func()
	OnMessage   func(raw string, typ int)
	OnClose     func(code int, reason string)
	OnError     func(err error)
}

func NewRoomWatcher(host, key string, log func(string)) *RoomWatcher {
	if log == nil {
		log = func(string) {}
	}
	return &RoomWatcher{
		Host:           host,
		Key:            key,
		Log:            log,
		Proxy:          httpx.GetProxy(),
		reconnectDelay: time.Second,
	}
}

func (w *RoomWatcher) log(msg string) {
	if w.Log != nil {
		w.Log(msg)
	}
}

func (w *RoomWatcher) Start() {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return
	}
	w.running = true
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	w.done = make(chan struct{})
	w.mu.Unlock()
	go w.loop(ctx)
}

func (w *RoomWatcher) writeText(conn *websocket.Conn, msg string) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return conn.WriteMessage(websocket.TextMessage, []byte(msg))
}

func (w *RoomWatcher) Stop() {
	w.mu.Lock()
	w.running = false
	cancel := w.cancel
	conn := w.conn
	done := w.done
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = w.writeText(conn, "QUIT")
		_ = conn.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (w *RoomWatcher) loop(ctx context.Context) {
	defer close(w.done)
	for {
		w.mu.Lock()
		running := w.running
		w.mu.Unlock()
		if !running || ctx.Err() != nil {
			return
		}
		w.connectOnce(ctx)
		w.mu.Lock()
		running = w.running
		delay := w.reconnectDelay
		if w.reconnectDelay < 30*time.Second {
			w.reconnectDelay *= 2
			if w.reconnectDelay > 30*time.Second {
				w.reconnectDelay = 30 * time.Second
			}
		}
		w.mu.Unlock()
		if !running || ctx.Err() != nil {
			return
		}
		w.log(fmt.Sprintf("Reconnecting in %d ms...", delay.Milliseconds()))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (w *RoomWatcher) connectOnce(ctx context.Context) {
	rawURL := "wss://" + w.Host
	via := ""
	if w.Proxy != nil || httpx.GetProxy() != nil {
		via = " (via socks5)"
	}
	w.log("WebSocket connecting: " + rawURL + via)

	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
		NetDialContext:   httpx.DialContext,
		Proxy:            nil,
	}
	header := http.Header{}
	header.Set("User-Agent", util.DefaultUA)

	conn, _, err := dialer.DialContext(ctx, rawURL, header)
	if err != nil {
		if w.OnError != nil {
			w.OnError(err)
		} else {
			w.log("WebSocket error: " + err.Error())
		}
		return
	}

	w.mu.Lock()
	w.conn = conn
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		if w.conn == conn {
			w.conn = nil
		}
		w.mu.Unlock()
	}()

	w.log("WebSocket connected.")
	if err := w.writeText(conn, "SUB\t"+w.Key); err != nil {
		w.log("WebSocket send error: " + err.Error())
		_ = conn.Close()
		return
	}
	w.log("SEND: SUB\t" + w.Key)
	if w.OnOpen != nil {
		w.OnOpen()
	}

	w.mu.Lock()
	w.reconnectDelay = time.Second
	w.mu.Unlock()

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				_ = w.writeText(conn, "PING\tshowroom")
				w.log("SEND: PING\tshowroom")
			}
		}
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			code := 1006
			reason := ""
			if ce, ok := err.(*websocket.CloseError); ok {
				code = ce.Code
				reason = ce.Text
			}
			w.mu.Lock()
			running := w.running
			w.mu.Unlock()
			if running {
				w.log(fmt.Sprintf("WebSocket closed (code %d%s).", code, suffixReason(reason)))
			} else {
				w.log("WebSocket stopped.")
			}
			if w.OnClose != nil {
				w.OnClose(code, reason)
			}
			_ = conn.Close()
			return
		}
		text := string(data)
		w.log("RECV: " + text)
		if !strings.HasPrefix(text, "MSG") {
			continue
		}
		parts := strings.Split(text, "\t")
		if len(parts) < 3 {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(parts[2]), &payload); err != nil {
			continue
		}
		typ := 0
		hasType := false
		if v, ok := payload["t"]; ok {
			hasType = true
			switch n := v.(type) {
			case float64:
				typ = int(n)
			case json.Number:
				i, _ := n.Int64()
				typ = int(i)
			case string:
				typ, _ = strconv.Atoi(n)
			}
		}
		if w.OnMessage != nil {
			w.OnMessage(text, typ)
		}
		if hasType && typ == 101 {
			w.log("Live stopped (t=101).")
			if w.OnLiveStop != nil {
				w.OnLiveStop()
			}
		} else if hasType && typ == 104 {
			w.log("Live started (t=104).")
			if w.OnLiveStart != nil {
				w.OnLiveStart()
			}
		}
	}
}

func suffixReason(reason string) string {
	if reason == "" {
		return ""
	}
	return ", " + reason
}

// WaitForLive resolves a live HLS URL, waiting for the room to go live if needed.
func WaitForLive(ctx context.Context, roomURLKey string, timeout time.Duration, log func(string)) (LiveResult, error) {
	if log == nil {
		log = func(string) {}
	}
	status, err := GetRoomStatus(ctx, roomURLKey)
	if err != nil {
		return LiveResult{}, err
	}
	log(fmt.Sprintf("Room status: is_live=%d, room_id=%d, broadcast_host=%s",
		int(status.IsLive), int(status.RoomID), status.BroadcastHost))

	if int(status.IsLive) != 0 {
		list, err := GetStreamingURL(ctx, int(status.RoomID))
		if err != nil {
			return LiveResult{}, err
		}
		hls := SelectHLSURL(list)
		if hls == "" {
			return LiveResult{}, fmt.Errorf("room is live but no HLS URL available")
		}
		return LiveResult{HLSURL: hls, RoomID: int(status.RoomID), Status: status}, nil
	}

	log("Room is offline; waiting for the live to start...")
	waitCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	resultCh := make(chan LiveResult, 1)
	errCh := make(chan error, 1)
	watcher := NewRoomWatcher(status.BroadcastHost, status.BroadcastKey, log)
	watcher.OnLiveStart = func() {
		list, err := GetStreamingURL(waitCtx, int(status.RoomID))
		if err != nil {
			select {
			case errCh <- err:
			default:
			}
			return
		}
		hls := SelectHLSURL(list)
		if hls == "" {
			select {
			case errCh <- fmt.Errorf("live started but no HLS URL available"):
			default:
			}
			return
		}
		select {
		case resultCh <- LiveResult{HLSURL: hls, RoomID: int(status.RoomID), Status: status}:
		default:
		}
	}
	watcher.Start()
	defer watcher.Stop()

	select {
	case res := <-resultCh:
		return res, nil
	case err := <-errCh:
		return LiveResult{}, err
	case <-waitCtx.Done():
		if timeout > 0 && waitCtx.Err() == context.DeadlineExceeded {
			return LiveResult{}, &TimeoutError{Msg: fmt.Sprintf("timed out after %ds waiting for the live to start", int(timeout.Seconds()))}
		}
		return LiveResult{}, waitCtx.Err()
	}
}

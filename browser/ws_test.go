package browser

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MinatoAka/myhttp"
	"github.com/coder/websocket"
)

func newWSServer(t *testing.T, handler func(r *http.Request, c *websocket.Conn)) (*httptest.Server, string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"ticker"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		handler(r, c)
	}))
	t.Cleanup(server.Close)
	return server, "ws" + strings.TrimPrefix(server.URL, "http")
}

func TestWSDialRejectsScheme(t *testing.T) {
	_, err := NewWSDialer(nil).Dial(context.Background(), "http://example.com")
	if !errors.Is(err, ErrWSScheme) {
		t.Fatalf("err = %v, mau ErrWSScheme", err)
	}
}

func TestWSEcho(t *testing.T) {
	_, wsURL := newWSServer(t, func(r *http.Request, c *websocket.Conn) {
		ctx := r.Context()
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if err := c.Write(ctx, typ, data); err != nil {
				return
			}
		}
	})

	conn, err := NewWSDialer(nil).Dial(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := conn.Write(ctx, WSText, []byte("halo")); err != nil {
		t.Fatalf("Write text: %v", err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("Read text: %v", err)
	}
	if typ != WSText || string(data) != "halo" {
		t.Errorf("echo text = (%v, %q)", typ, data)
	}

	if err := conn.Write(ctx, WSBinary, []byte{0, 1, 2}); err != nil {
		t.Fatalf("Write binary: %v", err)
	}
	typ, data, err = conn.Read(ctx)
	if err != nil {
		t.Fatalf("Read binary: %v", err)
	}
	if typ != WSBinary || len(data) != 3 || data[2] != 2 {
		t.Errorf("echo binary = (%v, %v)", typ, data)
	}

	// Ping butuh Read berjalan bersamaan: pong diproses oleh reader.
	readDone := make(chan error, 1)
	go func() {
		_, _, err := conn.Read(ctx)
		readDone <- err
	}()
	if err := conn.Ping(ctx); err != nil {
		t.Errorf("Ping: %v", err)
	}
	if err := conn.Write(ctx, WSText, []byte("bangunkan")); err != nil {
		t.Fatalf("Write pembangun: %v", err)
	}
	select {
	case err := <-readDone:
		if err != nil {
			t.Errorf("Read pembangun: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Read tidak selesai")
	}
}

func TestWSHeaderAndSubprotocol(t *testing.T) {
	headerCh := make(chan string, 1)
	uaCh := make(chan string, 1)
	_, wsURL := newWSServer(t, func(r *http.Request, c *websocket.Conn) {
		headerCh <- r.Header.Get("X-Token")
		uaCh <- r.Header.Get("User-Agent")
		ctx := context.Background()
		c.Write(ctx, websocket.MessageText, []byte(c.Subprotocol()))
	})

	client := myhttp.New(myhttp.WithUserAgent("ws-core/1.0"))
	dialer := NewWSDialer(client,
		WithWSHeader(http.Header{"X-Token": {"rahasia"}}),
		WithWSSubprotocols("ticker"),
	)
	conn, err := dialer.Dial(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.CloseNow()

	if got := <-headerCh; got != "rahasia" {
		t.Errorf("X-Token = %q", got)
	}
	if got := <-uaCh; got != "ws-core/1.0" {
		t.Errorf("UA = %q, transport core tidak dipakai", got)
	}
	if got := conn.Subprotocol(); got != "ticker" {
		t.Errorf("subprotocol = %q, mau ticker", got)
	}
}

func TestWSReadLimit(t *testing.T) {
	_, wsURL := newWSServer(t, func(r *http.Request, c *websocket.Conn) {
		c.Write(r.Context(), websocket.MessageText, []byte(strings.Repeat("a", 2048)))
		<-r.Context().Done()
	})

	conn, err := NewWSDialer(nil, WithWSReadLimit(16)).Dial(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("pesan melebihi ReadLimit harus error")
	}
}

func TestWSCloseCode(t *testing.T) {
	statusCh := make(chan websocket.StatusCode, 1)
	_, wsURL := newWSServer(t, func(r *http.Request, c *websocket.Conn) {
		_, _, err := c.Read(r.Context())
		statusCh <- websocket.CloseStatus(err)
		c.Close(websocket.StatusNormalClosure, "")
	})

	conn, err := NewWSDialer(nil).Dial(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- conn.Close(4001, "selesai") }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close: %v", err)
		}
	case <-time.After(3 * time.Second):
		conn.CloseNow()
		t.Fatal("Close menggantung")
	}

	select {
	case status := <-statusCh:
		if status != websocket.StatusCode(4001) {
			t.Errorf("close code = %d, mau 4001", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server tidak menerima close frame")
	}
}

func TestWSCloseNow(t *testing.T) {
	_, wsURL := newWSServer(t, func(r *http.Request, c *websocket.Conn) {
		<-r.Context().Done()
	})
	conn, err := NewWSDialer(nil).Dial(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}

	done := make(chan struct{})
	go func() {
		conn.CloseNow()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("CloseNow menggantung")
	}
}

func TestWSDialerNilClient(t *testing.T) {
	d := NewWSDialer(nil)
	if d.client != nil {
		t.Error("client nil harus dipertahankan nil (pakai http.DefaultClient)")
	}
}

func TestWSBackoffDelay(t *testing.T) {
	b := WSBackoff{Min: time.Second, Max: 5 * time.Second, Multiplier: 2}
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{1, time.Second},
		{2, 2 * time.Second},
		{3, 4 * time.Second},
		{4, 5 * time.Second},
		{10, 5 * time.Second},
	}
	for _, tc := range cases {
		if got := b.delay(tc.attempt); got != tc.want {
			t.Errorf("delay(%d) = %v, mau %v", tc.attempt, got, tc.want)
		}
	}
}

func TestWSRunReconnect(t *testing.T) {
	var connections atomic.Int32
	_, wsURL := newWSServer(t, func(r *http.Request, c *websocket.Conn) {
		connections.Add(1)
		<-r.Context().Done()
	})

	var calls atomic.Int32
	handler := func(ctx context.Context, conn *WSConn) error {
		if calls.Add(1) == 1 {
			return errors.New("putus")
		}
		return ErrWSStop
	}

	err := NewWSDialer(nil).Run(context.Background(), wsURL, WSRunConfig{
		Backoff: WSBackoff{Min: time.Millisecond, Max: 5 * time.Millisecond},
	}, handler)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls.Load() != 2 {
		t.Errorf("handler dipanggil %d kali, mau 2", calls.Load())
	}
	if connections.Load() < 2 {
		t.Errorf("koneksi = %d, mau >= 2", connections.Load())
	}
}

func TestWSRunContextCancel(t *testing.T) {
	_, wsURL := newWSServer(t, func(r *http.Request, c *websocket.Conn) {
		<-r.Context().Done()
	})

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)

	handler := func(ctx context.Context, conn *WSConn) error {
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return err
			}
		}
	}

	err := NewWSDialer(nil).Run(ctx, wsURL, WSRunConfig{}, handler)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, mau context.Canceled", err)
	}
}

func TestWSRunPingFailureReconnects(t *testing.T) {
	var connections atomic.Int32
	_, wsURL := newWSServer(t, func(r *http.Request, c *websocket.Conn) {
		connections.Add(1)
		// Sengaja tidak membaca: ping dari client tidak akan dijawab.
		<-r.Context().Done()
	})

	var calls atomic.Int32
	handler := func(ctx context.Context, conn *WSConn) error {
		if calls.Add(1) > 1 {
			return ErrWSStop
		}
		_, _, err := conn.Read(ctx)
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := NewWSDialer(nil).Run(ctx, wsURL, WSRunConfig{
		Backoff:      WSBackoff{Min: time.Millisecond, Max: 5 * time.Millisecond},
		PingInterval: 20 * time.Millisecond,
		PingTimeout:  20 * time.Millisecond,
	}, handler)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls.Load() != 2 {
		t.Errorf("handler dipanggil %d kali, mau 2", calls.Load())
	}
	if connections.Load() < 2 {
		t.Errorf("koneksi = %d, mau >= 2", connections.Load())
	}
}

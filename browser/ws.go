package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/MinatoAka/myhttp"
	"github.com/coder/websocket"
)

// WSMessageType — jenis frame WebSocket.
type WSMessageType int

const (
	WSText WSMessageType = iota
	WSBinary
)

const (
	defaultWSReadLimit        = 1 << 20 // 1 MiB
	defaultWSHandshakeTimeout = 15 * time.Second
)

// WSDialer — dialer WebSocket client. Handshake memakai transport dari
// myhttp.Client (DoH, proxy, TLS) lewat HTTPClient().
type WSDialer struct {
	client           *myhttp.Client
	header           http.Header
	subprotocols     []string
	compression      bool
	readLimit        int64
	handshakeTimeout time.Duration
	origin           string
}

// WSOption — konfigurasi WSDialer.
type WSOption func(*WSDialer)

// NewWSDialer — buat dialer. client nil berarti http.DefaultClient.
func NewWSDialer(client *myhttp.Client, opts ...WSOption) *WSDialer {
	d := &WSDialer{
		client:           client,
		readLimit:        defaultWSReadLimit,
		handshakeTimeout: defaultWSHandshakeTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(d)
		}
	}
	return d
}

// WithWSHeader — header tambahan untuk handshake. Header di-clone dan tidak
// pernah di-log oleh library.
func WithWSHeader(h http.Header) WSOption {
	return func(d *WSDialer) {
		if h != nil {
			d.header = h.Clone()
		}
	}
}

// WithWSSubprotocols — subprotocol yang ditawarkan saat handshake.
func WithWSSubprotocols(s ...string) WSOption {
	return func(d *WSDialer) {
		d.subprotocols = append([]string(nil), s...)
	}
}

// WithWSCompression — aktifkan permessage-deflate tanpa context takeover.
func WithWSCompression(enable bool) WSOption {
	return func(d *WSDialer) { d.compression = enable }
}

// WithWSReadLimit — batas ukuran pesan masuk. Default 1 MiB.
func WithWSReadLimit(n int64) WSOption {
	return func(d *WSDialer) {
		if n > 0 {
			d.readLimit = n
		}
	}
}

// WithWSHandshakeTimeout — batas waktu handshake. Default 15 detik.
func WithWSHandshakeTimeout(t time.Duration) WSOption {
	return func(d *WSDialer) {
		if t > 0 {
			d.handshakeTimeout = t
		}
	}
}

// WithWSOrigin — set header Origin saat handshake.
func WithWSOrigin(origin string) WSOption {
	return func(d *WSDialer) { d.origin = origin }
}

// Dial — buka koneksi WebSocket. Hanya scheme ws dan wss yang diterima.
func (d *WSDialer) Dial(ctx context.Context, rawURL string) (*WSConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("browser: URL websocket tidak valid: %w", err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return nil, fmt.Errorf("%w: %q", ErrWSScheme, u.Scheme)
	}

	hc := http.DefaultClient
	if d.client != nil {
		if c := d.client.HTTPClient(); c != nil {
			hc = c
		}
	}
	// Salin supaya timeout client HTTP tidak memutus koneksi yang sudah terbuka.
	clone := *hc
	clone.Timeout = 0
	hc = &clone

	header := d.header.Clone()
	if header == nil {
		header = make(http.Header)
	}
	if d.origin != "" {
		header.Set("Origin", d.origin)
	}

	opts := &websocket.DialOptions{
		HTTPClient:   hc,
		HTTPHeader:   header,
		Subprotocols: append([]string(nil), d.subprotocols...),
	}
	if d.compression {
		opts.CompressionMode = websocket.CompressionNoContextTakeover
	}

	dialCtx := ctx
	if d.handshakeTimeout > 0 {
		var cancel context.CancelFunc
		dialCtx, cancel = context.WithTimeout(ctx, d.handshakeTimeout)
		defer cancel()
	}

	conn, resp, err := websocket.Dial(dialCtx, rawURL, opts)
	if err != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return nil, fmt.Errorf("browser: dial websocket: %w", err)
	}
	if d.readLimit > 0 {
		conn.SetReadLimit(d.readLimit)
	}
	return &WSConn{conn: conn}, nil
}

// WSConn — wrapper koneksi WebSocket.
type WSConn struct {
	conn *websocket.Conn
}

// Read — baca satu pesan. Payload dikembalikan sebagai slice baru.
func (c *WSConn) Read(ctx context.Context) (WSMessageType, []byte, error) {
	typ, data, err := c.conn.Read(ctx)
	if err != nil {
		return WSText, nil, err
	}
	// Salin supaya pemanggil tidak bergantung pada masa hidup buffer internal.
	data = append([]byte(nil), data...)
	switch typ {
	case websocket.MessageBinary:
		return WSBinary, data, nil
	default:
		return WSText, data, nil
	}
}

// Write — kirim satu pesan. Aman bersamaan dengan Read/Ping, tapi tidak
// bersamaan dengan Write lain.
func (c *WSConn) Write(ctx context.Context, typ WSMessageType, data []byte) error {
	mt := websocket.MessageText
	if typ == WSBinary {
		mt = websocket.MessageBinary
	}
	return c.conn.Write(ctx, mt, data)
}

// Ping — kirim ping dan tunggu pong.
func (c *WSConn) Ping(ctx context.Context) error {
	return c.conn.Ping(ctx)
}

// Close — kirim close frame dengan code dan reason.
func (c *WSConn) Close(code int, reason string) error {
	return c.conn.Close(websocket.StatusCode(code), reason)
}

// CloseNow — putus koneksi tanpa handshake close.
func (c *WSConn) CloseNow() error {
	return c.conn.CloseNow()
}

// Subprotocol — subprotocol hasil negosiasi.
func (c *WSConn) Subprotocol() string {
	return c.conn.Subprotocol()
}

// SetReadLimit — ubah batas ukuran pesan masuk.
func (c *WSConn) SetReadLimit(n int64) {
	c.conn.SetReadLimit(n)
}

package myhttp

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Client — wrapper http.Client dengan retry & rate limit
type Client struct {
	http *http.Client
}

// New — bikin client baru dengan options
func New(opts ...Option) *Client {
	// Default config
	cfg := options{
		retries:       3,
		retryBaseWait: 1 * time.Second,
		timeout:       15 * time.Second,
		userAgent:     "myhttp/1.0",
		retryPOST:     false, // Default aman: POST tidak di-retry
	}

	// Apply options
	for _, opt := range opts {
		opt(&cfg)
	}

	// Tentukan base transport: Pakai custom DNS jika diaktifkan, jika tidak pakai Default
	baseTransport := newBaseTransport(cfg)

	// Build RoundTripper chain:
	// base (DNS or Default) → retry → ratelimit → ua
	var transport http.RoundTripper = baseTransport

	if cfg.retries > 0 {
		transport = &retryTransport{
			base:      transport,
			retries:   cfg.retries,
			wait:      cfg.retryBaseWait,
			retryPOST: cfg.retryPOST, // Teruskan ke transport
		}
	}

	if cfg.rateLimit > 0 {
		transport = newRateLimitTransport(transport, cfg.rateLimit)
	}

	// Wrap untuk inject User-Agent otomatis
	transport = &uaTransport{base: transport, userAgent: cfg.userAgent}

	return &Client{
		http: &http.Client{
			Transport:     transport,
			Timeout:       cfg.timeout,
			Jar:           cfg.jar,
			CheckRedirect: cfg.checkRedirect,
		},
	}
}

// HTTPClient mengembalikan salinan http.Client internal. Transport, Jar, dan
// CheckRedirect ikut terbawa; mengubah salinan tidak memengaruhi Client asli.
// Transport tetap dipakai bersama, jadi koneksi idle tetap satu pool.
// Accessor ini dipakai modul browser untuk handshake WebSocket lewat transport
// yang sama (DoH, proxy, TLS, cookie jar, dan kebijakan redirect).
func (c *Client) HTTPClient() *http.Client {
	if c == nil || c.http == nil {
		return nil
	}
	clone := *c.http
	return &clone
}

// newBaseTransport — bikin base RoundTripper sesuai config.
func newBaseTransport(cfg options) http.RoundTripper {
	if cfg.dnsURL != "" {
		tr := newDNSTransport(cfg.dnsURL, cfg.dnsFallback)
		if cfg.attemptTimeout > 0 {
			tr.ResponseHeaderTimeout = cfg.attemptTimeout
		}
		return tr
	}

	if cfg.attemptTimeout <= 0 {
		return http.DefaultTransport
	}

	// Jangan ubah http.DefaultTransport global: clone dulu.
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		clone := tr.Clone()
		clone.ResponseHeaderTimeout = cfg.attemptTimeout
		return clone
	}
	return http.DefaultTransport
}

// uaTransport — inject User-Agent
type uaTransport struct {
	base      http.RoundTripper
	userAgent string
}

func (t *uaTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	if r.Header == nil {
		r.Header = make(http.Header)
	}
	if r.Header.Get("User-Agent") == "" {
		r.Header.Set("User-Agent", t.userAgent)
	}
	return t.base.RoundTrip(r)
}

func (t *uaTransport) CloseIdleConnections() {
	closeIdleConnections(t.base)
}

// closeIdler — RoundTripper yang mendukung penutupan koneksi idle.
type closeIdler interface {
	CloseIdleConnections()
}

// closeIdleConnections meneruskan CloseIdleConnections ke transport di bawahnya.
func closeIdleConnections(rt http.RoundTripper) {
	if c, ok := rt.(closeIdler); ok {
		c.CloseIdleConnections()
	}
}

// Get — shortcut untuk GET request tanpa context.
func (c *Client) Get(url string) (*http.Response, error) {
	return c.GetContext(context.Background(), url)
}

// GetContext — shortcut GET yang bisa dibatalkan lewat context.
func (c *Client) GetContext(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("bikin request: %w", err)
	}
	return c.http.Do(req)
}

// Do — raw request
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	return c.http.Do(req)
}

// CloseIdleConnections — tutup semua koneksi idle milik client.
func (c *Client) CloseIdleConnections() {
	c.http.CloseIdleConnections()
}

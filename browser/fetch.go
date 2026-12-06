package browser

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"

	"github.com/MinatoAka/myhttp"
	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html/charset"
)

const defaultMaxBody = 5 << 20 // 5 MiB

// Browser — HTTP client dengan profile, session, dan batas body.
type Browser struct {
	client  *myhttp.Client
	profile Profile
	session *Session
	maxBody int64
}

// Option — konfigurasi Browser.
type Option func(*Browser)

// New — buat Browser. Default: ChromeDesktop, session baru, body maksimal 5 MiB.
func New(opts ...Option) *Browser {
	b := &Browser{
		profile: ChromeDesktop,
		session: NewSession(),
		maxBody: defaultMaxBody,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	if b.session == nil {
		b.session = NewSession()
	}
	if b.client == nil {
		b.client = myhttp.New(myhttp.WithCookieJar(b.session.Jar()))
	}
	return b
}

// WithProfile — pakai profile header tertentu.
func WithProfile(p Profile) Option {
	return func(b *Browser) { b.profile = p }
}

// WithSession — pakai session yang sudah ada.
func WithSession(s *Session) Option {
	return func(b *Browser) {
		if s != nil {
			b.session = s
		}
	}
}

// WithClient — pakai myhttp.Client yang sudah dikonfigurasi (mis. DoH).
// Client ini yang menentukan transport dan cookie jar; session tetap mengisi
// header. Kalau butuh jar dari session, set sendiri di client tersebut.
func WithClient(c *myhttp.Client) Option {
	return func(b *Browser) {
		if c != nil {
			b.client = c
		}
	}
}

// WithMaxBody — batas ukuran body per response. Nilai <= 0 memakai default 5 MiB.
func WithMaxBody(n int64) Option {
	return func(b *Browser) {
		if n > 0 {
			b.maxBody = n
		}
	}
}

// Clone — salin Browser dengan profile, session, dan client yang sama, lalu
// terapkan opsi tambahan. Transport tidak di-clone; koneksi idle tetap dipakai
// bersama.
func (b *Browser) Clone(opts ...Option) *Browser {
	if b == nil {
		return New(opts...)
	}
	c := &Browser{
		client:  b.client,
		profile: b.profile,
		session: b.session,
		maxBody: b.maxBody,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Document — hasil fetch.
type Document struct {
	URL    *url.URL
	Status int
	Header http.Header
	HTML   string

	browser *Browser

	once     sync.Once
	query    *goquery.Document
	parseErr error
}

// Get — fetch URL dan kembalikan Document. Status non-2xx tetap dikembalikan;
// pemanggil yang memutuskan apakah status itu error.
func (b *Browser) Get(ctx context.Context, rawURL string) (*Document, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("browser: bikin request: %w", err)
	}
	return b.do(req)
}

// do — jalur request internal yang dipakai Get dan Form.Submit.
func (b *Browser) do(req *http.Request) (*Document, error) {
	if b == nil || b.client == nil {
		return nil, fmt.Errorf("browser: browser belum dikonfigurasi")
	}
	b.profile.Apply(req)
	b.session.applyHeaders(req)

	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("browser: request gagal: %w", err)
	}
	defer resp.Body.Close()

	limit := b.maxBody
	if limit <= 0 {
		limit = defaultMaxBody
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("browser: baca body: %w", err)
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%w: batas %d byte", ErrBodyTooLarge, limit)
	}

	utf8Body := decodeCharset(raw, resp.Header.Get("Content-Type"))

	finalURL := resp.Request.URL
	if finalURL == nil {
		finalURL = req.URL
	}
	var savedURL *url.URL
	if finalURL != nil {
		u := *finalURL
		savedURL = &u
	}

	return &Document{
		URL:     savedURL,
		Status:  resp.StatusCode,
		Header:  resp.Header.Clone(),
		HTML:    string(utf8Body),
		browser: b,
	}, nil
}

// Close — tutup koneksi idle milik client.
func (b *Browser) Close() {
	if b != nil && b.client != nil {
		b.client.CloseIdleConnections()
	}
}

// decodeCharset mengubah body ke UTF-8. Kalau charset tidak dikenal, body
// dipakai apa adanya supaya satu header aneh tidak menggagalkan fetch.
func decodeCharset(raw []byte, contentType string) []byte {
	r, err := charset.NewReader(bytes.NewReader(raw), contentType)
	if err != nil {
		return raw
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return raw
	}
	return out
}

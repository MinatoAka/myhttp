package myhttp

import (
	"net/http"
	"time"
)

// options — struct internal untuk menyimpan config
type options struct {
	retries        int
	retryBaseWait  time.Duration
	rateLimit      int // request per detik (0 = unlimited)
	timeout        time.Duration
	attemptTimeout time.Duration // batas tunggu response header per attempt
	userAgent      string
	dnsURL         string // URL untuk custom DNS resolution
	dnsFallback    bool   // Izinkan fallback ke resolver sistem kalau DoH gagal
	retryPOST      bool   // Izinkan retry untuk method POST (default: false)
	jar            http.CookieJar
	checkRedirect  func(req *http.Request, via []*http.Request) error
}

// Option — tipe fungsi yang memodifikasi options
type Option func(*options)

// WithRetry — konfigurasi retry
func WithRetry(maxRetries int, baseWait time.Duration) Option {
	return func(o *options) {
		o.retries = maxRetries
		o.retryBaseWait = baseWait
	}
}

// WithRateLimit — batasi request per detik
func WithRateLimit(reqPerSec int) Option {
	return func(o *options) {
		o.rateLimit = reqPerSec
	}
}

// WithTimeout — timeout untuk seluruh pemanggilan (termasuk semua retry).
func WithTimeout(d time.Duration) Option {
	return func(o *options) {
		o.timeout = d
	}
}

// WithAttemptTimeout — batas waktu menunggu response header untuk tiap attempt.
// Berguna supaya satu attempt yang hang tidak menghabiskan seluruh budget retry.
// Timeout keseluruhan tetap diatur oleh WithTimeout. Nilai 0 berarti tanpa batas.
func WithAttemptTimeout(d time.Duration) Option {
	return func(o *options) {
		o.attemptTimeout = d
	}
}

// WithUserAgent — set User-Agent
func WithUserAgent(ua string) Option {
	return func(o *options) {
		o.userAgent = ua
	}
}

// WithDNS — Aktifkan custom DNS resolution via DNS over HTTPS (DoH).
// String kosong memakai Quad9.
func WithDNS(dnsURL string) Option {
	return func(o *options) {
		if dnsURL == "" {
			o.dnsURL = "https://dns.quad9.net/dns-query"
		} else {
			o.dnsURL = dnsURL
		}
	}
}

// WithDNSFallback — Izinkan fallback ke resolver sistem bila DoH gagal.
// Default: false, supaya kegagalan DoH tidak diam-diam turun ke DNS plaintext.
func WithDNSFallback(enable bool) Option {
	return func(o *options) {
		o.dnsFallback = enable
	}
}

// WithRetryPOST — Aktifkan retry untuk request POST.
// Default: false (Aman, mencegah duplikasi order pada bot trading).
func WithRetryPOST(enable bool) Option {
	return func(o *options) {
		o.retryPOST = enable
	}
}

// WithCookieJar — pakai cookie jar untuk menyimpan dan mengirim cookie.
// Default nil: cookie tidak disimpan (perilaku sama seperti versi sebelumnya).
func WithCookieJar(jar http.CookieJar) Option {
	return func(o *options) {
		o.jar = jar
	}
}

// WithCheckRedirect — atur kebijakan redirect. Dipanggil sebelum mengikuti
// redirect; mengembalikan error berarti redirect dibatalkan dan response
// terakhir dikembalikan bersama error tersebut.
// Default nil: pakai kebijakan bawaan net/http (maksimal 10 redirect).
func WithCheckRedirect(fn func(req *http.Request, via []*http.Request) error) Option {
	return func(o *options) {
		o.checkRedirect = fn
	}
}

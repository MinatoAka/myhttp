package myhttp

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// roundTripFunc — helper agar RoundTripper bisa dibuat dari func.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// countingReadCloser — body yang mencatat kalau ada yang membacanya.
type countingReadCloser struct{ reads int }

func (c *countingReadCloser) Read(p []byte) (int, error) {
	c.reads++
	return 0, io.EOF
}

func (c *countingReadCloser) Close() error { return nil }

// TestNonRetryableBodyNotBuffered — POST tanpa retry tidak boleh membaca body
// (supaya upload besar tidak masuk RAM dan body streaming tetap streaming).
func TestNonRetryableBodyNotBuffered(t *testing.T) {
	rt := &retryTransport{
		base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("ok")),
			}, nil
		}),
		retries:   3,
		retryPOST: false,
	}

	body := &countingReadCloser{}
	req, err := http.NewRequest(http.MethodPost, "http://example.com", nil)
	if err != nil {
		t.Fatalf("bikin request: %v", err)
	}
	req.Body = body

	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip gagal: %v", err)
	}
	defer resp.Body.Close()

	if body.reads != 0 {
		t.Errorf("body dibaca %d kali padahal retry POST nonaktif", body.reads)
	}
}

// TestRetryOn429 — 429 harus di-retry, bukan dianggap gagal final
func TestRetryOn429(t *testing.T) {
	var attempts int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := New(WithRetry(3, 10*time.Millisecond))
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("harusnya sukses setelah retry 429, err: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		t.Errorf("status = %d, mau 200", resp.StatusCode)
	}
	if attempts != 3 {
		t.Errorf("attempts = %d, mau 3", attempts)
	}
}

// TestRetryAfterSeconds — header Retry-After harus mengalahkan backoff
func TestRetryAfterSeconds(t *testing.T) {
	var attempts int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// baseWait kecil: kalau Retry-After diabaikan, jeda cuma ~10ms
	client := New(
		WithRetry(3, 10*time.Millisecond),
		WithTimeout(10*time.Second),
	)

	start := time.Now()
	resp, err := client.Get(server.URL)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("harusnya sukses, err: %v", err)
	}
	defer resp.Body.Close()

	if elapsed < 900*time.Millisecond {
		t.Errorf("Retry-After diabaikan: %v (harusnya ≥1s)", elapsed)
	}
	if attempts != 2 {
		t.Errorf("attempts = %d, mau 2", attempts)
	}
}

// TestNoRetryOn4xx — 4xx selain 429 tidak boleh di-retry
func TestNoRetryOn4xx(t *testing.T) {
	for _, code := range []int{400, 401, 403, 404, 422} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var attempts int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&attempts, 1)
				w.WriteHeader(code)
			}))
			defer server.Close()

			client := New(WithRetry(3, 10*time.Millisecond))
			resp, err := client.Get(server.URL)
			if err != nil {
				t.Fatalf("4xx harusnya langsung balik, bukan error: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != code {
				t.Errorf("status = %d, mau %d", resp.StatusCode, code)
			}
			if attempts != 1 {
				t.Errorf("attempts = %d, mau 1 (4xx tidak boleh di-retry)", attempts)
			}
		})
	}
}

// TestRandomJitterBounds — jitter harus selalu di rentang [0, 500ms)
func TestRandomJitterBounds(t *testing.T) {
	for i := 0; i < 1000; i++ {
		d := randomJitter()
		if d < 0 || d >= maxJitter {
			t.Fatalf("randomJitter() = %v, mau 0 <= d < %v", d, maxJitter)
		}
	}
}

// TestRetryErrorType — kegagalan setelah retry harus jadi *RetryError.
func TestRetryErrorType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := New(WithRetry(1, 10*time.Millisecond), WithTimeout(5*time.Second))
	_, err := client.Get(server.URL)
	if err == nil {
		t.Fatal("harusnya error")
	}

	var retryErr *RetryError
	if !errors.As(err, &retryErr) {
		t.Fatalf("error = %T (%v), mau *RetryError", err, err)
	}
	if retryErr.Attempts != 2 {
		t.Errorf("Attempts = %d, mau 2", retryErr.Attempts)
	}
	if retryErr.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("StatusCode = %d, mau 503", retryErr.StatusCode)
	}
	if !strings.Contains(err.Error(), "HTTP 503") {
		t.Errorf("Error() = %q, mau menyebut HTTP 503", err.Error())
	}
}

// TestRetryErrorNetwork — kegagalan network: StatusCode 0, Attempts tetap terisi.
func TestRetryErrorNetwork(t *testing.T) {
	// WithRetry(0, ...) mematikan layer retry sepenuhnya, jadi pakai 1 retry.
	client := New(WithRetry(1, 10*time.Millisecond), WithTimeout(2*time.Second))
	_, err := client.Get("http://127.0.0.1:1")
	if err == nil {
		t.Fatal("harusnya error")
	}

	var retryErr *RetryError
	if !errors.As(err, &retryErr) {
		t.Fatalf("error = %T (%v), mau *RetryError", err, err)
	}
	if retryErr.StatusCode != 0 {
		t.Errorf("StatusCode = %d, mau 0", retryErr.StatusCode)
	}
	if retryErr.Attempts != 2 {
		t.Errorf("Attempts = %d, mau 2 (1 percobaan + 1 retry)", retryErr.Attempts)
	}
}

// TestNextDelay — Retry-After dihormati tanpa cap, backoff lokal tetap di-cap.
func TestNextDelay(t *testing.T) {
	tests := []struct {
		name       string
		wait       time.Duration
		retryAfter time.Duration
		jitter     time.Duration
		wantDelay  time.Duration
		wantWait   time.Duration
	}{
		{"retry-after tanpa cap", time.Second, 5 * time.Minute, 300 * time.Millisecond, 5 * time.Minute, time.Second},
		{"backoff normal", time.Second, 0, 200 * time.Millisecond, 1200 * time.Millisecond, 2 * time.Second},
		{"backoff di-cap", 45 * time.Second, 0, 0, 45 * time.Second, maxRetryWait},
		{"delay di-cap", maxRetryWait, 0, 500 * time.Millisecond, maxRetryWait, maxRetryWait},
		{"wait besar tidak overflow", 24 * time.Hour, 0, 0, maxRetryWait, maxRetryWait},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			delay, nextWait := nextDelay(tc.wait, tc.retryAfter, tc.jitter)
			if delay != tc.wantDelay {
				t.Errorf("delay = %v, mau %v", delay, tc.wantDelay)
			}
			if nextWait != tc.wantWait {
				t.Errorf("nextWait = %v, mau %v", nextWait, tc.wantWait)
			}
		})
	}
}

// TestParseRetryAfter — unit test parser header
func TestParseRetryAfter(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want time.Duration
	}{
		{"kosong", "", 0},
		{"detik", "5", 5 * time.Second},
		{"detik nol", "0", 0},
		{"negatif", "-3", 0},
		{"sampah", "abc", 0},
		{"tanggal lewat", "Wed, 21 Oct 2015 07:28:00 GMT", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseRetryAfter(c.in); got != c.want {
				t.Errorf("parseRetryAfter(%q) = %v, mau %v", c.in, got, c.want)
			}
		})
	}

	// HTTP-date di masa depan
	future := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(future); got < 25*time.Second || got > 31*time.Second {
		t.Errorf("parseRetryAfter(future) = %v, mau ~30s", got)
	}
}

package myhttp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxRetryWait — batas atas backoff eksponensial lokal.
// Retry-After dari server tidak dibatasi oleh nilai ini.
const maxRetryWait = 60 * time.Second

// maxJitter — batas atas jitter acak yang ditambahkan ke backoff.
const maxJitter = 500 * time.Millisecond

// randomJitter mengembalikan jeda acak pada rentang [0, maxJitter).
func randomJitter() time.Duration {
	return time.Duration(rand.Int63n(int64(maxJitter)))
}

// nextDelay menghitung jeda sebelum attempt berikutnya beserta nilai backoff
// berikutnya. Retry-After dari server dihormati apa adanya (tanpa cap);
// backoff lokal tetap dibatasi maxRetryWait.
func nextDelay(wait, retryAfter, jitter time.Duration) (delay, nextWait time.Duration) {
	if retryAfter > 0 {
		return retryAfter, wait
	}

	delay = wait + jitter
	if delay > maxRetryWait {
		delay = maxRetryWait
	}

	nextWait = maxRetryWait
	if wait < maxRetryWait {
		nextWait = wait * 2
		if nextWait > maxRetryWait {
			nextWait = maxRetryWait
		}
	}
	return delay, nextWait
}

// retryTransport — RoundTripper yang retry otomatis
type retryTransport struct {
	base      http.RoundTripper
	retries   int
	wait      time.Duration
	retryPOST bool // TAMBAHAN: Izinkan retry POST
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	var lastErr error
	var lastStatus int
	wait := t.wait
	attempts := 0

	// PENTING: Jika method POST, PUT, PATCH dan retryPOST tidak diaktifkan,
	// paksa maxAttempts = 0 agar hanya dijalankan 1 kali (tanpa loop).
	maxAttempts := t.retries
	if (req.Method == http.MethodPost ||
		req.Method == http.MethodPut ||
		req.Method == http.MethodPatch) && !t.retryPOST {
		maxAttempts = 0
	}

	// Baca Body sekali di awal, simpan di memori (biar bisa di-replay tiap attempt).
	// Hanya perlu di-buffer kalau memang ada potensi retry; kalau tidak, biarkan
	// body asli dipakai apa adanya supaya upload besar tidak masuk RAM.
	var bodyBytes []byte
	if req.Body != nil && maxAttempts > 0 {
		var err error
		bodyBytes, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, fmt.Errorf("gagal membaca body: %w", err)
		}
		req.Body.Close() // Tutup body asli
	}

	for attempt := 0; attempt <= maxAttempts; attempt++ {
		// Context sudah mati? Jangan buang waktu untuk attempt yang pasti gagal
		if err := ctx.Err(); err != nil {
			if lastErr == nil {
				lastErr = err
			}
			break
		}

		attempts++

		// Clone request
		r := req.Clone(ctx)

		// Selalu buat reader baru dari bodyBytes untuk setiap percobaan
		if bodyBytes != nil {
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		}

		resp, err := t.base.RoundTrip(r)

		// Sukses (bukan 5xx, bukan 429) → langsung return
		if err == nil && !retryableStatus(resp.StatusCode) {
			return resp, nil
		}

		// Gagal → catat penyebab, ambil Retry-After kalau ada
		var retryAfter time.Duration
		if err == nil {
			retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
			// Drain sedikit lalu tutup agar koneksi bisa di-reuse.
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			lastStatus = resp.StatusCode
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
		} else {
			lastStatus = 0
			lastErr = err
		}

		// Kalau penyebab gagalnya context mati → berhenti, jangan retry
		if ctx.Err() != nil {
			break
		}

		// Attempt terakhir → jangan tidur
		if attempt == maxAttempts {
			break
		}

		// Tentukan jeda. Retry-After dari server dipakai apa adanya; waktu
		// keseluruhan tetap dijaga oleh context/timeout milik client.
		delay, nextWait := nextDelay(wait, retryAfter, randomJitter())
		wait = nextWait

		// Tidur yang bisa dibangunkan oleh context
		if !sleepCtx(ctx, delay) {
			break
		}
	}

	return nil, &RetryError{Attempts: attempts, StatusCode: lastStatus, Err: lastErr}
}

func (t *retryTransport) CloseIdleConnections() {
	closeIdleConnections(t.base)
}

// RetryError — error yang dikembalikan ketika semua attempt gagal.
// Gunakan errors.As untuk mengambil detailnya.
type RetryError struct {
	Attempts   int   // jumlah attempt yang sudah dilakukan
	StatusCode int   // status HTTP terakhir, atau 0 kalau kegagalannya bukan HTTP
	Err        error // error terakhir (network error, context, atau HTTP status)
}

func (e *RetryError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("gagal setelah %d attempt: HTTP %d", e.Attempts, e.StatusCode)
	}
	return fmt.Sprintf("gagal setelah %d attempt: %v", e.Attempts, e.Err)
}

// Unwrap memungkinkan errors.Is/errors.As menembus ke error aslinya
// (misalnya context.Canceled atau *net.OpError).
func (e *RetryError) Unwrap() error { return e.Err }

// retryableStatus — status yang layak dicoba lagi.
func retryableStatus(code int) bool {
	return code >= 500 || code == http.StatusTooManyRequests
}

// parseRetryAfter — baca header Retry-After.
func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	// Format 1: detik
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	// Format 2: HTTP-date
	if when, err := http.ParseTime(v); err == nil {
		if d := time.Until(when); d > 0 {
			return d
		}
	}
	return 0
}

// sleepCtx — tidur selama d, tapi langsung bangun kalau context dibatalkan.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

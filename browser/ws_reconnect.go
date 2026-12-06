package browser

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"time"
)

// ErrWSStop — dikembalikan handler untuk berhenti dari Run tanpa reconnect.
var ErrWSStop = errors.New("browser: stop websocket reconnect")

// WSBackoff — parameter backoff exponential untuk reconnect.
type WSBackoff struct {
	Min         time.Duration // default 1s
	Max         time.Duration // default 30s
	Multiplier  float64       // default 2
	Jitter      float64       // default 0.2 (20%)
	MaxAttempts int           // 0 = tanpa batas; hanya untuk kegagalan dial
}

func (b WSBackoff) withDefaults() WSBackoff {
	if b.Min <= 0 {
		b.Min = time.Second
	}
	if b.Max <= 0 {
		b.Max = 30 * time.Second
	}
	if b.Max < b.Min {
		b.Max = b.Min
	}
	if b.Multiplier <= 1 {
		b.Multiplier = 2
	}
	if b.Jitter < 0 {
		b.Jitter = 0
	}
	if b.Jitter > 1 {
		b.Jitter = 1
	}
	return b
}

// delay — jeda sebelum attempt ke-n (dimulai dari 1).
func (b WSBackoff) delay(attempt int) time.Duration {
	b = b.withDefaults()
	if attempt < 1 {
		attempt = 1
	}

	base := float64(b.Min)
	for i := 1; i < attempt; i++ {
		base *= b.Multiplier
		if base >= float64(b.Max) {
			base = float64(b.Max)
			break
		}
	}
	if b.Jitter > 0 {
		base *= 1 + (rand.Float64()*2-1)*b.Jitter
	}
	if base < float64(b.Min) {
		base = float64(b.Min)
	}
	if base > float64(b.Max) {
		base = float64(b.Max)
	}
	return time.Duration(base)
}

// WSRunConfig — konfigurasi reconnect dan keepalive.
type WSRunConfig struct {
	Backoff      WSBackoff
	PingInterval time.Duration // 0 = mati (default)
	PingTimeout  time.Duration // default 10s
}

// WSHandler — dipanggil untuk setiap koneksi baru. Handler bertanggung jawab
// melakukan auth, subscribe, dan recover; Run tidak melakukan resubscribe.
type WSHandler func(ctx context.Context, conn *WSConn) error

// Run — buka koneksi, panggil handler, dan reconnect kalau handler error.
// ErrWSStop dari handler berarti berhenti normal (return nil). Context cancel
// menghentikan Run dan goroutine ping.
func (d *WSDialer) Run(ctx context.Context, rawURL string, cfg WSRunConfig, h WSHandler) error {
	if h == nil {
		return fmt.Errorf("browser: handler websocket nil")
	}

	backoff := cfg.Backoff.withDefaults()
	failures := 0

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		conn, err := d.Dial(ctx, rawURL)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures++
			if backoff.MaxAttempts > 0 && failures >= backoff.MaxAttempts {
				return err
			}
			if !sleepCtx(ctx, backoff.delay(failures)) {
				return ctx.Err()
			}
			continue
		}

		// Dial sukses: reset hitungan kegagalan dial.
		failures = 0
		err = runWSConn(ctx, conn, cfg, h)
		if err == nil || errors.Is(err, ErrWSStop) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !sleepCtx(ctx, backoff.delay(1)) {
			return ctx.Err()
		}
	}
}

// runWSConn menjalankan handler dan ping periodik. Goroutine ping selalu
// dihentikan sebelum koneksi berikutnya dibuka.
func runWSConn(ctx context.Context, conn *WSConn, cfg WSRunConfig, h WSHandler) error {
	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()

	var wg sync.WaitGroup
	if cfg.PingInterval > 0 {
		timeout := cfg.PingTimeout
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(cfg.PingInterval)
			defer ticker.Stop()
			for {
				select {
				case <-pingCtx.Done():
					return
				case <-ticker.C:
					pingCtx, cancel := context.WithTimeout(pingCtx, timeout)
					err := conn.Ping(pingCtx)
					cancel()
					if err != nil {
						// Bangunkan handler yang sedang Read.
						conn.CloseNow()
						return
					}
				}
			}
		}()
	}

	err := h(ctx, conn)
	stopPing()
	wg.Wait()
	conn.CloseNow()
	return err
}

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

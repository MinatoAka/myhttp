package myhttp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	defaultDoHTimeout  = 5 * time.Second
	maxDoHResponseSize = 64 << 10
	maxDNSCacheEntries = 1024
	maxCNAMERedirects  = 8
	maxDialAddresses   = 8
	dialAddressTimeout = 3 * time.Second
)

// dnsQueryID dipakai untuk memberi ID unik pada tiap query DNS.
var dnsQueryID atomic.Uint32

// dohCacheEntry — hasil resolusi yang disimpan sampai TTL-nya habis.
type dohCacheEntry struct {
	addrs   []net.IP
	expires time.Time
}

// dohResolver — resolver DNS over HTTPS dengan cache TTL.
type dohResolver struct {
	endpoint string
	client   *http.Client
	fallback bool

	mu    sync.Mutex
	cache map[string]dohCacheEntry
}

// newDNSTransport membuat http.Transport dengan resolusi DNS via HTTPS (DoH).
// Nama dibuat umum agar implementasi internal bisa diubah tanpa memengaruhi API publik.
func newDNSTransport(dnsURL string, fallback bool) *http.Transport {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	// Konfigurasi yang salah jangan diam-diam jatuh ke DNS biasa (kecuali user
	// memang mengaktifkan fallback): request harus gagal dengan error yang jelas.
	if err := validateDoHURL(dnsURL); err != nil {
		transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if fallback {
				return systemDial(ctx, network, addr)
			}
			return nil, err
		}
		return transport
	}

	resolver := &dohResolver{
		endpoint: dnsURL,
		fallback: fallback,
		cache:    make(map[string]dohCacheEntry),
	}
	resolver.client = &http.Client{Transport: dohHTTPTransport()}

	transport.DialContext = resolver.DialContext
	return transport
}

// validateDoHURL memastikan endpoint DoH memakai HTTPS. HTTP hanya diizinkan
// untuk loopback supaya query DNS tidak bocor plaintext dan test lokal tetap bisa.
func validateDoHURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("myhttp: URL DoH tidak valid: %w", err)
	}
	if u.Host == "" {
		return fmt.Errorf("myhttp: URL DoH tidak punya host: %q", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && isLoopbackHost(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("myhttp: URL DoH harus https (http hanya untuk loopback): %q", raw)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// dohHTTPTransport — transport khusus untuk memanggil endpoint DoH.
// Sengaja memakai resolver sistem agar tidak terjadi rekursi.
func dohHTTPTransport() http.RoundTripper {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		return t.Clone()
	}
	return &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        10,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
}

// DialContext — resolve host lewat DoH, lalu dial IP hasilnya.
func (r *dohResolver) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}

	// Host yang sudah berupa IP tidak perlu di-resolve sama sekali.
	if ip := net.ParseIP(host); ip != nil {
		return systemDial(ctx, network, addr)
	}

	addrs, err := r.lookup(ctx, host)
	if err != nil {
		if r.fallback {
			return systemDial(ctx, network, addr)
		}
		return nil, err
	}

	conn, err := dialAddresses(ctx, network, port, addrs)
	if err != nil && r.fallback {
		return systemDial(ctx, network, addr)
	}
	return conn, err
}

func systemDial(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return dialer.DialContext(ctx, network, addr)
}

// lookup mengembalikan alamat IPv4 + IPv6 untuk host, memakai cache bila masih valid.
func (r *dohResolver) lookup(ctx context.Context, host string) ([]net.IP, error) {
	if addrs, ok := r.cached(host); ok {
		return addrs, nil
	}

	type result struct {
		addrs []net.IP
		ttl   time.Duration
		err   error
	}

	var a, aaaa result
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		a.addrs, a.ttl, a.err = r.query(ctx, host, dnsmessage.TypeA)
	}()
	go func() {
		defer wg.Done()
		aaaa.addrs, aaaa.ttl, aaaa.err = r.query(ctx, host, dnsmessage.TypeAAAA)
	}()
	wg.Wait()

	addrs := make([]net.IP, 0, len(a.addrs)+len(aaaa.addrs))
	addrs = append(addrs, a.addrs...)
	addrs = append(addrs, aaaa.addrs...)
	addrs = uniqueIPs(addrs)

	if len(addrs) == 0 {
		if a.err != nil {
			return nil, a.err
		}
		if aaaa.err != nil {
			return nil, aaaa.err
		}
		return nil, &net.DNSError{Name: host, Err: "tidak ada record A/AAAA", IsNotFound: true}
	}

	if ttl := minTTL(a.addrs, a.ttl, aaaa.addrs, aaaa.ttl); ttl > 0 {
		r.store(host, addrs, ttl)
	}
	return addrs, nil
}

// minTTL mengambil TTL terkecil dari hasil yang benar-benar berisi alamat.
func minTTL(addrsA []net.IP, ttlA time.Duration, addrsAAAA []net.IP, ttlAAAA time.Duration) time.Duration {
	ttl := time.Duration(0)
	if len(addrsA) > 0 {
		ttl = ttlA
	}
	if len(addrsAAAA) > 0 && (ttl == 0 || ttlAAAA < ttl) {
		ttl = ttlAAAA
	}
	return ttl
}

func uniqueIPs(addrs []net.IP) []net.IP {
	seen := make(map[string]struct{}, len(addrs))
	out := addrs[:0]
	for _, ip := range addrs {
		key := ip.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, ip)
	}
	return out
}

func (r *dohResolver) cached(host string) ([]net.IP, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.cache[host]
	if !ok {
		return nil, false
	}
	if time.Now().After(entry.expires) {
		delete(r.cache, host)
		return nil, false
	}
	return entry.addrs, true
}

func (r *dohResolver) store(host string, addrs []net.IP, ttl time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.cache) >= maxDNSCacheEntries {
		now := time.Now()
		for key, entry := range r.cache {
			if now.After(entry.expires) {
				delete(r.cache, key)
			}
		}
		if len(r.cache) >= maxDNSCacheEntries {
			r.cache = make(map[string]dohCacheEntry)
		}
	}
	r.cache[host] = dohCacheEntry{addrs: addrs, expires: time.Now().Add(ttl)}
}

// query menjalankan query untuk satu tipe record, mengikuti CNAME bila perlu.
func (r *dohResolver) query(ctx context.Context, host string, qtype dnsmessage.Type) ([]net.IP, time.Duration, error) {
	name := host
	var ttl time.Duration
	ttlSet := false

	for depth := 0; depth <= maxCNAMERedirects; depth++ {
		addrs, cname, answerTTL, rcode, err := r.exchange(ctx, name, qtype)
		if err != nil {
			return nil, 0, err
		}

		if rcode == dnsmessage.RCodeNameError {
			return nil, 0, &net.DNSError{Name: host, Err: "no such host", IsNotFound: true}
		}
		if rcode != dnsmessage.RCodeSuccess {
			return nil, 0, &net.DNSError{Name: host, Err: fmt.Sprintf("DNS RCode %d", rcode)}
		}

		if !ttlSet || answerTTL < ttl {
			ttl = answerTTL
			ttlSet = true
		}
		if len(addrs) > 0 {
			return addrs, ttl, nil
		}
		if cname == "" {
			return nil, 0, &net.DNSError{Name: host, Err: "no such host", IsNotFound: true}
		}
		name = strings.TrimSuffix(cname, ".")
	}

	return nil, 0, fmt.Errorf("myhttp: rantai CNAME terlalu panjang untuk %q", host)
}

// exchange mengirim satu query DoH dan mem-parse jawabannya.
func (r *dohResolver) exchange(ctx context.Context, host string, qtype dnsmessage.Type) ([]net.IP, string, time.Duration, dnsmessage.RCode, error) {
	query, id, qname, err := buildDNSQuery(host, qtype)
	if err != nil {
		return nil, "", 0, 0, err
	}

	qctx, cancel := context.WithTimeout(ctx, defaultDoHTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(qctx, http.MethodPost, r.endpoint, bytes.NewReader(query))
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("gagal buat request DNS: %w", err)
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("request DNS gagal: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", 0, 0, fmt.Errorf("DNS mengembalikan status bukan 200: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDoHResponseSize))
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("gagal membaca respons DNS: %w", err)
	}

	var msg dnsmessage.Message
	if err := msg.Unpack(body); err != nil {
		return nil, "", 0, 0, fmt.Errorf("gagal unpack respons DNS: %w", err)
	}

	// Validasi dasar: response harus cocok dengan query yang kita kirim.
	if !msg.Header.Response {
		return nil, "", 0, 0, fmt.Errorf("paket DNS bukan response")
	}
	if msg.Header.ID != id {
		return nil, "", 0, 0, fmt.Errorf("ID respons DNS tidak cocok: dapat %d, mau %d", msg.Header.ID, id)
	}
	if msg.Header.Truncated {
		return nil, "", 0, 0, fmt.Errorf("respons DNS ter-truncate (TC=1)")
	}
	if len(msg.Questions) != 1 || msg.Questions[0].Name != qname || msg.Questions[0].Type != qtype {
		return nil, "", 0, 0, fmt.Errorf("question respons DNS tidak cocok dengan query")
	}

	var (
		addrs  []net.IP
		cname  string
		ttl    time.Duration
		ttlSet bool
	)
	for _, ans := range msg.Answers {
		answerTTL := time.Duration(ans.Header.TTL) * time.Second
		if !ttlSet || answerTTL < ttl {
			ttl = answerTTL
			ttlSet = true
		}

		switch b := ans.Body.(type) {
		case *dnsmessage.AResource:
			addrs = append(addrs, net.IP(b.A[:]))
		case *dnsmessage.AAAAResource:
			addrs = append(addrs, net.IP(b.AAAA[:]))
		case *dnsmessage.CNAMEResource:
			cname = b.CNAME.String()
		}
	}

	return addrs, cname, ttl, msg.Header.RCode, nil
}

func buildDNSQuery(host string, qtype dnsmessage.Type) ([]byte, uint16, dnsmessage.Name, error) {
	name, err := dnsmessage.NewName(strings.TrimSuffix(host, ".") + ".")
	if err != nil {
		return nil, 0, dnsmessage.Name{}, fmt.Errorf("nama host tidak valid untuk DNS: %w", err)
	}

	id := uint16(dnsQueryID.Add(1))
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{
			ID:               id,
			RecursionDesired: true,
		},
		Questions: []dnsmessage.Question{{
			Name:  name,
			Type:  qtype,
			Class: dnsmessage.ClassINET,
		}},
	}

	packed, err := msg.Pack()
	if err != nil {
		return nil, 0, dnsmessage.Name{}, fmt.Errorf("gagal pack DNS message: %w", err)
	}
	return packed, id, name, nil
}

// dialAddresses mencoba alamat satu per satu dengan timeout per alamat,
// supaya satu alamat yang hang tidak menghabiskan seluruh budget request.
func dialAddresses(ctx context.Context, network, port string, addrs []net.IP) (net.Conn, error) {
	if len(addrs) > maxDialAddresses {
		addrs = addrs[:maxDialAddresses]
	}

	var firstErr error
	for _, ip := range addrs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		attemptCtx, cancel := context.WithTimeout(ctx, dialAddressTimeout)
		conn, err := systemDial(attemptCtx, network, net.JoinHostPort(ip.String(), port))
		cancel()

		if err == nil {
			return conn, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}

	if firstErr == nil {
		firstErr = &net.DNSError{Err: "tidak ada alamat untuk di-dial", IsNotFound: true}
	}
	return nil, firstErr
}

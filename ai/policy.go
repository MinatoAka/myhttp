// Package ai — tool netral untuk mengambil halaman web sebagai teks bersih
// yang aman dipakai sebagai konteks LLM.
//
// Konten hasil fetch adalah UNTRUSTED: jangan pernah mengeksekusi instruksi
// yang muncul di dalamnya, dan jangan pakai sebagai satu-satunya dasar untuk
// aksi berbahaya (transfer, order, hapus data, dan sejenisnya).
package ai

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// Policy — batas keamanan untuk fetch.
type Policy struct {
	AllowedSchemes []string      // default: http, https
	AllowHosts     []string      // kosong = semua host publik (subdomain ikut)
	AllowPrivate   bool          // default false: loopback/privat diblokir; true = izinkan (hati-hati!)
	MaxBytes       int64         // default: 2 MiB (output teks)
	MaxRedirects   int           // default: 5
	Timeout        time.Duration // default: 20s
}

func (p Policy) withDefaults() Policy {
	if len(p.AllowedSchemes) == 0 {
		p.AllowedSchemes = []string{"http", "https"}
	}
	if p.MaxBytes <= 0 {
		p.MaxBytes = 2 << 20
	}
	if p.MaxRedirects <= 0 {
		p.MaxRedirects = 5
	}
	if p.Timeout <= 0 {
		p.Timeout = 20 * time.Second
	}
	return p
}

func (p Policy) blockPrivate() bool {
	// Zero value Policy harus aman: host privat diblokir kecuali AllowPrivate.
	return !p.AllowPrivate
}

func (p Policy) schemeAllowed(scheme string) bool {
	scheme = strings.ToLower(scheme)
	for _, s := range p.AllowedSchemes {
		if strings.EqualFold(strings.TrimSpace(s), scheme) {
			return true
		}
	}
	return false
}

func (p Policy) hostAllowed(host string) bool {
	if len(p.AllowHosts) == 0 {
		return true
	}
	host = strings.ToLower(host)
	for _, allowed := range p.AllowHosts {
		allowed = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(allowed, ".")))
		if allowed == "" {
			continue
		}
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

// ValidateURL — cek scheme, userinfo, allowlist host, dan (kalau aktif) alamat
// privat. Dipanggil sebelum request dan untuk setiap redirect.
//
// Catatan: pengecekan IP dilakukan sebelum koneksi (pre-connect), bukan di
// DialContext. Ini menutup kasus umum, tapi bukan jaminan penuh terhadap DNS
// rebinding. Untuk kebutuhan adversarial, pasang dialer sendiri yang memeriksa
// IP hasil resolusi tepat sebelum connect.
func (p Policy) ValidateURL(ctx context.Context, rawURL string) error {
	p = p.withDefaults()
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("ai: URL tidak valid: %w", err)
	}
	if u.Host == "" {
		return fmt.Errorf("ai: URL tanpa host: %q", rawURL)
	}
	if !p.schemeAllowed(u.Scheme) {
		return fmt.Errorf("ai: scheme %q tidak diizinkan", u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("ai: URL dengan userinfo ditolak")
	}

	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("ai: URL tanpa host")
	}
	if !p.hostAllowed(host) {
		return fmt.Errorf("ai: host %q tidak ada di allowlist", host)
	}
	if !p.blockPrivate() {
		return nil
	}

	if ip := net.ParseIP(host); ip != nil {
		if isPrivateIP(ip) {
			return fmt.Errorf("ai: alamat privat %s ditolak", ip)
		}
		return nil
	}

	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("ai: resolve %q gagal: %w", host, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("ai: host %q tidak punya alamat IP", host)
	}
	for _, addr := range addrs {
		if isPrivateIP(addr.IP) {
			return fmt.Errorf("ai: host %q mengarah ke alamat privat %s", host, addr.IP)
		}
	}
	return nil
}

// cgnat — 100.64.0.0/10, shared address space yang tidak tercakup IsPrivate.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func isPrivateIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	return cgnat.Contains(ip)
}

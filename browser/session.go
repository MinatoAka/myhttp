package browser

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Session — cookie jar + header API yang bisa disimpan ke file.
// Session aman dipakai bersamaan oleh beberapa goroutine.
type Session struct {
	mu      sync.RWMutex
	jar     *cookieJar
	headers http.Header
}

// NewSession — session kosong dengan cookie jar baru.
func NewSession() *Session {
	return &Session{
		jar:     newCookieJar(),
		headers: make(http.Header),
	}
}

// SetHeader — set header yang dikirim pada setiap request (mode API).
func (s *Session) SetHeader(k, v string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.headers == nil {
		s.headers = make(http.Header)
	}
	s.headers.Set(k, v)
}

// Header — snapshot header session. Mengubah hasil tidak memengaruhi session.
func (s *Session) Header() http.Header {
	if s == nil {
		return http.Header{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.headers.Clone()
}

// Jar — cookie jar session untuk dipakai myhttp.WithCookieJar.
func (s *Session) Jar() http.CookieJar {
	if s == nil {
		return nil
	}
	return s.jar
}

// applyHeaders mengisi header request yang belum diisi.
func (s *Session) applyHeaders(req *http.Request) {
	if s == nil || req == nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	for k, values := range s.headers {
		if req.Header.Get(k) != "" {
			continue
		}
		for _, v := range values {
			req.Header.Add(k, v)
		}
	}
}

const sessionVersion = 1

type sessionFile struct {
	Version int            `json:"version"`
	Cookies []storedCookie `json:"cookies,omitempty"`
	Headers http.Header    `json:"headers,omitempty"`
}

// Save menyimpan cookie dan header ke path dengan permission 0600.
func (s *Session) Save(path string) error {
	if s == nil {
		return fmt.Errorf("browser: session nil")
	}
	if path == "" {
		return fmt.Errorf("browser: path session kosong")
	}

	s.mu.RLock()
	cookies := s.jar.list()
	headers := s.headers.Clone()
	s.mu.RUnlock()

	data, err := json.MarshalIndent(sessionFile{
		Version: sessionVersion,
		Cookies: cookies,
		Headers: headers,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("browser: encode session: %w", err)
	}

	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("browser: tulis session: %w", err)
	}
	// File lama mungkin punya permission lebih longgar.
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("browser: atur permission session: %w", err)
	}
	return nil
}

// LoadSession membaca session dari path. File dengan permission lebih longgar
// dari 0600 ditolak supaya cookie/credential tidak bocor ke user lain.
func LoadSession(path string) (*Session, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("browser: stat session: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: %s (mode %04o)", ErrSessionPermissions, path, info.Mode().Perm())
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("browser: baca session: %w", err)
	}

	var sf sessionFile
	if err := json.Unmarshal(data, &sf); err != nil {
		return nil, fmt.Errorf("browser: decode session: %w", err)
	}
	if sf.Version != sessionVersion {
		return nil, fmt.Errorf("browser: versi session %d tidak didukung", sf.Version)
	}

	s := NewSession()
	for _, c := range sf.Cookies {
		if err := c.validate(); err != nil {
			return nil, err
		}
		s.jar.insert(c)
	}
	if sf.Headers != nil {
		s.headers = sf.Headers.Clone()
	}
	return s, nil
}

// storedCookie — bentuk cookie yang aman disimpan ke JSON.
type storedCookie struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain"`
	Path     string    `json:"path"`
	HostOnly bool      `json:"host_only,omitempty"`
	Expires  time.Time `json:"expires,omitempty"`
	Secure   bool      `json:"secure,omitempty"`
	HTTPOnly bool      `json:"http_only,omitempty"`
}

func (c storedCookie) validate() error {
	if c.Name == "" {
		return fmt.Errorf("browser: cookie tanpa nama di file session")
	}
	if c.Domain == "" || c.Path == "" {
		return fmt.Errorf("browser: cookie %q tanpa domain/path di file session", c.Name)
	}
	return nil
}

// cookieJar — implementasi http.CookieJar yang bisa dihitung dan disimpan.
// Cakupannya sengaja sederhana: domain/path/secure/expiry, tanpa Public Suffix
// List. Jangan pakai untuk skenario yang butuh isolasi cookie tingkat browser.
type cookieJar struct {
	mu      sync.Mutex
	entries map[string]storedCookie
}

func newCookieJar() *cookieJar {
	return &cookieJar{entries: make(map[string]storedCookie)}
}

func cookieKey(domain, path, name string) string {
	return strings.ToLower(domain) + "\x00" + path + "\x00" + name
}

// SetCookies — simpan cookie dari response.
func (j *cookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if u == nil {
		return
	}
	host := strings.ToLower(u.Hostname())
	now := time.Now()

	j.mu.Lock()
	defer j.mu.Unlock()

	for _, c := range cookies {
		if c == nil || c.Name == "" {
			continue
		}

		domain := host
		hostOnly := true
		if d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.Domain)), "."); d != "" {
			if !domainMatch(host, d) {
				continue
			}
			domain = d
			hostOnly = false
		}

		path := c.Path
		if path == "" || !strings.HasPrefix(path, "/") {
			path = defaultCookiePath(u.Path)
		}

		key := cookieKey(domain, path, c.Name)
		switch {
		case c.MaxAge < 0:
			delete(j.entries, key)
			continue
		case c.MaxAge > 0:
			c.Expires = now.Add(time.Duration(c.MaxAge) * time.Second)
		case !c.Expires.IsZero() && !c.Expires.After(now):
			delete(j.entries, key)
			continue
		}

		j.entries[key] = storedCookie{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   domain,
			Path:     path,
			HostOnly: hostOnly,
			Expires:  c.Expires,
			Secure:   c.Secure,
			HTTPOnly: c.HttpOnly,
		}
	}
}

// Cookies — ambil cookie yang cocok untuk request.
func (j *cookieJar) Cookies(u *url.URL) []*http.Cookie {
	if u == nil {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	reqPath := u.Path
	if reqPath == "" {
		reqPath = "/"
	}
	secure := u.Scheme == "https" || u.Scheme == "wss"
	now := time.Now()

	j.mu.Lock()
	defer j.mu.Unlock()

	var out []*http.Cookie
	for key, c := range j.entries {
		if !c.Expires.IsZero() && !c.Expires.After(now) {
			delete(j.entries, key)
			continue
		}
		if c.HostOnly {
			if host != c.Domain {
				continue
			}
		} else if !domainMatch(host, c.Domain) {
			continue
		}
		if !pathMatch(reqPath, c.Path) {
			continue
		}
		if c.Secure && !secure {
			continue
		}
		cookie := &http.Cookie{
			Name:     c.Name,
			Value:    c.Value,
			Path:     c.Path,
			Secure:   c.Secure,
			HttpOnly: c.HTTPOnly,
			Expires:  c.Expires,
		}
		if !c.HostOnly {
			cookie.Domain = c.Domain
		}
		out = append(out, cookie)
	}

	// RFC 6265: path lebih panjang didahulukan.
	sort.Slice(out, func(i, k int) bool {
		if len(out[i].Path) != len(out[k].Path) {
			return len(out[i].Path) > len(out[k].Path)
		}
		return out[i].Name < out[k].Name
	})
	return out
}

func (j *cookieJar) insert(c storedCookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries[cookieKey(c.Domain, c.Path, c.Name)] = c
}

func (j *cookieJar) list() []storedCookie {
	j.mu.Lock()
	defer j.mu.Unlock()

	now := time.Now()
	out := make([]storedCookie, 0, len(j.entries))
	for key, c := range j.entries {
		if !c.Expires.IsZero() && !c.Expires.After(now) {
			delete(j.entries, key)
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, k int) bool {
		if out[i].Domain != out[k].Domain {
			return out[i].Domain < out[k].Domain
		}
		if out[i].Path != out[k].Path {
			return out[i].Path < out[k].Path
		}
		return out[i].Name < out[k].Name
	})
	return out
}

func domainMatch(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func pathMatch(reqPath, cookiePath string) bool {
	if reqPath == cookiePath {
		return true
	}
	if !strings.HasPrefix(reqPath, cookiePath) {
		return false
	}
	return strings.HasSuffix(cookiePath, "/") || reqPath[len(cookiePath)] == '/'
}

func defaultCookiePath(reqPath string) string {
	if reqPath == "" || !strings.HasPrefix(reqPath, "/") {
		return "/"
	}
	i := strings.LastIndex(reqPath, "/")
	if i <= 0 {
		return "/"
	}
	// "/foo/bar" → "/foo", "/foo/" → "/foo".
	return filepath.ToSlash(reqPath[:i])
}

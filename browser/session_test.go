package browser

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionHeaderSnapshot(t *testing.T) {
	s := NewSession()
	s.SetHeader("Authorization", "Bearer rahasia")

	snapshot := s.Header()
	snapshot.Set("Authorization", "diubah")
	snapshot.Set("X-Baru", "1")

	if got := s.Header().Get("Authorization"); got != "Bearer rahasia" {
		t.Errorf("snapshot bocor ke session: %q", got)
	}
	if got := s.Header().Get("X-Baru"); got != "" {
		t.Errorf("header baru bocor ke session: %q", got)
	}
}

func TestSessionApplyHeaders(t *testing.T) {
	s := NewSession()
	s.SetHeader("Authorization", "token")
	s.SetHeader("X-App", "bot")

	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	req.Header.Set("Authorization", "manual")
	s.applyHeaders(req)

	if got := req.Header.Get("Authorization"); got != "manual" {
		t.Errorf("header manual tertimpa: %q", got)
	}
	if got := req.Header.Get("X-App"); got != "bot" {
		t.Errorf("X-App = %q, mau bot", got)
	}
}

func TestSessionSaveLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")

	s := NewSession()
	s.SetHeader("Authorization", "Bearer xyz")
	u, _ := url.Parse("https://example.com/login")
	s.Jar().SetCookies(u, []*http.Cookie{
		{Name: "sid", Value: "abc", Path: "/", Secure: true, HttpOnly: true},
	})

	if err := s.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("permission = %04o, mau 0600", info.Mode().Perm())
	}

	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if got := loaded.Header().Get("Authorization"); got != "Bearer xyz" {
		t.Errorf("Authorization = %q", got)
	}
	cookies := loaded.Jar().Cookies(u)
	if len(cookies) != 1 || cookies[0].Name != "sid" || cookies[0].Value != "abc" {
		t.Errorf("cookie tidak round-trip: %+v", cookies)
	}
}

func TestLoadSessionRejectsOpenPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	s := NewSession()
	s.SetHeader("Authorization", "abc")
	if err := s.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if _, err := LoadSession(path); err == nil {
		t.Fatal("file 0644 harus ditolak")
	}
}

func TestCookieJarMatching(t *testing.T) {
	jar := newCookieJar()
	origin, _ := url.Parse("https://sub.example.com/a/b")

	jar.SetCookies(origin, []*http.Cookie{
		{Name: "hostonly", Value: "1", Path: "/a"},
		{Name: "domain", Value: "2", Domain: ".example.com", Path: "/"},
		{Name: "secure", Value: "3", Path: "/", Secure: true},
		{Name: "expired", Value: "4", Path: "/", Expires: time.Now().Add(-time.Hour)},
	})

	httpsURL, _ := url.Parse("https://sub.example.com/a/c")
	names := cookieNames(jar.Cookies(httpsURL))
	if _, ok := names["hostonly"]; !ok {
		t.Error("host-only cookie tidak terkirim ke host asal")
	}
	if _, ok := names["domain"]; !ok {
		t.Error("domain cookie tidak terkirim ke subdomain")
	}
	if _, ok := names["secure"]; !ok {
		t.Error("secure cookie tidak terkirim lewat https")
	}
	if _, ok := names["expired"]; ok {
		t.Error("cookie kedaluwarsa masih terkirim")
	}

	httpURL, _ := url.Parse("http://sub.example.com/a/c")
	names = cookieNames(jar.Cookies(httpURL))
	if _, ok := names["secure"]; ok {
		t.Error("secure cookie terkirim lewat http")
	}
	if _, ok := names["hostonly"]; !ok {
		t.Error("host-only cookie harus terkirim lewat http")
	}

	otherHost, _ := url.Parse("https://other.example.com/")
	if _, ok := cookieNames(jar.Cookies(otherHost))["hostonly"]; ok {
		t.Error("host-only cookie bocor ke host lain")
	}

	// MaxAge < 0 menghapus cookie.
	jar.SetCookies(origin, []*http.Cookie{{Name: "domain", Value: "", Domain: ".example.com", Path: "/", MaxAge: -1}})
	if _, ok := cookieNames(jar.Cookies(httpsURL))["domain"]; ok {
		t.Error("cookie yang dihapus masih ada")
	}
}

func cookieNames(cookies []*http.Cookie) map[string]string {
	out := make(map[string]string, len(cookies))
	for _, c := range cookies {
		out[c.Name] = c.Value
	}
	return out
}

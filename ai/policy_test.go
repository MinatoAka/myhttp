package ai

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MinatoAka/myhttp/browser"
)

func TestPolicyRejectsUnsafeURLs(t *testing.T) {
	p := Policy{}
	cases := []string{
		"file:///etc/passwd",
		"gopher://example.com/",
		"ftp://example.com/file",
		"https://user:pass@example.com/",
		"http://127.0.0.1/",
		"http://10.1.2.3/",
		"http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/",
		"http://[::1]/",
		"http://[fc00::1]/",
	}
	for _, raw := range cases {
		if err := p.ValidateURL(context.Background(), raw); err == nil {
			t.Errorf("%s seharusnya ditolak", raw)
		}
	}
}

func TestPolicyAllowsPublicIP(t *testing.T) {
	p := Policy{}
	if err := p.ValidateURL(context.Background(), "https://93.184.216.34/"); err != nil {
		t.Errorf("IP publik ditolak: %v", err)
	}
}

func TestPolicyAllowPrivate(t *testing.T) {
	p := Policy{AllowPrivate: true}
	if err := p.ValidateURL(context.Background(), "http://127.0.0.1:8080/"); err != nil {
		t.Errorf("AllowPrivate seharusnya mengizinkan loopback: %v", err)
	}
}

func TestPolicyAllowHosts(t *testing.T) {
	p := Policy{AllowHosts: []string{"contoh.com"}}
	if !p.hostAllowed("api.contoh.com") {
		t.Error("subdomain dari allowlist seharusnya lolos")
	}
	if p.hostAllowed("lain.com") {
		t.Error("host di luar allowlist seharusnya ditolak")
	}
	// Tanpa DNS: host IP di luar allowlist ditolak sebelum resolve.
	if err := p.ValidateURL(context.Background(), "https://8.8.8.8/"); err == nil {
		t.Error("IP di luar allowlist seharusnya ditolak")
	}
}

func TestPolicyDefaults(t *testing.T) {
	p := Policy{}.withDefaults()
	if p.MaxBytes != 2<<20 {
		t.Errorf("MaxBytes = %d", p.MaxBytes)
	}
	if p.MaxRedirects != 5 {
		t.Errorf("MaxRedirects = %d", p.MaxRedirects)
	}
	if p.Timeout != 20*time.Second {
		t.Errorf("Timeout = %v", p.Timeout)
	}
	if len(p.AllowedSchemes) != 2 {
		t.Errorf("AllowedSchemes = %v", p.AllowedSchemes)
	}
}

func TestFetchToolDefinition(t *testing.T) {
	tool := NewFetchTool(nil, Policy{}).Definition()
	if tool.Name != "fetch_url" {
		t.Errorf("Name = %q", tool.Name)
	}
	if !strings.Contains(string(tool.Schema), `"required"`) || !strings.Contains(string(tool.Schema), `"url"`) {
		t.Errorf("schema tidak memuat url/required: %s", tool.Schema)
	}
}

func TestFetchToolTextOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><body><script>alert(1)</script><div id="isi">Halo <b>dunia</b></div></body></html>`))
	}))
	defer server.Close()

	tool := NewFetchTool(browser.New(), Policy{AllowPrivate: true})
	out, err := tool.Call(context.Background(), []byte(`{"url":"`+server.URL+`","selector":"#isi"}`))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if out != "Halo dunia" {
		t.Errorf("output = %q, mau %q", out, "Halo dunia")
	}
	if strings.Contains(out, "<") {
		t.Errorf("output masih HTML: %q", out)
	}
}

func TestFetchToolTruncates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html><body>" + strings.Repeat("é", 100) + "</body></html>"))
	}))
	defer server.Close()

	tool := NewFetchTool(nil, Policy{AllowPrivate: true, MaxBytes: 5})
	out, err := tool.Call(context.Background(), []byte(`{"url":"`+server.URL+`"}`))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(out) > 5 {
		t.Errorf("output %d byte, mau <= 5", len(out))
	}
	if !utf8.ValidString(out) {
		t.Errorf("output memotong rune: %q", out)
	}
}

func TestFetchToolRejectsPrivateByDefault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()

	tool := NewFetchTool(nil, Policy{})
	if _, err := tool.Call(context.Background(), []byte(`{"url":"`+server.URL+`"}`)); err == nil {
		t.Fatal("loopback seharusnya ditolak")
	}
}

func TestFetchToolRedirectRevalidated(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://user:pass@"+r.Host+"/tujuan", http.StatusFound)
	}))
	defer server.Close()

	tool := NewFetchTool(nil, Policy{AllowPrivate: true})
	_, err := tool.Call(context.Background(), []byte(`{"url":"`+server.URL+`"}`))
	if err == nil {
		t.Fatal("redirect ke URL dengan userinfo seharusnya ditolak")
	}
}

func TestFetchToolMaxRedirects(t *testing.T) {
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "/lagi", http.StatusFound)
	}))
	defer server.Close()

	tool := NewFetchTool(nil, Policy{AllowPrivate: true, MaxRedirects: 3})
	_, err := tool.Call(context.Background(), []byte(`{"url":"`+server.URL+`"}`))
	if err == nil {
		t.Fatal("redirect tak berujung seharusnya error")
	}
	if hits > 6 {
		t.Errorf("server dihubungi %d kali, redirect tidak dibatasi", hits)
	}
}

func TestFetchToolHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "hilang", http.StatusNotFound)
	}))
	defer server.Close()

	tool := NewFetchTool(nil, Policy{AllowPrivate: true})
	if _, err := tool.Call(context.Background(), []byte(`{"url":"`+server.URL+`"}`)); err == nil {
		t.Fatal("HTTP 404 seharusnya error")
	}
}

func TestFetchToolInvalidArgs(t *testing.T) {
	tool := NewFetchTool(nil, Policy{})
	if _, err := tool.Call(context.Background(), []byte(`{`)); err == nil {
		t.Error("JSON rusak seharusnya error")
	}
	if _, err := tool.Call(context.Background(), []byte(`{}`)); err == nil {
		t.Error("url kosong seharusnya error")
	}
}

func TestTruncateUTF8(t *testing.T) {
	cases := []struct {
		in    string
		limit int64
		want  string
	}{
		{"abcdef", 3, "abc"},
		{"abc", 10, "abc"},
		{"ééé", 5, "éé"},
		{"ééé", 1, ""},
	}
	for _, tc := range cases {
		if got := truncateUTF8(tc.in, tc.limit); got != tc.want {
			t.Errorf("truncateUTF8(%q, %d) = %q, mau %q", tc.in, tc.limit, got, tc.want)
		}
	}
}

func TestIsPrivateIP(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "::1", "fc00::1", "0.0.0.0"} {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("IP tidak valid: %s", raw)
		}
		if !isPrivateIP(ip) {
			t.Errorf("%s seharusnya privat", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "93.184.216.34", "2001:4860:4860::8888"} {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("IP tidak valid: %s", raw)
		}
		if isPrivateIP(ip) {
			t.Errorf("%s seharusnya publik", raw)
		}
	}
}

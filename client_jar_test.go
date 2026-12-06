package myhttp

import (
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"
)

// TestNewDefaultNoJarNoRedirect — default tidak mengubah perilaku lama.
func TestNewDefaultNoJarNoRedirect(t *testing.T) {
	c := New()
	hc := c.HTTPClient()
	if hc == nil {
		t.Fatal("HTTPClient() nil")
	}
	if hc.Jar != nil {
		t.Errorf("Jar default = %v, mau nil", hc.Jar)
	}
	if hc.CheckRedirect != nil {
		t.Error("CheckRedirect default harus nil")
	}
}

// TestWithCookieJar — cookie dari Set-Cookie disimpan dan dikirim balik.
func TestWithCookieJar(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("bikin jar: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/set":
			http.SetCookie(w, &http.Cookie{Name: "sesi", Value: "abc123", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/get":
			c, err := r.Cookie("sesi")
			if err != nil {
				http.Error(w, "cookie tidak ada", http.StatusUnauthorized)
				return
			}
			w.Write([]byte(c.Value))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := New(WithCookieJar(jar))
	resp, err := client.Get(server.URL + "/set")
	if err != nil {
		t.Fatalf("set cookie: %v", err)
	}
	resp.Body.Close()

	resp, err = client.Get(server.URL + "/get")
	if err != nil {
		t.Fatalf("get cookie: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, mau 200 (cookie tidak terkirim)", resp.StatusCode)
	}
}

// TestWithCheckRedirect — callback dipanggil dan bisa menghentikan redirect.
func TestWithCheckRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/awal" {
			http.Redirect(w, r, "/tujuan", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	var dipanggil int
	client := New(
		WithCheckRedirect(func(req *http.Request, via []*http.Request) error {
			dipanggil++
			return http.ErrUseLastResponse
		}),
		WithRetry(0, 0),
		WithTimeout(5*time.Second),
	)

	resp, err := client.Get(server.URL + "/awal")
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer resp.Body.Close()

	if dipanggil != 1 {
		t.Errorf("CheckRedirect dipanggil %d kali, mau 1", dipanggil)
	}
	if resp.StatusCode != http.StatusFound {
		t.Errorf("status = %d, mau 302 (redirect dihentikan)", resp.StatusCode)
	}
}

// TestCheckRedirectError — error dari callback membatalkan redirect.
func TestCheckRedirectError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/awal" {
			http.Redirect(w, r, "/tujuan", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	boom := errors.New("redirect dilarang")
	client := New(
		WithCheckRedirect(func(req *http.Request, via []*http.Request) error {
			return boom
		}),
		WithRetry(0, 0),
		WithTimeout(5*time.Second),
	)

	resp, err := client.Get(server.URL + "/awal")
	if err == nil {
		resp.Body.Close()
		t.Fatal("mau error dari CheckRedirect, dapat nil")
	}
	if !errors.Is(err, boom) {
		t.Errorf("error = %v, mau membungkus %v", err, boom)
	}
}

// TestHTTPClientClone — salinan punya Transport yang sama, mutasi tidak bocor.
func TestHTTPClientClone(t *testing.T) {
	client := New(WithTimeout(3 * time.Second))

	a := client.HTTPClient()
	b := client.HTTPClient()
	if a == b {
		t.Fatal("HTTPClient() harus mengembalikan struct baru")
	}
	if a.Transport != b.Transport {
		t.Error("Transport harus dipakai bersama (pool koneksi sama)")
	}

	a.Timeout = time.Minute
	if got := client.HTTPClient().Timeout; got != 3*time.Second {
		t.Errorf("mutasi salinan bocor ke client asli: Timeout = %v", got)
	}
}

// TestHTTPClientNil — aman dipanggil pada client kosong/nil.
func TestHTTPClientNil(t *testing.T) {
	var c *Client
	if c.HTTPClient() != nil {
		t.Error("client nil harus mengembalikan nil")
	}
	if (&Client{}).HTTPClient() != nil {
		t.Error("client tanpa http.Client harus mengembalikan nil")
	}
}

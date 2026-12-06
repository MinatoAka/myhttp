package browser

import (
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MinatoAka/myhttp"
)

func TestFetchCharsetISO88591(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
		w.Write([]byte("<html><body>caf\xe9</body></html>"))
	}))
	defer server.Close()

	b := New(WithProfile(Profile{}))
	doc, err := b.Get(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := doc.Text("body"); got != "café" {
		t.Errorf("teks = %q, mau café", got)
	}
}

func TestFetchRedirectFinalURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/awal" {
			http.Redirect(w, r, "/tujuan", http.StatusFound)
			return
		}
		w.Write([]byte("<html><body>sampai</body></html>"))
	}))
	defer server.Close()

	doc, err := New().Get(context.Background(), server.URL+"/awal")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if doc.Status != http.StatusOK {
		t.Errorf("status = %d", doc.Status)
	}
	if doc.URL == nil || doc.URL.Path != "/tujuan" {
		t.Errorf("URL final = %v, mau /tujuan", doc.URL)
	}
	if got := doc.Text("body"); got != "sampai" {
		t.Errorf("teks = %q", got)
	}
}

func TestFetchBodyCap(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("a", 100)))
	}))
	defer server.Close()

	_, err := New(WithMaxBody(10)).Get(context.Background(), server.URL)
	if !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("err = %v, mau ErrBodyTooLarge", err)
	}
}

func TestFetchGzip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		gz.Write([]byte("<html><body>kompres</body></html>"))
	}))
	defer server.Close()

	doc, err := New().Get(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := doc.Text("body"); got != "kompres" {
		t.Errorf("teks = %q, mau kompres", got)
	}
}

func TestFetchSessionCookieAndHeader(t *testing.T) {
	var gotHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/set":
			http.SetCookie(w, &http.Cookie{Name: "sesi", Value: "ok", Path: "/"})
			w.Write([]byte("<html><body>set</body></html>"))
		case "/check":
			gotHeader = r.Header.Get("X-App")
			c, err := r.Cookie("sesi")
			if err != nil {
				http.Error(w, "tanpa cookie", http.StatusUnauthorized)
				return
			}
			w.Write([]byte("<html><body>" + c.Value + "</body></html>"))
		}
	}))
	defer server.Close()

	sess := NewSession()
	sess.SetHeader("X-App", "browser-test")
	b := New(WithSession(sess))

	if _, err := b.Get(context.Background(), server.URL+"/set"); err != nil {
		t.Fatalf("set: %v", err)
	}
	doc, err := b.Get(context.Background(), server.URL+"/check")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if doc.Status != http.StatusOK {
		t.Fatalf("status = %d, cookie tidak terkirim", doc.Status)
	}
	if got := doc.Text("body"); got != "ok" {
		t.Errorf("teks = %q, mau ok", got)
	}
	if gotHeader != "browser-test" {
		t.Errorf("X-App = %q", gotHeader)
	}
}

func TestFetchWithClientTransport(t *testing.T) {
	var gotUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.Write([]byte("<html><body>ok</body></html>"))
	}))
	defer server.Close()

	client := myhttp.New(myhttp.WithUserAgent("custom/1.0"))
	b := New(WithClient(client)) // profile ChromeDesktop tetap mengisi header
	if _, err := b.Get(context.Background(), server.URL); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if gotUA != ChromeDesktop.UserAgent {
		t.Errorf("UA = %q, mau profile %q", gotUA, ChromeDesktop.UserAgent)
	}
}

func TestFetchNon2xx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "tidak ada", http.StatusNotFound)
	}))
	defer server.Close()

	doc, err := New().Get(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if doc.Status != http.StatusNotFound {
		t.Errorf("status = %d, mau 404", doc.Status)
	}
}

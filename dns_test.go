package myhttp

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// TestDoHResolveAndCache — DoH dipakai untuk resolve, lalu hasilnya di-cache
// sampai TTL habis (request berikutnya tidak query lagi).
func TestDoHResolveAndCache(t *testing.T) {
	var aCount, aaaaCount atomic.Int32

	doh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, err := readDNSMessage(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var answers []dnsmessage.Resource
		switch q.Questions[0].Type {
		case dnsmessage.TypeA:
			aCount.Add(1)
			answers = append(answers, dohA(q.Questions[0].Name, net.IPv4(127, 0, 0, 1), 60))
		case dnsmessage.TypeAAAA:
			aaaaCount.Add(1)
			answers = append(answers, dohAAAA(q.Questions[0].Name, net.IPv6loopback, 60))
		}
		writeDNSResponse(w, q, answers, dnsmessage.RCodeSuccess)
	}))
	defer doh.Close()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer target.Close()

	client := New(WithDNS(doh.URL), WithTimeout(5*time.Second))
	for i := 0; i < 3; i++ {
		resp, err := client.Get("http://myhttp-doh.test.invalid:" + serverPort(t, target))
		if err != nil {
			t.Fatalf("request #%d gagal: %v", i+1, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != "ok" {
			t.Errorf("body = %q, mau %q", body, "ok")
		}
	}

	if got := aCount.Load(); got != 1 {
		t.Errorf("query A = %d, mau 1 (hasil harus di-cache)", got)
	}
	if got := aaaaCount.Load(); got != 1 {
		t.Errorf("query AAAA = %d, mau 1 (hasil harus di-cache)", got)
	}
}

// TestDoHLargeResponse — respons DNS lebih besar dari 512 byte harus terbaca utuh.
// (Implementasi lama cuma membaca 512 byte pertama lalu gagal unpack.)
func TestDoHLargeResponse(t *testing.T) {
	doh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, err := readDNSMessage(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var answers []dnsmessage.Resource
		if q.Questions[0].Type == dnsmessage.TypeA {
			answers = append(answers, dohA(q.Questions[0].Name, net.IPv4(127, 0, 0, 1), 60))
			for i := 1; i < 60; i++ {
				answers = append(answers, dohA(q.Questions[0].Name, net.IPv4(10, 0, 0, byte(i)), 60))
			}
		}
		writeDNSResponse(w, q, answers, dnsmessage.RCodeSuccess)
	}))
	defer doh.Close()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer target.Close()

	client := New(
		WithDNS(doh.URL),
		WithRetry(0, 0),
		WithTimeout(5*time.Second),
	)
	resp, err := client.Get("http://myhttp-large.test.invalid:" + serverPort(t, target))
	if err != nil {
		t.Fatalf("respons DNS besar gagal diproses: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, mau 200", resp.StatusCode)
	}
}

// TestDoHMismatchedID — respons dengan ID berbeda harus ditolak.
func TestDoHMismatchedID(t *testing.T) {
	doh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, err := readDNSMessage(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		q.Header.ID++
		answers := []dnsmessage.Resource{dohA(q.Questions[0].Name, net.IPv4(127, 0, 0, 1), 60)}
		writeDNSResponse(w, q, answers, dnsmessage.RCodeSuccess)
	}))
	defer doh.Close()

	client := New(WithDNS(doh.URL), WithRetry(0, 0), WithTimeout(5*time.Second))
	_, err := client.Get("http://myhttp-badid.test.invalid:80")
	if err == nil {
		t.Fatal("harusnya error karena ID respons tidak cocok")
	}
	if !strings.Contains(err.Error(), "ID") {
		t.Errorf("error = %v, mau menyebut ID respons", err)
	}
}

// TestDoHNXDomain — NXDOMAIN harus jadi *net.DNSError dengan IsNotFound.
func TestDoHNXDomain(t *testing.T) {
	doh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, err := readDNSMessage(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeDNSResponse(w, q, nil, dnsmessage.RCodeNameError)
	}))
	defer doh.Close()

	client := New(WithDNS(doh.URL), WithRetry(0, 0), WithTimeout(5*time.Second))
	_, err := client.Get("http://myhttp-nxdomain.test.invalid:80")
	if err == nil {
		t.Fatal("harusnya error untuk NXDOMAIN")
	}

	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) {
		t.Fatalf("error = %T (%v), mau *net.DNSError", err, err)
	}
	if !dnsErr.IsNotFound {
		t.Errorf("IsNotFound = false, mau true")
	}
}

// TestDoHFallback — fallback ke resolver sistem hanya saat diaktifkan.
func TestDoHFallback(t *testing.T) {
	doh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "doh down", http.StatusServiceUnavailable)
	}))
	defer doh.Close()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer target.Close()

	addr := "http://localhost:" + serverPort(t, target)

	strict := New(WithDNS(doh.URL), WithRetry(0, 0), WithTimeout(5*time.Second))
	if _, err := strict.Get(addr); err == nil {
		t.Error("tanpa fallback harusnya gagal saat DoH down")
	}

	lenient := New(
		WithDNS(doh.URL),
		WithDNSFallback(true),
		WithRetry(0, 0),
		WithTimeout(5*time.Second),
	)
	resp, err := lenient.Get(addr)
	if err != nil {
		t.Fatalf("dengan fallback harusnya sukses, err: %v", err)
	}
	defer resp.Body.Close()
}

// TestDoHRejectsInsecureURL — http:// ke host non-loopback harus ditolak.
func TestDoHRejectsInsecureURL(t *testing.T) {
	client := New(
		WithDNS("http://dns.example.com/dns-query"),
		WithRetry(0, 0),
		WithTimeout(5*time.Second),
	)
	_, err := client.Get("http://myhttp-insecure.test.invalid:80")
	if err == nil {
		t.Fatal("harusnya error karena URL DoH tidak https")
	}
	if !strings.Contains(err.Error(), "https") {
		t.Errorf("error = %v, mau menyebut https", err)
	}
}

func serverPort(t *testing.T, s *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatalf("parse URL server: %v", err)
	}
	return u.Port()
}

func readDNSMessage(r *http.Request) (dnsmessage.Message, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return dnsmessage.Message{}, err
	}
	var q dnsmessage.Message
	if err := q.Unpack(body); err != nil {
		return dnsmessage.Message{}, err
	}
	if len(q.Questions) != 1 {
		return dnsmessage.Message{}, errors.New("mau tepat 1 question")
	}
	return q, nil
}

func writeDNSResponse(w http.ResponseWriter, q dnsmessage.Message, answers []dnsmessage.Resource, rcode dnsmessage.RCode) {
	resp := dnsmessage.Message{
		Header: dnsmessage.Header{
			ID:                 q.Header.ID,
			Response:           true,
			RecursionAvailable: true,
			RCode:              rcode,
		},
		Questions: q.Questions,
		Answers:   answers,
	}

	packed, err := resp.Pack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/dns-message")
	w.Write(packed)
}

func dohA(name dnsmessage.Name, ip net.IP, ttl uint32) dnsmessage.Resource {
	var raw [4]byte
	copy(raw[:], ip.To4())
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{
			Name:  name,
			Type:  dnsmessage.TypeA,
			Class: dnsmessage.ClassINET,
			TTL:   ttl,
		},
		Body: &dnsmessage.AResource{A: raw},
	}
}

func dohAAAA(name dnsmessage.Name, ip net.IP, ttl uint32) dnsmessage.Resource {
	var raw [16]byte
	copy(raw[:], ip.To16())
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{
			Name:  name,
			Type:  dnsmessage.TypeAAAA,
			Class: dnsmessage.ClassINET,
			TTL:   ttl,
		},
		Body: &dnsmessage.AAAAResource{AAAA: raw},
	}
}

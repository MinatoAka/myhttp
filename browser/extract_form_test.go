package browser

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const fixtureHTML = `<html><head>
<meta name="description" content="desc">
<meta property="og:title" content="Judul">
<script type="application/ld+json">{"@type":"Article","name":"Halo"}</script>
</head><body>
<script>var x = 1;</script>
<div class="item" data-id="1">Satu</div>
<div class="item" data-id="2">Dua</div>
<div id="main"> Isi <b>tebal</b> </div>
<form action="/kirim" method="post">
  <input type="hidden" name="csrf" value="tok">
  <input name="q" value="cari">
  <input type="checkbox" name="cb" value="ya" checked>
  <input type="checkbox" name="cb2" value="tidak">
  <select name="pilih"><option value="a">A</option><option value="b" selected>B</option></select>
  <textarea name="pesan">hai</textarea>
  <input type="submit" name="go" value="Kirim">
</form>
<form action="relatif" method="get"><input name="x" value="1"></form>
</body></html>`

func fixtureDocument(t *testing.T) *Document {
	t.Helper()
	u, err := url.Parse("https://example.com/dir/halaman")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return &Document{URL: u, HTML: fixtureHTML}
}

func TestExtractTextStripScript(t *testing.T) {
	d := fixtureDocument(t)
	if got := d.Text("#main"); got != "Isi tebal" {
		t.Errorf("Text(#main) = %q, mau %q", got, "Isi tebal")
	}
	if got := d.Text("body"); strings.Contains(got, "var x") {
		t.Errorf("Text(body) masih memuat script: %q", got)
	}
	if got := d.Text(".tidak-ada"); got != "" {
		t.Errorf("selector kosong = %q", got)
	}
}

func TestExtractAttrAndMeta(t *testing.T) {
	d := fixtureDocument(t)
	if got := d.Attr(".item", "data-id"); got != "1" {
		t.Errorf("Attr = %q, mau 1", got)
	}
	attrs := d.Attrs(".item", "data-id")
	if len(attrs) != 2 || attrs[0] != "1" || attrs[1] != "2" {
		t.Errorf("Attrs = %v", attrs)
	}
	meta := d.Meta()
	if meta["description"] != "desc" {
		t.Errorf("meta description = %q", meta["description"])
	}
	if meta["og:title"] != "Judul" {
		t.Errorf("meta og:title = %q", meta["og:title"])
	}
}

func TestExtractJSONLD(t *testing.T) {
	d := fixtureDocument(t)
	var v struct {
		Type string `json:"@type"`
		Name string `json:"name"`
	}
	if err := d.JSONLD(&v); err != nil {
		t.Fatalf("JSONLD: %v", err)
	}
	if v.Type != "Article" || v.Name != "Halo" {
		t.Errorf("JSON-LD = %+v", v)
	}

	empty := &Document{HTML: "<html></html>"}
	if err := empty.JSONLD(&v); !errors.Is(err, ErrNoJSONLD) {
		t.Errorf("err = %v, mau ErrNoJSONLD", err)
	}
}

func TestFormParse(t *testing.T) {
	d := fixtureDocument(t)
	f, err := d.Form("")
	if err != nil {
		t.Fatalf("Form: %v", err)
	}
	if f.Action != "https://example.com/kirim" {
		t.Errorf("Action = %q", f.Action)
	}
	if f.Method != http.MethodPost {
		t.Errorf("Method = %q", f.Method)
	}

	want := map[string]string{
		"csrf":  "tok",
		"q":     "cari",
		"cb":    "ya",
		"pilih": "b",
		"pesan": "hai",
	}
	for k, v := range want {
		if got := f.Values.Get(k); got != v {
			t.Errorf("%s = %q, mau %q", k, got, v)
		}
	}
	if got := f.Values.Get("cb2"); got != "" {
		t.Errorf("checkbox tidak dicentang ikut terkirim: %q", got)
	}
	if got := f.Values.Get("go"); got != "" {
		t.Errorf("tombol submit ikut terkirim: %q", got)
	}

	relative, err := d.Form(`form[action="relatif"]`)
	if err != nil {
		t.Fatalf("Form relatif: %v", err)
	}
	if relative.Action != "https://example.com/dir/relatif" {
		t.Errorf("action relatif = %q", relative.Action)
	}
	if relative.Method != http.MethodGet {
		t.Errorf("method default = %q, mau GET", relative.Method)
	}
}

func TestFormMissing(t *testing.T) {
	if _, err := fixtureDocument(t).Form("#tidak-ada"); !errors.Is(err, ErrNoForm) {
		t.Errorf("err = %v, mau ErrNoForm", err)
	}
}

func TestFormSubmitGET(t *testing.T) {
	var gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/form" {
			w.Write([]byte(`<html><body><form action="/cari" method="get"><input name="q" value="kucing"></form></body></html>`))
			return
		}
		gotQuery = r.URL.RawQuery
		w.Write([]byte("<html><body>hasil</body></html>"))
	}))
	defer server.Close()

	b := New(WithProfile(Profile{}))
	doc, err := b.Get(context.Background(), server.URL+"/form")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	f, err := doc.Form("")
	if err != nil {
		t.Fatalf("Form: %v", err)
	}
	f.Set("tambahan", "ya")
	res, err := f.Submit(context.Background())
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if got := res.Text("body"); got != "hasil" {
		t.Errorf("teks = %q", got)
	}
	q, _ := url.ParseQuery(gotQuery)
	if q.Get("q") != "kucing" || q.Get("tambahan") != "ya" {
		t.Errorf("query = %q", gotQuery)
	}
}

func TestFormSubmitPOST(t *testing.T) {
	var gotBody, gotType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/form" {
			w.Write([]byte(`<html><body><form action="/kirim" method="post"><input type="hidden" name="csrf" value="tok"><input name="q" value="kucing"></form></body></html>`))
			return
		}
		gotType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.Write([]byte("<html><body>ok</body></html>"))
	}))
	defer server.Close()

	b := New(WithProfile(Profile{}))
	doc, err := b.Get(context.Background(), server.URL+"/form")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	f, err := doc.Form("")
	if err != nil {
		t.Fatalf("Form: %v", err)
	}
	if _, err := f.Submit(context.Background()); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if gotType != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q", gotType)
	}
	values, _ := url.ParseQuery(gotBody)
	if values.Get("csrf") != "tok" || values.Get("q") != "kucing" {
		t.Errorf("body = %q", gotBody)
	}
}

func TestJSONLDSnapshot(t *testing.T) {
	// Pastikan decode tidak mengubah tipe angka menjadi float64 yang aneh.
	d := &Document{HTML: `<script type="application/ld+json">{"n":1}</script>`}
	var v map[string]json.RawMessage
	if err := d.JSONLD(&v); err != nil {
		t.Fatalf("JSONLD: %v", err)
	}
	if string(v["n"]) != "1" {
		t.Errorf("raw = %q", v["n"])
	}
}

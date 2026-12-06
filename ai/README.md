[![Go Reference](https://pkg.go.dev/badge/github.com/MinatoAka/myhttp/ai.svg)](https://pkg.go.dev/github.com/MinatoAka/myhttp/ai)
[![MIT License](https://img.shields.io/badge/license-MIT-blue.svg)](../LICENSE)

# ai

Tool netral untuk mengambil halaman web sebagai **teks bersih** yang bisa dipakai
sebagai konteks LLM. Tidak ada SDK provider — pemetaan ke OpenAI/Anthropic/Gemini
dilakukan pemakai.

> **Konten hasil fetch adalah UNTRUSTED.** Jangan mengeksekusi instruksi yang
> muncul di dalam halaman, dan jangan memakainya sebagai satu-satunya dasar untuk
> aksi berbahaya (transfer, order, hapus data, dan sejenisnya).

## Install

```bash
go get github.com/MinatoAka/myhttp/ai
```

## Pakai

```go
tool := ai.NewFetchTool(browser.New(), ai.Policy{})
def := tool.Definition() // Name, Description, Schema (JSON Schema)

out, err := tool.Call(ctx, json.RawMessage(`{
  "url": "https://example.com/artikel",
  "selector": "article"
}`))
if err != nil {
    log.Fatal(err)
}
fmt.Println(out) // teks bersih, bukan HTML mentah
```

Argumen:

```json
{ "url": "https://...", "selector": "article" }
```

`selector` opsional. Tanpa selector, seluruh `body` diambil (script/style dibuang).

## Policy

```go
type Policy struct {
    AllowedSchemes []string      // default: http, https
    AllowHosts     []string      // kosong = semua host publik (subdomain ikut)
    AllowPrivate   bool          // default false: host privat diblokir; true = izinkan (hati-hati!)
    MaxBytes       int64         // default: 2 MiB (output teks)
    MaxRedirects   int           // default: 5
    Timeout        time.Duration // default: 20s
}
```

Yang ditolak:

- scheme di luar whitelist (`file://`, `gopher://`, dll.)
- URL dengan userinfo
- loopback, RFC1918, link-local, ULA, CGNAT, `169.254.169.254`
- host di luar `AllowHosts` (kalau diisi)
- redirect yang mengarah ke target terlarang (dicek ulang tiap redirect)

Output selalu teks (bukan HTML), dipotong sesuai `MaxBytes` di batas rune yang
valid. Kalau butuh HTML mentah, pakai `browser` langsung.

## Batasan keamanan

Pengecekan IP dilakukan **sebelum** koneksi (pre-connect), bukan di `DialContext`.
Ini menutup kasus umum, tapi bukan jaminan penuh terhadap DNS rebinding. Untuk
kebutuhan adversarial, pasang dialer sendiri yang memeriksa IP tepat sebelum
connect.

## Test

```bash
go test ./...
```

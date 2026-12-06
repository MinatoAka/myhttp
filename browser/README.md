[![Go Reference](https://pkg.go.dev/badge/github.com/MinatoAka/myhttp/browser.svg)](https://pkg.go.dev/github.com/MinatoAka/myhttp/browser)
[![MIT License](https://img.shields.io/badge/license-MIT-blue.svg)](../LICENSE)

# browser

HTTP browser helper + WebSocket client untuk Go. Dibangun di atas
[`myhttp`](https://pkg.go.dev/github.com/MinatoAka/myhttp), jadi retry, rate limit,
timeout, User-Agent, DoH, proxy, dan cookie jar tetap satu jalur.

Modul ini **bukan** anti-detect dan **tidak** menjalankan JavaScript. Profile hanya
menyamakan header (UA + Client Hints), bukan fingerprint TLS/JS.

## Install

```bash
go get github.com/MinatoAka/myhttp/browser
```

## Fetch HTML

```go
b := browser.New(
    browser.WithProfile(browser.ChromeDesktop),
    browser.WithMaxBody(5<<20),
)
defer b.Close()

doc, err := b.Get(ctx, "https://example.com/artikel")
if err != nil {
    log.Fatal(err)
}
fmt.Println(doc.Status)
fmt.Println(doc.Text("article"))
fmt.Println(doc.Attr(`meta[name="description"]`, "content"))
```

`Get` mengembalikan `Document` walau status non-2xx; pemanggil yang memutuskan.
Body dibatasi `WithMaxBody` (default 5 MiB) dan charset non-UTF-8
(ISO-8859-1/Windows-1252) didecode otomatis.

## Session

```go
sess := browser.NewSession()
sess.SetHeader("Authorization", "Bearer ...")

client := browser.New(browser.WithSession(sess))
// setelah login:
_ = sess.Save("session.json") // permission 0600

loaded, err := browser.LoadSession("session.json")
```

`LoadSession` menolak file yang bisa dibaca user lain (permission lebih longgar
dari `0600`). Jangan pernah mencatat isi session ke log.

Cookie jar bawaan sengaja sederhana: domain/path/secure/expiry, **tanpa** Public
Suffix List. Untuk isolasi cookie tingkat browser, pakai implementasi lain lewat
`myhttp.WithCookieJar`.

## Form

```go
f, err := doc.Form("form#login")
if err != nil {
    log.Fatal(err)
}
f.Set("username", "aku").Set("password", "rahasia")
res, err := f.Submit(ctx)
```

Hidden input dan CSRF token ikut terkirim. `action` relatif di-resolve ke URL
absolut. Submit POST tidak di-retry.

## WebSocket

Client-only, tanpa server handler di API publik. Handshake memakai transport
`myhttp` lewat `HTTPClient()`, jadi DoH/proxy/TLS/cookie jar ikut terbawa.

```go
client := myhttp.New(myhttp.WithDNS(""))
dialer := browser.NewWSDialer(client,
    browser.WithWSHeader(http.Header{"X-Token": {"..."}}),
    browser.WithWSSubprotocols("ticker"),
    browser.WithWSReadLimit(1<<20),
)

conn, err := dialer.Dial(ctx, "wss://example.com/ws")
if err != nil {
    log.Fatal(err)
}
defer conn.CloseNow()

typ, data, err := conn.Read(ctx)
_ = conn.Write(ctx, browser.WSText, []byte(`{"subscribe":"..."}`))
```

### Reconnect

```go
err := dialer.Run(ctx, wsURL, browser.WSRunConfig{
    Backoff:      browser.WSBackoff{Min: time.Second, Max: 30 * time.Second},
    PingInterval: 30 * time.Second,
    PingTimeout:  10 * time.Second,
}, func(ctx context.Context, conn *browser.WSConn) error {
    // Auth + subscribe + recover di sini.
    // Kembalikan browser.ErrWSStop untuk berhenti normal.
    for {
        _, msg, err := conn.Read(ctx)
        if err != nil {
            return err
        }
        _ = msg
    }
})
```

Catatan penting:

- `Run` hanya reconnect. Auth, subscribe, dan `recover: true` + `offset` terakhir
  adalah tanggung jawab handler.
- Ping periodik membutuhkan `Read` yang berjalan bersamaan. Kalau handler tidak
  membaca, ping akan timeout dan koneksi ditutup untuk memicu reconnect.
- `ErrWSStop` → `Run` return `nil`. Context cancel → `Run` return `ctx.Err()`.
- Backoff reset ke `Min` setelah dial sukses. `MaxAttempts` hanya membatasi
  kegagalan dial berturut-turut; `0` berarti tanpa batas.
- Retry/rate limit `myhttp` hanya berlaku untuk handshake, bukan frame.
- Data pasar harus di-decode sebagai string/`json.Number`, dan freshness dicek
  lewat `epoch`/`offset`. Jangan memakai harga basi.

## Batasan

- Tanpa Chromium/JS rendering, screenshot, PDF, atau localStorage.
- Tidak melewati CAPTCHA, Cloudflare, atau anti-bot.
- Tidak ada auto-resubscribe atau protokol aplikasi di atas WebSocket.
- Profile tidak mengubah TLS/JS fingerprint.

## Test

Semua test offline (httptest + WebSocket server lokal):

```bash
go test ./...
```

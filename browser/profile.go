// Package browser — HTTP + WebSocket client untuk kebutuhan browsing dan
// streaming data. Bukan anti-detect: profile hanya menyamakan header, tidak
// mengubah fingerprint TLS atau JavaScript.
package browser

import (
	"net/http"
)

// Profile — kumpulan User-Agent dan header yang konsisten satu sama lain.
// Profile tidak mengubah TLS/JS fingerprint dan tidak menjamin lolos anti-bot.
type Profile struct {
	Name      string
	UserAgent string
	Language  string
	Headers   http.Header
}

// Apply mengisi header request yang belum diisi. Header eksplisit dari pemanggil
// selalu menang supaya profile tidak menimpa konfigurasi manual.
func (p Profile) Apply(req *http.Request) {
	if req == nil {
		return
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	if p.UserAgent != "" && req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", p.UserAgent)
	}
	if p.Language != "" && req.Header.Get("Accept-Language") == "" {
		req.Header.Set("Accept-Language", p.Language)
	}
	for k, values := range p.Headers {
		if req.Header.Get(k) != "" {
			continue
		}
		for _, v := range values {
			req.Header.Add(k, v)
		}
	}
}

// chromeVersion dipakai bersama oleh preset supaya UA dan Client Hints konsisten.
const chromeVersion = "142.0.0.0"

// chromeMajor adalah versi mayor yang muncul di Sec-CH-UA.
const chromeMajor = "142"

func headers(kv ...string) http.Header {
	h := make(http.Header, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

var (
	// ChromeDesktop — preset Chrome desktop (Windows).
	ChromeDesktop = Profile{
		Name:      "chrome-desktop",
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + chromeVersion + " Safari/537.36",
		Language:  "en-US,en;q=0.9",
		Headers: headers(
			"Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8",
			"Sec-CH-UA", `"Chromium";v="`+chromeMajor+`", "Google Chrome";v="`+chromeMajor+`", "Not_A Brand";v="99"`,
			"Sec-CH-UA-Mobile", "?0",
			"Sec-CH-UA-Platform", `"Windows"`,
			"Sec-Fetch-Dest", "document",
			"Sec-Fetch-Mode", "navigate",
			"Sec-Fetch-Site", "none",
			"Sec-Fetch-User", "?1",
			"Upgrade-Insecure-Requests", "1",
		),
	}

	// SafariIOS — preset Safari di iPhone.
	SafariIOS = Profile{
		Name:      "safari-ios",
		UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.6 Mobile/15E148 Safari/604.1",
		Language:  "en-US,en;q=0.9",
		Headers: headers(
			"Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
			"Sec-Fetch-Dest", "document",
			"Sec-Fetch-Mode", "navigate",
			"Sec-Fetch-Site", "none",
			"Upgrade-Insecure-Requests", "1",
		),
	}

	// AndroidChrome — preset Chrome di Android.
	AndroidChrome = Profile{
		Name:      "android-chrome",
		UserAgent: "Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + chromeVersion + " Mobile Safari/537.36",
		Language:  "en-US,en;q=0.9",
		Headers: headers(
			"Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8",
			"Sec-CH-UA", `"Chromium";v="`+chromeMajor+`", "Google Chrome";v="`+chromeMajor+`", "Not_A Brand";v="99"`,
			"Sec-CH-UA-Mobile", "?1",
			"Sec-CH-UA-Platform", `"Android"`,
			"Sec-Fetch-Dest", "document",
			"Sec-Fetch-Mode", "navigate",
			"Sec-Fetch-Site", "none",
			"Sec-Fetch-User", "?1",
			"Upgrade-Insecure-Requests", "1",
		),
	}
)

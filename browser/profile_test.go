package browser

import (
	"net/http"
	"strings"
	"testing"
)

func TestProfileApply(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	ChromeDesktop.Apply(req)

	if ua := req.Header.Get("User-Agent"); ua != ChromeDesktop.UserAgent {
		t.Errorf("UA = %q, mau %q", ua, ChromeDesktop.UserAgent)
	}
	if req.Header.Get("Accept-Language") != ChromeDesktop.Language {
		t.Errorf("Accept-Language = %q", req.Header.Get("Accept-Language"))
	}
	if req.Header.Get("Sec-CH-UA-Mobile") != "?0" {
		t.Errorf("Sec-CH-UA-Mobile = %q, mau ?0", req.Header.Get("Sec-CH-UA-Mobile"))
	}
}

func TestProfileDoesNotOverride(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	req.Header.Set("User-Agent", "manual/1.0")
	req.Header.Set("Accept-Language", "id-ID")
	req.Header.Set("Accept", "text/plain")

	ChromeDesktop.Apply(req)

	if ua := req.Header.Get("User-Agent"); ua != "manual/1.0" {
		t.Errorf("UA tertimpa: %q", ua)
	}
	if lang := req.Header.Get("Accept-Language"); lang != "id-ID" {
		t.Errorf("Accept-Language tertimpa: %q", lang)
	}
	if accept := req.Header.Get("Accept"); accept != "text/plain" {
		t.Errorf("Accept tertimpa: %q", accept)
	}
}

func TestProfilePresetConsistency(t *testing.T) {
	tests := []struct {
		name    string
		profile Profile
		mobile  string
	}{
		{"chrome", ChromeDesktop, "?0"},
		{"android", AndroidChrome, "?1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.profile.UserAgent, "Chrome/"+chromeVersion) {
				t.Errorf("UA %q tidak memuat versi Chrome %s", tt.profile.UserAgent, chromeVersion)
			}
			if hints := tt.profile.Headers.Get("Sec-CH-UA"); !strings.Contains(hints, `v="`+chromeMajor+`"`) {
				t.Errorf("Sec-CH-UA %q tidak konsisten dengan UA", hints)
			}
			if got := tt.profile.Headers.Get("Sec-CH-UA-Mobile"); got != tt.mobile {
				t.Errorf("Sec-CH-UA-Mobile = %q, mau %q", got, tt.mobile)
			}
		})
	}

	if !strings.Contains(SafariIOS.UserAgent, "Safari/") {
		t.Errorf("UA SafariIOS tidak valid: %q", SafariIOS.UserAgent)
	}
}

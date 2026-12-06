package browser

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// selection — parse HTML sekali per Document.
func (d *Document) selection() *goquery.Document {
	if d == nil {
		return nil
	}
	d.once.Do(func() {
		d.query, d.parseErr = goquery.NewDocumentFromReader(strings.NewReader(d.HTML))
	})
	return d.query
}

func (d *Document) find(sel string) *goquery.Selection {
	q := d.selection()
	if q == nil {
		return nil
	}
	if strings.TrimSpace(sel) == "" {
		sel = "body"
	}
	return q.Find(sel)
}

// Text — teks dari semua elemen yang cocok, tanpa script/style. Selector kosong
// berarti seluruh body.
func (d *Document) Text(sel string) string {
	s := d.find(sel)
	if s == nil || s.Length() == 0 {
		return ""
	}
	clone := s.Clone()
	clone.Find("script, style, noscript").Remove()
	return strings.TrimSpace(clone.Text())
}

// Attr — nilai atribut dari elemen pertama yang cocok.
func (d *Document) Attr(sel, name string) string {
	s := d.find(sel)
	if s == nil {
		return ""
	}
	v, _ := s.First().Attr(name)
	return v
}

// Attrs — semua nilai atribut dari elemen yang cocok.
func (d *Document) Attrs(sel, name string) []string {
	s := d.find(sel)
	if s == nil {
		return nil
	}
	var out []string
	s.Each(func(_ int, item *goquery.Selection) {
		if v, ok := item.Attr(name); ok {
			out = append(out, v)
		}
	})
	return out
}

// Meta — kumpulan meta[name] dan meta[property] beserta content-nya.
// Key dinormalisasi ke huruf kecil.
func (d *Document) Meta() map[string]string {
	out := make(map[string]string)
	q := d.selection()
	if q == nil {
		return out
	}
	q.Find("meta").Each(func(_ int, s *goquery.Selection) {
		key := s.AttrOr("name", "")
		if key == "" {
			key = s.AttrOr("property", "")
		}
		if key == "" {
			return
		}
		if _, exists := out[strings.ToLower(key)]; !exists {
			out[strings.ToLower(key)] = s.AttrOr("content", "")
		}
	})
	return out
}

// JSONLD — decode script JSON-LD pertama yang tidak kosong ke v.
func (d *Document) JSONLD(v any) error {
	q := d.selection()
	if q == nil {
		return ErrNoJSONLD
	}
	var lastErr error
	found := false
	q.Find(`script[type="application/ld+json"]`).EachWithBreak(func(_ int, s *goquery.Selection) bool {
		raw := strings.TrimSpace(s.Text())
		if raw == "" {
			return true
		}
		found = true
		if err := json.Unmarshal([]byte(raw), v); err != nil {
			lastErr = fmt.Errorf("browser: decode JSON-LD: %w", err)
			return false
		}
		return false
	})
	if lastErr != nil {
		return lastErr
	}
	if !found {
		return ErrNoJSONLD
	}
	return nil
}

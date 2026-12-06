package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Form — form HTML yang sudah diparse.
type Form struct {
	Action string
	Method string
	Values url.Values

	browser *Browser
}

// Form — ambil form pertama yang cocok dengan selector. Selector kosong
// memakai "form".
func (d *Document) Form(sel string) (*Form, error) {
	q := d.selection()
	if q == nil {
		return nil, ErrNoForm
	}
	if strings.TrimSpace(sel) == "" {
		sel = "form"
	}
	s := q.Find(sel).First()
	if s.Length() == 0 {
		return nil, ErrNoForm
	}

	method := strings.ToUpper(strings.TrimSpace(s.AttrOr("method", "")))
	if method == "" {
		method = http.MethodGet
	}

	action := strings.TrimSpace(s.AttrOr("action", ""))
	if action == "" || action == "#" {
		action = ""
	}
	if d.URL != nil {
		base := d.URL
		if action == "" {
			action = base.String()
		} else if u, err := base.Parse(action); err == nil {
			action = u.String()
		}
	}

	f := &Form{
		Action:  action,
		Method:  method,
		Values:  make(url.Values),
		browser: d.browser,
	}
	s.Find("input, select, textarea").Each(func(_ int, item *goquery.Selection) {
		f.collect(item)
	})
	return f, nil
}

func (f *Form) collect(s *goquery.Selection) {
	if s.Is("[disabled]") {
		return
	}
	name := s.AttrOr("name", "")
	if name == "" {
		return
	}

	switch goquery.NodeName(s) {
	case "input":
		typ := strings.ToLower(s.AttrOr("type", "text"))
		switch typ {
		case "submit", "reset", "button", "file", "image":
			return // tidak ikut terkirim tanpa aksi user
		case "checkbox", "radio":
			if !s.Is("[checked]") {
				return
			}
			f.Values.Add(name, s.AttrOr("value", "on"))
		default:
			f.Values.Add(name, s.AttrOr("value", ""))
		}
	case "select":
		options := s.Find("option")
		selected := options.Filter("[selected]")
		if selected.Length() == 0 {
			selected = options.First()
		}
		selected.Each(func(_ int, opt *goquery.Selection) {
			if opt.Is("[disabled]") {
				return
			}
			value, ok := opt.Attr("value")
			if !ok {
				value = strings.TrimSpace(opt.Text())
			}
			f.Values.Add(name, value)
		})
	case "textarea":
		f.Values.Add(name, s.Text())
	}
}

// Set — set nilai form. Nilai lama untuk key itu diganti.
func (f *Form) Set(k, v string) *Form {
	if f.Values == nil {
		f.Values = make(url.Values)
	}
	f.Values.Set(k, v)
	return f
}

// Submit — kirim form dengan context. GET memakai query string, method lain
// memakai body application/x-www-form-urlencoded.
func (f *Form) Submit(ctx context.Context) (*Document, error) {
	if f == nil || f.browser == nil {
		return nil, fmt.Errorf("browser: form tidak terikat ke Browser")
	}

	if strings.EqualFold(f.Method, http.MethodGet) {
		u, err := url.Parse(f.Action)
		if err != nil {
			return nil, fmt.Errorf("browser: URL form tidak valid: %w", err)
		}
		q := u.Query()
		for k, values := range f.Values {
			for _, v := range values {
				q.Add(k, v)
			}
		}
		u.RawQuery = q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("browser: bikin request form: %w", err)
		}
		return f.browser.do(req)
	}

	body := f.Values.Encode()
	req, err := http.NewRequestWithContext(ctx, f.Method, f.Action, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("browser: bikin request form: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return f.browser.do(req)
}

package browser

import "errors"

var (
	// ErrBodyTooLarge — response body melebihi batas MaxBody.
	ErrBodyTooLarge = errors.New("browser: response body melebihi batas")

	// ErrNoForm — selector tidak menemukan elemen form.
	ErrNoForm = errors.New("browser: elemen form tidak ditemukan")

	// ErrNoJSONLD — tidak ada script JSON-LD yang bisa dibaca.
	ErrNoJSONLD = errors.New("browser: JSON-LD tidak ditemukan")

	// ErrWSScheme — URL WebSocket bukan ws/wss.
	ErrWSScheme = errors.New("browser: skema websocket harus ws atau wss")

	// ErrSessionPermissions — file session bisa dibaca user lain.
	ErrSessionPermissions = errors.New("browser: permission file session terlalu terbuka (butuh 0600)")
)

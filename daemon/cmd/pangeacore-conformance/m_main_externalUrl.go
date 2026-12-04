package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"

// src/main/externalUrl.ts -> daemon/desktopcore/app/externalurl.go
func init() {
	registerPure("main/externalUrl.constants", func([]any) (any, error) {
		return map[string]any{"ALLOWED_EXTERNAL_HOSTS": app.AllowedExternalHosts}, nil
	})
	registerPure("main/externalUrl.isSafeExternalUrl", func(a []any) (any, error) {
		// typeof url !== "string" is refused before any parsing.
		url, ok := arg(a, 0).(string)
		return ok && app.IsSafeExternalURL(url), nil
	})
}

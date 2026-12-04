package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/authFiles.ts -> daemon/desktopcore/store/authfiles.go
func init() {
	registerPure("main/authFiles.AUTH_FILE_NAMES", func([]any) (any, error) {
		// Ordered: the test walks Object.values(AUTH_FILE_NAMES).
		names := clientkit.NewOrderedJSObject()
		for _, f := range store.AuthFileNames {
			names.Set(f.Key, f.Name)
		}
		return names, nil
	})
}

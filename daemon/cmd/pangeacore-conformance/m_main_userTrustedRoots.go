package main

import (
	"errors"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/userTrustedRoots.ts -> daemon/desktopcore/store/usertrustedroots.go
//
// A test's read callback cannot cross the bridge, so the adapter calls it
// (bundled, then system) and forwards the two lists, or null when it threw.
// With no callback, Go reads the OS stores itself.
func init() {
	registerPure("main/userTrustedRoots.userTrustedRootsPem", func(a []any) (any, error) {
		stores := arg(a, 0)
		if stores == clientkit.Undefined {
			return store.UserTrustedRootsPEM(nil), nil
		}
		return store.UserTrustedRootsPEM(func(which string) ([]string, error) {
			m, ok := stores.(map[string]any)
			if !ok {
				return nil, errors.New("the read callback threw")
			}
			list, ok := m[which].([]any)
			if !ok {
				return nil, errors.New("not an array") // .map/.filter would throw
			}
			pems := make([]string, len(list))
			for i, e := range list {
				s, ok := e.(string)
				if !ok {
					return nil, errors.New("not a string") // .replace would throw
				}
				pems[i] = s
			}
			return pems, nil
		}), nil
	})
}

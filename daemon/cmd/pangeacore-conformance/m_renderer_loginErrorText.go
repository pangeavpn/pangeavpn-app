package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/loginErrorText.ts -> daemon/internal/clientkit/view/login_error_text.go
func init() {
	registerPure("renderer/loginErrorText.loginErrorText", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			return view.LoginErrorText(str(args, 0), t), nil
		})
	})
}

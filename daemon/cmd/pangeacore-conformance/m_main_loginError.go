package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"

// src/main/loginError.ts -> daemon/desktopcore/app/loginerror.go
//
// The adapter reads the thrown value's JS shape (instanceof Error and the
// typeof of each field) and sends that; Go classifies it.
func init() {
	registerPure("main/loginError.classifyLoginError", func(a []any) (any, error) {
		in, _ := arg(a, 0).(map[string]any)
		f := app.LoginFailure{}
		f.IsError, _ = in["isError"].(bool)
		f.Name, _ = in["name"].(string)
		if s, ok := in["message"].(string); ok {
			f.Message = &s
		}
		if n, ok := in["status"].(float64); ok {
			f.Status = &n
		}
		if s, ok := in["code"].(string); ok {
			f.Code = &s
		}
		return string(app.ClassifyLoginError(f)), nil
	})
}

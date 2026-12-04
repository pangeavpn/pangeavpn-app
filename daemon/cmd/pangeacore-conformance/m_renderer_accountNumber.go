package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/accountNumber.ts -> daemon/internal/clientkit/view/account_number.go
func init() {
	registerPure("renderer/accountNumber.normalizeAccountNumber", func(a []any) (any, error) {
		return view.NormalizeAccountNumber(str(a, 0)), nil
	})
	registerPure("renderer/accountNumber.formatSignInCodeInput", func(a []any) (any, error) {
		return view.FormatSignInCodeInput(str(a, 0)), nil
	})
	registerPure("renderer/accountNumber.formatAccountNumberInput", func(a []any) (any, error) {
		return view.FormatAccountNumberInput(str(a, 0)), nil
	})
}

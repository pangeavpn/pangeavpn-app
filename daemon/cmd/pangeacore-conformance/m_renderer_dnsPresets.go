package main

import (
	"fmt"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// src/renderer/dnsPresets.ts -> daemon/internal/clientkit/view/dns_presets.go
func init() {
	registerPure("renderer/dnsPresets.constants", func([]any) (any, error) {
		presets := []any{}
		for _, preset := range view.DNSPresets {
			presets = append(presets, []any{preset.Name, preset.Servers})
		}
		return presets, nil
	})
	registerPure("renderer/dnsPresets.dnsChoiceFor", func(a []any) (any, error) {
		return view.DNSChoiceFor(rvStrings(arg(a, 0))), nil
	})
	registerPure("renderer/dnsPresets.dnsServersFor", func(a []any) (result any, err error) {
		defer func() {
			if r := recover(); r != nil {
				result, err = nil, &ErrorReply{Kind: "TypeError", Message: fmt.Sprint(r)}
			}
		}()
		if servers, ok := view.DNSServersFor(str(a, 0)); ok {
			return servers, nil
		}
		return nil, nil
	})
}

// rvStrings reads a JS string array (the renderer view ports share it);
// anything else is empty, and non-strings inside it are "".
func rvStrings(v any) []string {
	list, _ := v.([]any)
	out := make([]string, len(list))
	for i, item := range list {
		out[i], _ = item.(string)
	}
	return out
}

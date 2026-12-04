package main

import (
	"context"
	"encoding/json"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
)

// src/main/hubTransport.ts -> daemon/desktopcore/hub/transport.go
func init() {
	registerPure("main/hubTransport.constants", func([]any) (any, error) {
		return map[string]any{"DOH_TLS_OPTIONS": map[string]any{
			"servername":         hub.DoHTLSServerName,
			"rejectUnauthorized": hub.DoHTLSRejectUnauthorized,
		}}, nil
	})
	registerPure("main/hubTransport.parseConnectStatus", func(a []any) (any, error) {
		return hub.ParseConnectStatus(str(a, 0))
	})
	registerOp("main/hubTransport.fetchViaConnectProxy", func(ctx context.Context, _ *Session, raw json.RawMessage) (any, error) {
		var a struct {
			ProxyPort     int         `json:"proxyPort"`
			IP            string      `json:"ip"`
			Hostname      string      `json:"hostname"`
			RequestPath   string      `json:"requestPath"`
			Method        string      `json:"method"`
			Headers       [][2]string `json:"headers"`
			Body          string      `json:"body"`
			TimeoutMs     *float64    `json:"timeoutMs"`
			CA            string      `json:"ca"`
			ProxyUsername string      `json:"proxyUsername"`
			ProxyPassword string      `json:"proxyPassword"`
			// The signal was already aborted when the call was made: a cancel
			// sent alongside could reach Go before this request registers.
			Aborted bool `json:"aborted"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		if a.Aborted {
			aborted, cancel := context.WithCancel(ctx)
			cancel()
			ctx = aborted
		}
		headers := make([]hub.Header, len(a.Headers))
		for i, h := range a.Headers {
			headers[i] = hub.Header{Name: h[0], Value: h[1]}
		}
		resp, err := hub.FetchViaConnectProxy(ctx, a.ProxyPort, a.IP, a.Hostname, a.RequestPath, hub.ConnectProxyOptions{
			Method:        a.Method,
			Headers:       headers,
			Body:          a.Body,
			TimeoutMs:     a.TimeoutMs,
			CA:            a.CA,
			ProxyUsername: a.ProxyUsername,
			ProxyPassword: a.ProxyPassword,
		})
		if err != nil {
			return nil, err
		}
		pairs := make([]any, len(resp.Headers))
		for i, h := range resp.Headers {
			pairs[i] = []any{h[0], h[1]}
		}
		return map[string]any{"status": resp.Status, "headers": pairs, "body": resp.Body}, nil
	})
}

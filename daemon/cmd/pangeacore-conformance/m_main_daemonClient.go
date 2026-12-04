package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

// src/main/daemonClient.ts -> daemon/desktopcore/daemonclient.go
//
// One Go client per TS instance, so connection reuse (or its absence) shows
// up across calls exactly as it would in the app.
type daemonClientState struct {
	mu     sync.Mutex
	tokens []string
	roots  string
	client *desktopcore.DaemonClient
}

func init() {
	registerOp("main/daemonClient", func(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
		var a struct {
			ClientID                int             `json:"clientId"`
			BaseURL                 string          `json:"baseUrl"`
			Tokens                  []string        `json:"tokens"`
			SignRequests            *bool           `json:"signRequests"`
			DefaultRequestTimeoutMs int             `json:"defaultRequestTimeoutMs"`
			UserRoots               string          `json:"userRoots"`
			Method                  string          `json:"method"`
			Params                  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		st := s.Object(fmt.Sprintf("daemonClient/%d", a.ClientID), func() any {
			st := &daemonClientState{}
			st.client = desktopcore.NewDaemonClient(a.BaseURL,
				func(context.Context) ([]string, error) {
					st.mu.Lock()
					defer st.mu.Unlock()
					return st.tokens, nil
				},
				desktopcore.DaemonClientOptions{
					DefaultRequestTimeout: time.Duration(a.DefaultRequestTimeoutMs) * time.Millisecond,
					SignRequests:          a.SignRequests,
					UserRoots: func() string {
						st.mu.Lock()
						defer st.mu.Unlock()
						return st.roots
					},
				})
			return st
		}).(*daemonClientState)
		st.mu.Lock()
		st.tokens, st.roots = a.Tokens, a.UserRoots
		st.mu.Unlock()

		var p struct {
			ProfileID string `json:"profileId"`
			desktopcore.ConnectOptions
			desktopcore.DisconnectOptions
		}
		if len(a.Params) > 0 {
			if err := json.Unmarshal(a.Params, &p); err != nil {
				return nil, err
			}
		}
		c := st.client
		switch a.Method {
		case "getStatus":
			var out json.RawMessage
			err := c.Do(ctx, "GET", "/status", nil, 0, &out)
			return out, err
		case "connect":
			return c.Connect(ctx, p.ProfileID, p.ConnectOptions)
		case "switch":
			return c.Switch(ctx, p.ProfileID, p.ConnectOptions)
		case "disconnect":
			return c.Disconnect(ctx, p.DisconnectOptions)
		case "ping":
			return c.Ping(ctx), nil
		}
		return nil, fmt.Errorf("daemonClient.%s is not ported", a.Method)
	})
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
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
	registerPure("main/daemonClient.signedAuthorization", func(a []any) (any, error) {
		return desktopcore.SignedAuthorization(str(a, 0), str(a, 1), str(a, 2), []byte(str(a, 3)), time.Now())
	})
	registerOp("main/daemonClient", func(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
		var a struct {
			ClientID                int             `json:"clientId"`
			BaseURL                 string          `json:"baseUrl"`
			Tokens                  []string        `json:"tokens"`
			SignRequests            *bool           `json:"signRequests"`
			DefaultRequestTimeoutMs int             `json:"defaultRequestTimeoutMs"`
			HasUserRoots            bool            `json:"hasUserRoots"`
			UserRoots               string          `json:"userRoots"`
			Method                  string          `json:"method"`
			Params                  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		st := s.Object(fmt.Sprintf("daemonClient/%d", a.ClientID), func() any {
			st := &daemonClientState{}
			opts := desktopcore.DaemonClientOptions{
				DefaultRequestTimeout: time.Duration(a.DefaultRequestTimeoutMs) * time.Millisecond,
				SignRequests:          a.SignRequests,
			}
			// A test's userRoots callback runs in the adapter, which sends its
			// result with each connect and switch. Without one, Go reads this
			// user's OS stores itself (store.UserTrustedRootsPEM).
			if a.HasUserRoots {
				opts.UserRoots = func() string {
					st.mu.Lock()
					defer st.mu.Unlock()
					return st.roots
				}
			}
			st.client = desktopcore.NewDaemonClient(a.BaseURL,
				func(context.Context) ([]string, error) {
					st.mu.Lock()
					defer st.mu.Unlock()
					return st.tokens, nil
				}, opts)
			return st
		}).(*daemonClientState)
		st.mu.Lock()
		st.tokens, st.roots = a.Tokens, a.UserRoots
		st.mu.Unlock()

		var p struct {
			ProfileID string `json:"profileId"`
			desktopcore.ConnectOptions
			desktopcore.DisconnectOptions
			ID           string                           `json:"id"`
			Answer       hub.PostQuantumAnswer            `json:"answer"`
			Algorithm    string                           `json:"algorithm"`
			KEMPublicKey string                           `json:"kemPublicKey"`
			Body         desktopcore.SplitTunnelWriteBody `json:"body"`
			Current      *desktopcore.SplitTunnelConfig   `json:"current"`
			SsProfile    desktopcore.SsProxyProfile       `json:"ssProfile"`
			RealityProf  desktopcore.RealityProxyProfile  `json:"realityProfile"`
			// Numbers the TS formats itself come tagged (goBridge.ts toWire),
			// so NaN and Infinity survive the trip.
			AppPID     json.RawMessage                     `json:"appPid"`
			PkgPath    string                              `json:"pkgPath"`
			SHA256     string                              `json:"sha256"`
			Hosts      []string                            `json:"hosts"`
			KillSwitch desktopcore.EngageKillSwitchOptions `json:"killSwitch"`
			Since      json.RawMessage                     `json:"since"`
			MaxBytes   json.RawMessage                     `json:"maxBytes"`
			Profiles   json.RawMessage                     `json:"profiles"`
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
		case "pqOffer":
			return nilIfNone(c.PQOffer(ctx))
		case "pqFinish":
			return c.PQFinish(ctx, p.ID, p.Answer)
		case "pqEncapsulate":
			return nilIfNone(c.PQEncapsulate(ctx, p.Algorithm, p.KEMPublicKey))
		case "getSplitTunnel":
			return nilIfNone(c.GetSplitTunnel(ctx))
		case "setSplitTunnel":
			return nilIfNone(c.SetSplitTunnel(ctx, p.Body, p.Current))
		case "startSsProxy":
			return c.StartSsProxy(ctx, p.SsProfile)
		case "stopSsProxy":
			return c.StopSsProxy(ctx)
		case "startRealityProxy":
			return c.StartRealityProxy(ctx, p.RealityProf)
		case "stopRealityProxy":
			return c.StopRealityProxy(ctx)
		case "clearTransportMemory":
			return c.ClearTransportMemory(ctx)
		case "clearKillSwitch":
			return c.ClearKillSwitch(ctx)
		case "selfUninstall":
			pid := math.NaN() // a non-number pid serializes as null, as NaN does
			if n := numberParam(p.AppPID); n != nil {
				pid = *n
			}
			return c.SelfUninstall(ctx, pid)
		case "installUpdate":
			return nil, c.InstallUpdate(ctx, p.PkgPath, p.SHA256)
		case "permitHosts":
			return c.PermitHosts(ctx, p.Hosts)
		case "engageKillSwitch":
			return c.EngageKillSwitch(ctx, p.KillSwitch)
		case "getLogs":
			return c.GetLogs(ctx, numberParam(p.Since))
		case "getFileLogs":
			return c.GetFileLogs(ctx, numberParam(p.MaxBytes))
		case "getCrashLog":
			return c.GetCrashLog(ctx, numberParam(p.MaxBytes))
		case "getConfig":
			return c.GetConfig(ctx)
		case "setConfig":
			return c.SetConfig(ctx, p.Profiles)
		}
		return nil, fmt.Errorf("daemonClient.%s is not ported", a.Method)
	})
}

// numberParam is the value when the TS argument was a number (typeof ===
// "number"), else nil.
func numberParam(raw json.RawMessage) *float64 {
	if len(raw) == 0 {
		return nil
	}
	v, err := decodeJS(raw)
	if f, ok := v.(float64); ok && err == nil {
		return &f
	}
	return nil
}

// nilIfNone turns a nil pointer result into a JSON null, as the TS null.
func nilIfNone[T any](v *T, err error) (any, error) {
	if err != nil || v == nil {
		return nil, err
	}
	return v, nil
}

package desktopcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	"net"
	"runtime"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/driftmap"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/i18n"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/vectors"
)

func (c *Core) methods() map[string]method {
	return map[string]method{
		// The shell's side of host.Host: answers to "host.call" events that
		// carry an id, and things the OS did on its own.
		"host.reply": func(_ context.Context, args json.RawMessage) (any, error) {
			var r host.Reply
			if err := decodeArgs(args, &r); err != nil {
				return nil, err
			}
			c.host.Answer(r)
			return nil, nil
		},
		"host.event": func(_ context.Context, args json.RawMessage) (any, error) {
			var e host.Event
			if err := decodeArgs(args, &e); err != nil {
				return nil, err
			}
			c.host.Dispatch(e)
			return nil, nil
		},
		// The shell is up: start the main-process port (mainprocess.go).
		"app.ready": func(_ context.Context, args json.RawMessage) (any, error) {
			return c.appReady(args)
		},
		"core.info": func(context.Context, json.RawMessage) (any, error) {
			return map[string]string{"version": c.version, "os": runtime.GOOS, "arch": runtime.GOARCH}, nil
		},
		// The map's geometry is computed here once so every shell draws the
		// same coastline the Electron renderer drew.
		"view.driftMap": func(context.Context, json.RawMessage) (any, error) {
			return driftmap.Build(), nil
		},
		"view.vectors": func(context.Context, json.RawMessage) (any, error) {
			return vectors.JSON(), nil
		},
		"i18n.locales": func(context.Context, json.RawMessage) (any, error) {
			return i18n.Locales, nil
		},
		// The shells resolve static labels from the catalogue; anything with a
		// plural form or a parameter goes through i18n.t, so the CLDR rules
		// live in one place.
		"i18n.catalog": func(_ context.Context, args json.RawMessage) (any, error) {
			var a struct {
				Stored string `json:"stored"`
				OS     string `json:"os"`
			}
			if err := decodeArgs(args, &a); err != nil {
				return nil, err
			}
			locale := i18n.ResolveLocale(a.Stored, a.OS)
			return map[string]any{
				"locale":   locale,
				"dir":      i18n.Meta(locale).Dir,
				"messages": i18n.Catalog(locale),
				"main":     i18n.MainCatalog(locale),
			}, nil
		},
		"i18n.t": func(_ context.Context, args json.RawMessage) (any, error) {
			var a struct {
				Locale i18n.Locale    `json:"locale"`
				Key    string         `json:"key"`
				Params map[string]any `json:"params"`
			}
			if err := decodeArgs(args, &a); err != nil {
				return nil, err
			}
			return i18n.T(a.Locale, a.Key, a.Params), nil
		},
		"daemon.ping": func(ctx context.Context, _ json.RawMessage) (any, error) {
			return map[string]bool{"reachable": c.daemon.Ping(ctx)}, nil
		},
		"daemon.status": func(ctx context.Context, _ json.RawMessage) (any, error) {
			return c.daemon.GetStatus(ctx)
		},
		"daemon.connect": func(ctx context.Context, args json.RawMessage) (any, error) {
			var body connectBody
			if err := decodeArgs(args, &body); err != nil {
				return nil, err
			}
			if body.ProfileID == "" {
				return nil, &callError{Code: CodeBadArguments, Message: "profileId is required"}
			}
			return c.daemon.Connect(ctx, body.ProfileID, body.ConnectOptions)
		},
		"daemon.switch": func(ctx context.Context, args json.RawMessage) (any, error) {
			var body connectBody
			if err := decodeArgs(args, &body); err != nil {
				return nil, err
			}
			if body.ProfileID == "" {
				return nil, &callError{Code: CodeBadArguments, Message: "profileId is required"}
			}
			return c.daemon.Switch(ctx, body.ProfileID, body.ConnectOptions)
		},
		"daemon.disconnect": func(ctx context.Context, args json.RawMessage) (any, error) {
			var opts DisconnectOptions
			if err := decodeArgs(args, &opts); err != nil {
				return nil, err
			}
			return c.daemon.Disconnect(ctx, opts)
		},
		"status.watch": func(_ context.Context, args json.RawMessage) (any, error) {
			var opts struct {
				IntervalMs int `json:"intervalMs"`
			}
			if err := decodeArgs(args, &opts); err != nil {
				return nil, err
			}
			interval := time.Duration(opts.IntervalMs) * time.Millisecond
			if interval == 0 {
				interval = defaultStatusInterval
			}
			if interval < minStatusInterval {
				interval = minStatusInterval
			}
			c.watchStatus(interval)
			return struct{}{}, nil
		},
		"status.unwatch": func(context.Context, json.RawMessage) (any, error) {
			c.mu.Lock()
			if c.stopWatch != nil {
				c.stopWatch()
				c.stopWatch = nil
			}
			c.mu.Unlock()
			return struct{}{}, nil
		},
	}
}

// plannedMethods are the rest of the Electron main process's surface. Each
// names where the logic lives today, so the port pulls it out of the mobile
// core (daemon/mobile, android||ios only) rather than rewriting it. Calling
// one returns not_ported until it moves into methods().
var plannedMethods = map[string]string{
	"account.login":          "daemon/mobile/login.go",
	"account.logout":         "daemon/mobile/account.go Deregister",
	"account.delete":         "daemon/mobile/account.go DeleteAccount",
	"account.subscription":   "daemon/mobile/subscription.go",
	"account.wipe":           "daemon/mobile/account.go Wipe",
	"devices.list":           "daemon/mobile/devicelist.go",
	"devices.rename":         "daemon/mobile/devicename.go",
	"servers.list":           "daemon/mobile/servercache.go",
	"session.prepare":        "daemon/mobile/profile.go + multihop.go",
	"session.switch":         "apps/desktop/src/main/main.ts switchServer",
	"userRoots.share":        "apps/desktop/src/main/userTrustedRoots.ts",
	"hub.status":             "daemon/mobile/hubstate.go",
	"hub.test":               "daemon/mobile/hubtest.go",
	"settings.get":           "apps/desktop/src/main/settingsFile.ts",
	"settings.set":           "apps/desktop/src/main/settingsFile.ts",
	"splitTunnel.get":        "apps/desktop/src/main/daemonClient.ts getSplitTunnel",
	"splitTunnel.set":        "apps/desktop/src/main/daemonClient.ts setSplitTunnel",
	"splitTunnel.apps":       "apps/desktop/src/main/appCatalog.ts",
	"diagnostics.send":       "daemon/mobile/diagnostics_send.go + apps/desktop/src/main/hostSnapshot.ts",
	"signin.browser.start":   "apps/desktop/src/main/loopbackCallback.ts + desktopLink.ts",
	"update.check":           "apps/desktop/src/main/autoUpdater.ts + updatePolicy.ts",
	"killswitch.clear":       "apps/desktop/src/main/daemonClient.ts clearKillSwitch",
	"panicWipe.run":          "apps/desktop/src/main/panicWipe.ts",
	"transportMemory.forget": "apps/desktop/src/main/daemonClient.ts clearTransportMemory",
}

// watchStatus polls the daemon and emits a "status" event whenever the reply
// changes, and a "daemon" event when it becomes reachable or unreachable.
// Calling it again replaces the running watcher.
func (c *Core) watchStatus(interval time.Duration) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if c.stopWatch != nil {
		c.stopWatch()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.stopWatch = cancel
	c.lastStatus = nil
	c.mu.Unlock()

	go func() {
		reachable := true
		first := true
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			st, err := c.daemon.GetStatus(ctx)
			if ctx.Err() != nil {
				return
			}
			nowReachable := err == nil
			if first || nowReachable != reachable {
				code := ""
				if err != nil {
					code = classify(err).Code
				}
				c.emit("daemon", map[string]any{"reachable": nowReachable, "code": code})
				reachable = nowReachable
			}
			first = false
			if err == nil {
				raw, mErr := json.Marshal(st)
				c.mu.Lock()
				changed := mErr == nil && !bytes.Equal(raw, c.lastStatus)
				if changed {
					c.lastStatus = raw
				}
				c.mu.Unlock()
				if changed {
					c.emit("status", json.RawMessage(raw))
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

func isConnRefused(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

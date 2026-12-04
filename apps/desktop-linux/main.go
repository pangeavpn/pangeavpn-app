//go:build linux

// Command pangeavpn is the native Linux front end: GTK4 + libadwaita through
// gotk4, linking the control plane (daemon/desktopcore) directly in-process.
// The privileged daemon stays the pangea-daemon systemd service.
package main

import (
	"os"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/session"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

const appID = "org.pangeavpn.PangeaVPN"

// version is set at build time: -ldflags "-X main.version=..."
var version = "0.0.0"

func main() {
	core := desktopcore.New(desktopcore.Options{Version: version})
	defer core.Close()

	app := adw.NewApplication(appID, gio.ApplicationFlags(0))
	app.ConnectActivate(func() { activate(app, core) })
	os.Exit(app.Run(os.Args))
}

func activate(app *adw.Application, core *desktopcore.Core) {
	// A second launch re-activates the running instance (GApplication
	// uniqueness on the session bus); just show its window.
	if win := app.ActiveWindow(); win != nil {
		win.Present()
		return
	}

	win := adw.NewApplicationWindow(&app.Application)
	win.SetTitle("PangeaVPN")
	win.SetDefaultSize(380, 640)

	toasts := adw.NewToastOverlay()
	status := adw.NewStatusPage()
	status.SetIconName("network-vpn-symbolic")

	button := gtk.NewButtonWithLabel("Connect")
	button.AddCSSClass("pill")
	button.AddCSSClass("suggested-action")
	button.SetHAlign(gtk.AlignCenter)
	status.SetChild(button)

	toolbar := adw.NewToolbarView()
	toolbar.AddTopBar(adw.NewHeaderBar())
	toolbar.SetContent(status)
	toasts.SetChild(toolbar)
	win.SetContent(toasts)

	view := session.Initial()
	render := func() {
		status.SetTitle(view.Headline())
		if view.Transport != "" {
			status.SetDescription("via " + view.Transport)
		} else {
			status.SetDescription("")
		}
		button.SetLabel(view.ButtonLabel())
		button.SetSensitive(view.CanToggle())
		if view.Active() {
			button.RemoveCSSClass("suggested-action")
			button.AddCSSClass("destructive-action")
		} else {
			button.RemoveCSSClass("destructive-action")
			button.AddCSSClass("suggested-action")
		}
	}
	render()

	// GTK is single-threaded: core calls run on goroutines and every widget
	// update is posted back with glib.IdleAdd.
	notify := func(r session.Reply) {
		if r.OK || r.Error == nil {
			return
		}
		msg := r.Error.Message
		glib.IdleAdd(func() { toasts.AddToast(adw.NewToast(msg)) })
	}

	button.ConnectClicked(func() {
		active := view.Active()
		button.SetSensitive(false)
		go func() {
			defer glib.IdleAdd(render)
			if active {
				notify(session.DecodeReply(core.Call("daemon.disconnect", []byte(`{"reason":"user"}`))))
				return
			}
			// session.prepare signs in to the hub and stores a profile with the
			// daemon; until it is ported out of daemon/mobile it answers not_ported.
			prepared := session.DecodeReply(core.Call("session.prepare", nil))
			if !prepared.OK {
				notify(prepared)
				return
			}
			notify(session.DecodeReply(core.Call("daemon.connect", prepared.Result)))
		}()
	})

	stop := make(chan struct{})
	win.ConnectCloseRequest(func() bool {
		close(stop)
		return false
	})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			raw := core.NextEvent(500 * time.Millisecond)
			if raw == nil {
				continue
			}
			glib.IdleAdd(func() {
				view = view.Apply(raw)
				render()
			})
		}
	}()
	notify(session.DecodeReply(core.Call("status.watch", []byte(`{"intervalMs":1000}`))))

	win.Present()
}

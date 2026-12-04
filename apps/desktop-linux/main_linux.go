//go:build linux

// Command pangeavpn is the Linux desktop app: GTK 4 and libadwaita over
// the shared Go core (daemon/desktopcore).
package main

import (
	"os"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/gtkui"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "0.0.0-dev"

func main() {
	os.Exit(gtkui.Run(os.Args, gtkui.Options{Version: version}))
}

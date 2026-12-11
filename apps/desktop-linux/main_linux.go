//go:build linux

// Command pangeavpn is the Linux desktop app: GTK 4 and libadwaita over
// the shared Go core (daemon/desktopcore).
package main

import (
	"io"
	"log"
	"os"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/gtkui"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "0.0.0-dev"

func main() {
	// What the shell logs goes to stderr, which an app started from a menu
	// does not have, and to the file a diagnostics report carries.
	log.SetOutput(io.MultiWriter(os.Stderr, desktopcore.OpenShellLog()))
	os.Exit(gtkui.Run(os.Args, gtkui.Options{Version: version}))
}

//go:build linux

// Command pangeavpn is the Linux desktop app: GTK 4 and libadwaita over
// the shared Go core (daemon/desktopcore).
package main

import (
	"io"
	"log"
	"os"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/gtkui"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/linuxos"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "0.0.0-dev"

func main() {
	// Before the heaps grow: see NoHugePages.
	thpErr := linuxos.NoHugePages()
	// Before GTK's renderer loads its Vulkan drivers (the window takes the
	// setting back out once it has them).
	skip := linuxos.VulkanDriversToSkip(os.Getenv, linuxos.GPUs("/sys/class/drm"), linuxos.VulkanDrivers(os.Getenv))
	if skip != "" {
		linuxos.SkipVulkanDrivers(skip)
	}
	// What the shell logs goes to stderr, which an app started from a menu
	// does not have, and to the file a diagnostics report carries.
	log.SetOutput(io.MultiWriter(os.Stderr, desktopcore.OpenShellLog()))
	if thpErr != nil {
		log.Printf("ui: huge pages stay on: %v", thpErr)
	}
	if skip != "" {
		log.Printf("ui: the screen runs on the integrated GPU: NVIDIA's Vulkan driver is not loaded (%s=%s)", linuxos.VulkanSkipVar, skip)
	}
	os.Exit(gtkui.Run(os.Args, gtkui.Options{Version: version}))
}

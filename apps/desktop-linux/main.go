// Command pangeavpn is the native Linux front end (placeholder while the
// GTK shell is written).
package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"

func main() { desktopcore.New(desktopcore.Options{}).Close() }

package mainproc

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/auth"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonproc"
)

// The real dependencies satisfy the interfaces as they are.
var (
	_ Daemon        = (*daemonclient.DaemonClient)(nil)
	_ DaemonProcess = (*daemonproc.Manager)(nil)
	_ API           = (*api.Client)(nil)
	_ Auth          = (*auth.Store)(nil)
)

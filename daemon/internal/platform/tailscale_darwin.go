package platform

import (
	"net"
	"slices"

	"golang.org/x/sys/unix"
)

// FindTailscale reports whether the user's own Tailscale client runs, and its interface, "" until it
// has signed in. That can come back under another number, so ask each time.
func FindTailscale() (running bool, utun string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false, ""
	}
	utun = tailscaleInterfaceAmong(ifaces, func(iface net.Interface) ([]net.Addr, error) { return iface.Addrs() })
	return utun != "" || tailscaleProcessRuns(), utun
}

func tailscaleProcessRuns() bool {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	return err == nil && slices.ContainsFunc(procs, func(p unix.KinfoProc) bool {
		return isTailscaleProcess(unix.ByteSliceToString(p.Proc.P_comm[:]))
	})
}

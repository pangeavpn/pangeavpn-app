package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// macOS hands most network cards TCP in pieces of up to 64 KB, to be cut into packets there. The
// tunnel can't do that, so each such piece steered into it is refused and sent again: relayed
// Tailscale uploads fall to a tenth of their speed. The switch is for the whole Mac, and all it
// costs others is a little processor time.
const (
	tcpOffloadSwitch = "net.inet.tcp.tso"
	tcpOffloadFile   = "tcp-offload-off"
)

// tcpOffload turns the switch off and, only if it was this that did, on again. The file at note says
// it did, so a daemon that takes over from one that crashed knows as well.
type tcpOffload struct {
	note func() (string, error)
	get  func() (uint32, error)
	set  func(uint32) error
	told string // the last failure logged: it is asked every few seconds
}

var steeringOffload = &tcpOffload{
	note: func() (string, error) {
		dir, err := AppSupportDir()
		return filepath.Join(dir, tcpOffloadFile), err
	},
	get: func() (uint32, error) { return unix.SysctlUint32(tcpOffloadSwitch) },
	set: func(v uint32) error {
		if out, err := exec.Command("/usr/sbin/sysctl", "-w", fmt.Sprintf("%s=%d", tcpOffloadSwitch, v)).CombinedOutput(); err != nil {
			return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	},
}

// RestoreTCPOffload undoes what a daemon that died while steering left behind.
func RestoreTCPOffload() { steeringOffload.allow(true) }

func (o *tcpOffload) allow(allowed bool) {
	err := o.try(allowed)
	if err == nil {
		o.told = ""
	} else if err.Error() != o.told {
		o.told = err.Error()
		KillSwitchWarn("TCP offload for Tailscale's sake (allowed: %v): %v", allowed, err)
	}
}

func (o *tcpOffload) try(allowed bool) error {
	note, err := o.note()
	if err != nil {
		return err
	}
	if allowed {
		if _, err := os.Stat(note); os.IsNotExist(err) {
			return nil
		}
		if err := o.set(1); err != nil {
			return err
		}
		return os.Remove(note)
	}
	if on, err := o.get(); err != nil || on == 0 {
		return err
	}
	if err := os.WriteFile(note, nil, 0o600); err != nil {
		return err
	}
	return o.set(0)
}

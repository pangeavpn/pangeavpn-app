// Package daemonproc is a port of apps/desktop/src/main/daemonProcess.ts:
// it makes sure the privileged daemon is running, starting or repairing it
// through the Windows service, the macOS LaunchDaemon (or an admin prompt),
// the Linux systemd unit, or as a child process in development.
//
// Every OS branch is ported whatever OS the code runs on: the OS, Electron's
// answers and everything that touches the machine (processes, files, the
// clock) come in through Deps, so tests drive each branch without running
// anything, and nothing elevated ever runs in a test. Command lines are the
// TS's byte for byte; they run elevated, so their quoting must not change.
package daemonproc

import (
	"context"
	"io/fs"
	"log"
	"os"
	"os/user"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
)

// Paths is what daemonProcess.ts took from platformPaths.ts and
// resourcePaths.ts. platform.Host implements it.
type Paths interface {
	AppSupportDir() string
	TokenPath() string
	HasManagedLinuxDaemonService() bool
	EnsureUserRuntimeFiles() error
	// ResolveBundledDaemonPath is getBundledDaemonPath plus its
	// fs.existsSync check (and the native apps' locations).
	ResolveBundledDaemonPath() (string, bool)
}

// Deps is everything the TS read from Electron, Node and the machine.
// NewManager fills the zero ones with the real thing.
type Deps struct {
	// Host gives process.platform (GOOS), app.isPackaged, process.execPath,
	// app.getAppPath(), process.env, os.homedir() and fs.existsSync.
	Host platform.Host
	// Paths defaults to Host.
	Paths Paths
	// Status is DaemonClient.getStatus: nil when the daemon answered.
	Status func(ctx context.Context) error
	// Runner defaults to ExecRunner.
	Runner Runner
	// Now is Date.now().
	Now func() time.Time
	// Sleep waits d (the TS sleep()).
	Sleep func(ctx context.Context, d time.Duration) error
	// Getuid is process.getuid(); -1 where there is none (Windows).
	Getuid func() int
	// Username is os.userInfo().username, which throws when the account
	// has no passwd entry.
	Username func() (string, error)
	// Cwd is process.cwd().
	Cwd func() string
	// Environ is process.env as a list, passed to the macOS child.
	Environ func() []string
	// Pid is process.pid.
	Pid int
	// Lstat is fs.lstatSync.
	Lstat func(string) (fs.FileInfo, error)
	// CanRead is fs.accessSync(p, fs.constants.R_OK).
	CanRead func(string) error
	// Warnf is console.warn.
	Warnf func(format string, args ...any)
}

func (d Deps) withDefaults() Deps {
	if d.Paths == nil {
		d.Paths = d.Host
	}
	if d.Runner == nil {
		d.Runner = ExecRunner{}
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Sleep == nil {
		d.Sleep = func(ctx context.Context, dur time.Duration) error {
			t := time.NewTimer(dur)
			defer t.Stop()
			select {
			case <-t.C:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	if d.Getuid == nil {
		d.Getuid = os.Getuid
	}
	if d.Username == nil {
		d.Username = func() (string, error) {
			u, err := user.Current()
			if err != nil {
				return "", err
			}
			return u.Username, nil
		}
	}
	if d.Cwd == nil {
		d.Cwd = func() string {
			wd, _ := os.Getwd()
			return wd
		}
	}
	if d.Environ == nil {
		d.Environ = os.Environ
	}
	if d.Pid == 0 {
		d.Pid = os.Getpid()
	}
	if d.Lstat == nil {
		d.Lstat = os.Lstat
	}
	if d.CanRead == nil {
		d.CanRead = canRead
	}
	if d.Warnf == nil {
		d.Warnf = log.Printf
	}
	if d.Status == nil {
		d.Status = func(context.Context) error { return errNoStatus }
	}
	return d
}

func (d Deps) getenv(name string) (string, bool) {
	if d.Host.Getenv == nil {
		return os.LookupEnv(name)
	}
	return d.Host.Getenv(name)
}

func (d Deps) exists(p string) bool {
	if d.Host.Exists == nil {
		_, err := os.Stat(p)
		return err == nil
	}
	return d.Host.Exists(p)
}

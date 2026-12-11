package desktopcore

import (
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
)

// Each shell keeps a short log of its own (startup, what it could not draw,
// an exception it survived) at <user state>/logs/ui.log, the one place all
// three agree on, so a diagnostics report can carry it. The Windows and
// macOS shells write theirs themselves; the Linux shell, which is Go, writes
// through OpenShellLog.

// shellLogMaxBytes: past it the log moves to ui.log.1 and starts again.
const shellLogMaxBytes = 1 << 20

// ShellLogPath is where the shells write their own log.
func ShellLogPath() string {
	return filepath.Join(currentHost().UserStateDir(), "logs", diag.ShellLogName)
}

// OpenShellLog is a writer onto the shell's log that keeps it within a
// megabyte (the file before it is kept as ".1"). A write that fails is
// dropped: logging never takes the app down.
func OpenShellLog() io.Writer {
	return &cappedLog{path: ShellLogPath(), max: shellLogMaxBytes}
}

type cappedLog struct {
	mu   sync.Mutex
	path string
	max  int64
}

func (l *cappedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return len(p), nil
	}
	if info, err := os.Stat(l.path); err == nil && info.Size()+int64(len(p)) > l.max {
		previous := l.path + ".1"
		// Windows will not rename onto a file that exists.
		_ = os.Remove(previous)
		_ = os.Rename(l.path, previous)
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return len(p), nil
	}
	_, _ = f.Write(p)
	_ = f.Close()
	return len(p), nil
}

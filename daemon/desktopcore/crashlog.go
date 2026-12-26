package desktopcore

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
)

// A panic the core does not recover (on any goroutine) and a fatal runtime
// error end the whole app, and the Go runtime's account of it goes to stderr,
// which a windowed app does not have. installCrashOutput has the runtime
// write it to a file beside the app's log as well, so a user who says the app
// vanished can send what happened.
//
// The file holds the current run's crash only. A run that finds one from the
// last run moves it to ".1" (replacing an older one) and says so, so the two
// files are always this run and the last run that crashed.

var crashOutputOnce sync.Once

// installCrashOutput points the runtime's fatal output at
// <dir>/core-crash.log. It returns when the last run crashed, as the moved
// file's time says; the zero time when it did not.
func installCrashOutput(dir string) (lastCrash time.Time, err error) {
	crashOutputOnce.Do(func() { lastCrash, err = setCrashOutput(dir) })
	return lastCrash, err
}

func setCrashOutput(dir string) (time.Time, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return time.Time{}, err
	}
	path := filepath.Join(dir, diag.CoreCrashLogName)
	var lastCrash time.Time
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		lastCrash = info.ModTime()
		previous := path + ".1"
		// Windows will not rename onto a file that exists.
		_ = os.Remove(previous)
		if err := os.Rename(path, previous); err != nil {
			// Still this run's file: better two crashes in one file than none.
			lastCrash = time.Time{}
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return lastCrash, err
	}
	// The runtime keeps its own handle on the file.
	setErr := debug.SetCrashOutput(f, debug.CrashOptions{})
	closeErr := f.Close()
	if setErr != nil {
		return lastCrash, fmt.Errorf("set crash output: %w", setErr)
	}
	return lastCrash, closeErr
}

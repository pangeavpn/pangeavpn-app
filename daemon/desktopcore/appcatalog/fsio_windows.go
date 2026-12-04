//go:build windows

package appcatalog

import (
	"errors"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// Windows has no O_NONBLOCK; Node's fsConstants.O_NONBLOCK is undefined
// there, which leaves plain O_RDONLY.
const oNonblock = 0

// hideWindow is execFile's windowsHide: no console window flashes up.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// volumeNameDOS is GetFinalPathNameByHandleW's VOLUME_NAME_DOS (with
// FILE_NAME_NORMALIZED, also 0), the flags libuv passes.
const volumeNameDOS = 0x0

var errNotFinalPath = errors.New("EINVAL: unexpected final path form")

// realpath is libuv's fs__realpath on Windows: open the file or folder
// (following links and junctions) and ask for its final DOS path, which
// also expands 8.3 names and subst drives. A \\?\UNC\ answer becomes \\.
func realpath(name string) (string, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(path, 0, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), volumeNameDOS)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]uint16, n+1)
	}
	final := windows.UTF16ToString(buf)
	switch {
	case strings.HasPrefix(final, `\\?\UNC\`):
		return `\` + final[len(`\\?\UNC`):], nil
	case strings.HasPrefix(final, `\\?\`):
		return final[len(`\\?\`):], nil
	}
	return "", errNotFinalPath
}

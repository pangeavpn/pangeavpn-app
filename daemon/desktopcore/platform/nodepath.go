package platform

import (
	"path/filepath"
	"runtime"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// JoinPath is Node's path.join on the machine running the code: path.win32
// on Windows, path.posix elsewhere. filepath.Join differs where it matters
// here: it turns "C:" + "ProgramData" into the drive-relative "C:ProgramData"
// where Node gives C:\ProgramData.
func JoinPath(parts ...string) string {
	if runtime.GOOS == "windows" {
		return clientkit.NodePathWin32Join(parts...)
	}
	return clientkit.NodePathPosixJoin(parts...)
}

// NormalizePath is Node's path.normalize on the machine running the code.
func NormalizePath(p string) string {
	if runtime.GOOS == "windows" {
		return clientkit.NodePathWin32Normalize(p)
	}
	return clientkit.NodePathPosixNormalize(p)
}

// ResolvePath is Node's path.resolve for parts whose first element is the
// only absolute one (every caller here): the joined path made absolute
// against the working directory, with no trailing separator.
func ResolvePath(parts ...string) string {
	joined := filepath.Join(parts...)
	if abs, err := filepath.Abs(joined); err == nil {
		return abs
	}
	return joined
}

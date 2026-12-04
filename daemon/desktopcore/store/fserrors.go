package store

import (
	"errors"
	"io/fs"
	"syscall"
)

// isMissingFile is errorCode(error) === "ENOENT": Node reports ENOENT for a
// missing file or a missing parent directory, which is fs.ErrNotExist.
func isMissingFile(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

// IsMissingFile is settingsFile.ts isMissingFile for Go errors.
func IsMissingFile(err error) bool { return isMissingFile(err) }

// isPermissionDenied is code === "EACCES" || code === "EPERM".
func isPermissionDenied(err error) bool {
	return errors.Is(err, fs.ErrPermission)
}

// NodeErrorCode names err as Node's fs error .code, for logs and for
// callers that switch on it. "" when there is no matching code.
func NodeErrorCode(err error) string {
	var errno syscall.Errno
	switch {
	case err == nil:
		return ""
	case isMissingFile(err):
		return "ENOENT"
	case errors.Is(err, fs.ErrExist):
		return "EEXIST"
	case errors.As(err, &errno):
		if code := errnoCode(errno); code != "" {
			return code
		}
	}
	if isPermissionDenied(err) {
		return "EACCES"
	}
	return ""
}

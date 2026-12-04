package diag

import (
	"errors"
	"syscall"
)

// JSCoder is an error that carries a JavaScript-style `code` property, the
// way Node's fs errors and many thrown values do. ok reports whether the
// property exists at all (TS: "code" in error).
type JSCoder interface {
	JSCode() (code string, ok bool)
}

// errorCode is the TS's `"code" in error ? String(error.code) : ""` for a Go
// error: an explicit JSCoder, else the errno Node would have named.
func errorCode(err error) (string, bool) {
	var coder JSCoder
	if errors.As(err, &coder) {
		return coder.JSCode()
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if name, ok := errnoName(errno); ok {
			return name, true
		}
		// libuv's name for an errno it does not map.
		return "UNKNOWN", true
	}
	return "", false
}

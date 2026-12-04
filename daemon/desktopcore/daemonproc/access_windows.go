//go:build windows

package daemonproc

import "os"

// canRead is fs.accessSync(p, fs.constants.R_OK) on Windows, where libuv
// only checks that the file's attributes can be read.
func canRead(p string) error {
	_, err := os.Stat(p)
	return err
}

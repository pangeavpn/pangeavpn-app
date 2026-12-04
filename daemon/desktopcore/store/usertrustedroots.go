package store

import (
	"regexp"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// A port of apps/desktop/src/main/userTrustedRoots.ts.

// ReadRoots returns the PEM certificates of one trust store, "bundled" or
// "system". The TS default is Node's tls.getCACertificates; Go has no
// bundled Mozilla set, so the native default (readOSRoots) reads the
// machine-wide store as "bundled" and the machine plus this user's store as
// "system" (see userroots_*.go). Either way the difference is what the
// root/SYSTEM daemon cannot see on its own.
type ReadRoots func(store string) ([]string, error)

var pemArmor = regexp.MustCompile(`-----[^-]+-----`)

// pemBody is pem.replace(/-----[^-]+-----|\s/g, ""): the base64 alone, so
// the same certificate compares equal whatever its line endings.
func pemBody(pem string) string {
	return strings.Map(func(r rune) rune {
		if clientkit.IsJSWhitespace(r) {
			return -1
		}
		return r
	}, pemArmor.ReplaceAllString(pem, ""))
}

// UserTrustedRootsPEM is userTrustedRootsPem: the roots this user's OS
// trusts beyond the bundled set, one PEM bundle. It includes the user's own
// store, which the root/SYSTEM daemon cannot read. A nil read uses the OS
// stores. Any failure gives "".
func UserTrustedRootsPEM(read ReadRoots) string {
	if read == nil {
		read = readOSRoots
	}
	bundledList, err := read("bundled")
	if err != nil {
		return ""
	}
	bundled := make(map[string]bool, len(bundledList))
	for _, pem := range bundledList {
		bundled[pemBody(pem)] = true
	}
	system, err := read("system")
	if err != nil {
		return ""
	}
	var kept []string
	for _, pem := range system {
		if !bundled[pemBody(pem)] {
			kept = append(kept, pem)
		}
	}
	return strings.Join(kept, "\n")
}

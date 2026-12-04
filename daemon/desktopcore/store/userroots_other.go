//go:build !windows && !darwin

package store

import "fmt"

// readOSRoots: Linux has no per-user trust store. The bundle under
// /etc/ssl is the same one the root daemon reads, so there is nothing to
// hand over and both stores read as empty.
func readOSRoots(store string) ([]string, error) {
	switch store {
	case "bundled", "system":
		return nil, nil
	}
	return nil, fmt.Errorf("unknown certificate store %q", store)
}

//go:build !windows && !linux

package store

// DefaultLegacyKeychain is none on macOS, as decryptWithOsKeychain returns
// null there: every read of the safeStorage key prompts for the keychain
// password, so a file an older build wrote that way is kept but not read.
func DefaultLegacyKeychain() LegacyKeychain { return nil }

// Package store is the desktop core's local state: encrypted secrets
// (secureStore), settings.json, the daemon's runtime files, the app's log
// file, the WireGuard profile cache, the panic wipe and the user's trusted
// roots. Each file is a port of the apps/desktop/src/main module of the same
// name, and the Electron tests run against it unchanged through
// apps/desktop/conformance. File formats stay byte-compatible, so an
// existing install's files keep working after the switch to the native app.
//
// The package must not import daemon/desktopcore, which imports it.
package store

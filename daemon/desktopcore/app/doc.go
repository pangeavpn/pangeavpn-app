// Package app ports the Electron main process's app logic
// (apps/desktop/src/main): sign-in error classification, device names,
// browser sign-in, update policy, server rotation and fallback, and the
// connect attempt. Each file names the TS module it ports and behaves exactly
// as it did: it was held to that module's tests before they were removed.
//
// It must not import the root desktopcore package.
package app

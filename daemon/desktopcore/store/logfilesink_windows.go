//go:build windows

package store

// Windows has no O_NOFOLLOW to ask for (Node's constants.O_NOFOLLOW is
// undefined there, so the TS contributes nothing either).
const logNoFollow = 0

package deaddrop

// Port of apps/desktop/src/main/deadDropKeys.ts.
//
// Pinned Ed25519 verify keys for the dead-drop bootstrap file, raw 32 bytes
// base64. The private halves are held offline and never enter this repository.

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

// DeadDropKeys are the keys a bootstrap file must be signed with (TS:
// DEAD_DROP_KEYS). Reserve is unused until Active is compromised: re-signing
// with it moves every installed client without an emergency release.
var DeadDropKeys = hub.DeadDropKeys{
	Active:  "d1fIudP+7WehrFOqar8LxneSKuvBSQlIHsqKgQXTJFQ=",
	Reserve: "btSYGcZsOJ+G1UkSYiowPrFnbRA3yt12QwMI7XEmpS0=",
}

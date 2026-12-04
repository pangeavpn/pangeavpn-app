// Package profile builds the daemon-facing transport blocks and endpoints
// from what the hub sent, and picks the multihop entry. Ported line by line
// from apps/desktop/src/shared (wireguardEndpoint, naiveEndpoint,
// shadowsocksProfile, anytlsProfile, cdnProfile, tectonicProfile,
// tuicProfile, multihop); the Electron tests run against it unchanged
// (apps/desktop/conformance). Inputs typed `unknown` in TS take `any`
// holding what encoding/json produces, or clientkit.Undefined.
package profile

//go:build android || ios

package mobile

// Prepare, Start, Stop and State: one tunnel's provisioning and data plane.

import (
	"crypto/ecdh"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/shadowsocks"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// prepareMu serialises registrations: the hub keeps only the key registered
// last, so overlapping calls could stash one it has already replaced.
var prepareMu sync.Mutex

// Prepare provisions a fresh WireGuard config against serverId and stashes
// it in memory for the next Start call.
func Prepare(serverID string) (string, error) {
	return PrepareVia(serverID, "")
}

// PrepareVia provisions exitServerID carried through entryServerID; "" is a
// single hop. The hub moves the peer here, so a running tunnel stops carrying traffic.
func PrepareVia(exitServerID, entryServerID string) (string, error) {
	prepareMu.Lock()
	defer prepareMu.Unlock()

	mu.Lock()
	scope, ident, current, logs, preferred := scopeLocked(), identity, settings, wgLogs, preferredTransport
	mu.Unlock()
	if scope.licenseKey == "" {
		return "", errors.New("mobile: not authenticated")
	}
	if ident == nil {
		return "", errors.New("mobile: no device identity")
	}

	exit, entry, err := lookupRoute(scope, ident.pubB64, exitServerID, entryServerID)
	if err != nil {
		return "", err
	}
	if entry != nil {
		if err := validateHopEntry(exit.ID, entry); err != nil {
			return "", err
		}
	}
	got, err := provision(scope, ident.pubB64, exit, entry, current.PostQuantum, logs)
	if err != nil {
		if isSignOutCode(err) {
			signOutLocally(scope)
		}
		return "", err
	}

	mu.Lock()
	// A sign-out or account switch mid-call must not get this config back.
	if sessionEpoch != scope.session || identity.publicKey() != ident.pubB64 {
		mu.Unlock()
		got.tunnel.scrub()
		return "", errors.New("mobile: the session changed while preparing")
	}
	got.tunnel.mtu = tunnelMTU(current.MTU, preferred)
	setPreparedLocked(got.tunnel)
	mu.Unlock()
	return tunnelConfig(got, current)
}

// tunnelMTU is the MTU the host gives the TUN. A pinned Shadowsocks gets one
// that fits its overhead, as on desktop; Automatic keeps the setting, and
// fitCarrier clamps TCP instead should Shadowsocks be the one that connects. A
// pinned Hysteria2 or TUIC is clamped too: the TUN MTU cannot go under 1280.
func tunnelMTU(setting int, preferred string) int {
	mtu := normalizeMTU(setting)
	if strings.TrimSpace(preferred) == "shadowsocks" && mtu > shadowsocks.MaxTunnelMTU {
		return shadowsocks.MaxTunnelMTU
	}
	return mtu
}

// scrub zeroes the private key material once nothing will configure a peer
// with it again.
func (p *preparedTunnel) scrub() {
	clear(p.wgPrivateKeyRaw)
	clear(p.presharedKeyRaw)
	if p.profile != nil && p.profile.Tectonic != nil {
		clear(p.profile.Tectonic.DeviceKey)
	}
}

// setPreparedLocked replaces the prepared config, scrubbing the one it drops
// unless a start is still reading it. mu must be held.
func setPreparedLocked(next *preparedTunnel) {
	previous := prepared
	prepared = next
	if previous != nil && previous != next && previous.starts == 0 {
		previous.scrub()
	}
}

// lookupRoute finds both servers, reloading the list once when either is
// missing: the host may offer a server this process has not seen.
func lookupRoute(scope callScope, identityPub, exitID, entryID string) (*serverInfo, *serverInfo, error) {
	mu.Lock()
	known := servers
	mu.Unlock()
	if exit, entry, missing := routeServers(known, exitID, entryID); missing == "" {
		return exit, entry, nil
	}

	fresh, _, err := loadServers(scope, identityPub)
	if err != nil {
		return nil, nil, err
	}
	exit, entry, missing := routeServers(fresh, exitID, entryID)
	if missing != "" {
		return nil, nil, fmt.Errorf("mobile: unknown server %q", missing)
	}
	return exit, entry, nil
}

// provisioned is one registration's result, not yet published to prepared.
type provisioned struct {
	tunnel *preparedTunnel
	reg    *registerResponse
}

// provision registers a fresh key for the route. It changes no global state,
// so a failure keeps the previous prepared config.
func provision(scope callScope, identityPub string, exit, entry *serverInfo, postQuantum bool, logs *state.LogStore) (provisioned, error) {
	wgPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return provisioned{}, fmt.Errorf("generate wireguard key: %w", err)
	}
	wgPubB64 := base64.StdEncoding.EncodeToString(wgPriv.PublicKey().Bytes())
	dk := offerPostQuantum(postQuantum, logs)

	entryID, entryName := "", ""
	if entry != nil {
		entryID, entryName = entry.ID, entry.Name
	}
	reg, err := registerServer(scope, identityPub, wgPubB64, exit.ID, entryID, dk)
	if err != nil {
		return provisioned{}, err
	}
	if reg.ServerPubkey == "" || reg.AssignedIP == "" || reg.DNS == "" {
		return provisioned{}, errors.New("mobile: server returned an incomplete response; device may have been removed")
	}
	serverPubRaw, err := base64.StdEncoding.DecodeString(reg.ServerPubkey)
	if err != nil {
		return provisioned{}, fmt.Errorf("decode server public key: %w", err)
	}
	profile := buildProfile(exit)
	if entry != nil {
		if profile, err = hopProfile(exit, entry, reg.Hop); err != nil {
			return provisioned{}, err
		}
	} else {
		profile.Tectonic = tectonicFrom(reg.Tectonic, exit, logs)
	}
	psk, err := presharedKeyFrom(dk, reg.PQ)
	if err != nil {
		return provisioned{}, fmt.Errorf("mobile: post-quantum key exchange failed: %w", err)
	}
	if dk != nil && psk == nil {
		logAdd(logs, state.LogWarn, "server did not answer the post-quantum offer; the peer is not post-quantum keyed")
	}

	tunnel := &preparedTunnel{
		wgPrivateKeyRaw: wgPriv.Bytes(),
		serverPubKeyRaw: serverPubRaw,
		presharedKeyRaw: psk,
		profile:         profile,
		serverID:        exit.ID,
		serverName:      exit.Name,
		entryServerID:   entryID,
		entryServerName: entryName,
		address:         reg.AssignedIP,
		serverDNS:       reg.DNS,
	}
	return provisioned{tunnel: tunnel, reg: reg}, nil
}

// tectonicFrom builds the Tectonic credential issued with this registration. Only
// a single hop gets one: a Tectonic node relays to nothing but its own WireGuard.
func tectonicFrom(raw json.RawMessage, exit *serverInfo, logs *state.LogStore) *state.TectonicProfile {
	info, err := decodeTectonic(raw)
	if err != nil {
		logAdd(logs, state.LogWarn, "ignoring an unreadable Tectonic credential: "+err.Error())
		return nil
	}
	profile := buildTectonic(info, exit.Cloak.RemoteHost)
	if info != nil && profile == nil {
		logAdd(logs, state.LogWarn, "ignoring a Tectonic credential with no usable key or node address")
	}
	return profile
}

// offerPostQuantum keeps the decapsulation key on Prepare's stack, so it is
// single-use by construction. A failure only costs the pre-shared key.
func offerPostQuantum(enabled bool, logs *state.LogStore) *mlkem.DecapsulationKey768 {
	if !enabled {
		return nil
	}
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		logAdd(logs, state.LogWarn, "post-quantum offer unavailable; registering without a pre-shared key: "+err.Error())
		return nil
	}
	return dk
}

func tunnelConfig(got provisioned, current config) (string, error) {
	b, err := json.Marshal(tunnelConfigJSON{
		Address:         got.reg.AssignedIP,
		PrefixLength:    32,
		DNS:             resolveDNS(got.reg.DNS, current.CustomDNS),
		MTU:             got.tunnel.mtu,
		ServerID:        got.tunnel.serverID,
		ServerName:      got.tunnel.serverName,
		EntryServerID:   got.tunnel.entryServerID,
		EntryServerName: got.tunnel.entryServerName,
	})
	if err != nil {
		return "", fmt.Errorf("marshal tunnel config: %w", err)
	}
	return string(b), nil
}

// MultihopEntries returns the ids of servers that can relay to exitServerID as
// a JSON array, lightest first, from the last fetched list.
func MultihopEntries(exitServerID string) string {
	mu.Lock()
	known := servers
	mu.Unlock()
	b, err := json.Marshal(multihopEntries(known, exitServerID))
	if err != nil {
		return "[]"
	}
	return string(b)
}

// Start brings up the tunnel on the host's TUN fd. Android hands the fd over;
// iOS keeps it and Go works on a dup.
func Start(tunFd int) error {
	return startTunnel(tunFd)
}

// Stop tears down the running tunnel, if any. The prepared config survives, so
// Start can run again without another Prepare.
func Stop() {
	stopTunnel()
}

// StopForSwitch tears the tunnel down for an immediate Start on the prepared
// server, reporting connecting rather than disconnected.
func StopForSwitch() {
	stopTunnelForSwitch()
}

// State returns the current Status JSON, with live counters and liveness
// when connected.
func State() string {
	mu.Lock()
	snapshot := currentStatus
	t := activeTunnel
	mu.Unlock()

	if t != nil {
		// One UAPI read per poll: the iOS extension runs in a tight memory budget.
		snapshot.BytesIn, snapshot.BytesOut, snapshot.LastHandshake = tunnelStats(t.dev)
		snapshot.PostQuantum = t.postQuantum
	}

	b, err := json.Marshal(snapshot)
	if err != nil {
		return "{}"
	}
	return string(b)
}

type registerResponse struct {
	ServerPubkey string `json:"serverPubkey"`
	AssignedIP   string `json:"assignedIP"`
	DNS          string `json:"dns"`
	// PQ stays raw so absent, null and malformed remain distinguishable.
	PQ json.RawMessage `json:"pq"`
	// Hop echoes the route the hub set up; only an entryRegion request gets one.
	Hop *state.HopProfile `json:"hop"`
	// Tectonic stays raw so a malformed block drops only Tectonic; see tectonicFrom.
	Tectonic json.RawMessage `json:"tectonic"`
}

func registerServer(scope callScope, identityPub, wgPub, region, entryRegion string, dk *mlkem.DecapsulationKey768) (*registerResponse, error) {
	body := map[string]any{
		"licenseKey":     scope.licenseKey,
		"identityPubkey": identityPub,
		"wgPubkey":       wgPub,
		"region":         region,
	}
	if entryRegion != "" {
		body["entryRegion"] = entryRegion
	}
	if dk != nil {
		body["pq"] = newPQOffer(dk)
	}
	var out registerResponse
	if err := hubRequestAs(scope, http.MethodPost, "/api/register", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

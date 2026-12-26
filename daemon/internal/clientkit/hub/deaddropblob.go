package hub

// Port of src/shared/deadDropBlob.ts.
//
// Verification for the dead-drop bootstrap file: a signed blob carrying
// replacement addresses. See docs/deaddrop-bootstrap-design.md.
//
// Every step decodes the way node does (Buffer.from(s, "base64"),
// Buffer#toString("utf8"), JSON.parse, Date.parse), so a blob the Electron
// client accepts is accepted here and one it rejects is rejected here.

import (
	"crypto/ed25519"
	"encoding/base64"
	"math"
	"slices"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// DeadDropKeys holds raw 32-byte Ed25519 public keys, base64. Both are
// compiled into the client; the reserve exists so a compromised active key
// needs no emergency release.
type DeadDropKeys struct {
	Active  string
	Reserve string
}

// DeadDropPayload is what a verified blob contributes: addresses, nothing else.
type DeadDropPayload struct {
	Seq              float64  `json:"seq"`
	HubIPs           []string `json:"hubIps"`
	FrontedEndpoints []string `json:"frontedEndpoints"`
	// Reserve: the reserve key signed it, so Seq belongs to that key's floor.
	Reserve bool `json:"-"`
}

// VerifyDeadDropOptions are the trusted keys and the replay and expiry bounds.
type VerifyDeadDropOptions struct {
	Keys DeadDropKeys
	// MinSeq is the highest seq already accepted. A blob must beat it, which
	// is what makes a replayed older file harmless.
	MinSeq float64
	// ReserveMinSeq is the same floor for the reserve key, kept apart so that
	// a stolen active key cannot raise it. Once it is above zero the reserve
	// key has been brought in, and the active key is no longer believed.
	ReserveMinSeq float64
	NowMs         float64
}

const (
	deadDropPayloadVersion = 1
	ed25519SignatureBytes  = 64
	// The real file is a few hundred bytes; anything near this is not our blob.
	maxDeadDropBlobBytes = 64 * 1024
	maxSafeInteger       = 1<<53 - 1
)

// parseJSONObject is JSON.parse narrowed to a plain object.
func parseJSONObject(text string) (map[string]any, bool) {
	value, err := clientkit.JSParseJSON(text)
	if err != nil {
		return nil, false
	}
	obj, ok := value.(map[string]any)
	return obj, ok
}

// decodeCanonicalBase64 decodes base64 only when the input is its own
// canonical encoding, so a padded or otherwise mangled variant cannot ride
// along with a valid signature.
func decodeCanonicalBase64(value string) ([]byte, bool) {
	decoded := clientkit.JSBufferFromBase64(value)
	if len(decoded) == 0 {
		return nil, false
	}
	return decoded, base64.StdEncoding.EncodeToString(decoded) == value
}

// verifiesUnder mirrors createPublicKey over the 12-byte SPKI prefix plus the
// decoded key: node reads the 32 key bytes the DER header announces and
// ignores anything after them, and throws (here: false) when there are fewer.
func verifiesUnder(rawKeyB64 string, message, signature []byte) bool {
	key := clientkit.JSBufferFromBase64(rawKeyB64)
	if len(key) < ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(key[:ed25519.PublicKeySize]), message, signature)
}

func validExpiry(value any, nowMs float64) bool {
	s, ok := value.(string)
	if !ok {
		return false
	}
	at := clientkit.JSDateParse(s)
	return !math.IsNaN(at) && !math.IsInf(at, 0) && at > nowMs
}

// acceptedSeq is Number.isSafeInteger plus the bounds. A -0 seq survives
// when minSeq is negative, as in the TS.
func acceptedSeq(value any, minSeq float64) (float64, bool) {
	n, ok := value.(float64)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) || math.Abs(n) > maxSafeInteger {
		return 0, false
	}
	if n < 0 || n <= minSeq {
		return 0, false
	}
	return n, true
}

func cleanList(value any, normalize func(string) (string, bool)) []string {
	out := []string{}
	entries, ok := value.([]any)
	if !ok {
		return out
	}
	for _, entry := range entries {
		s, isString := entry.(string)
		if !isString {
			continue
		}
		if normalized, ok := normalize(s); ok && !slices.Contains(out, normalized) {
			out = append(out, normalized)
		}
	}
	return out
}

func hubIPEntry(entry string) (string, bool) {
	host := clientkit.JSTrim(entry)
	return host, clientkit.IsIPv4Literal(host)
}

// VerifyDeadDropBlob returns the verified payload, or false for anything that
// fails a check: never worse off than not having fetched one. raw is the
// file's bytes; VerifyDeadDropText takes it already decoded.
func VerifyDeadDropBlob(raw []byte, options VerifyDeadDropOptions) (DeadDropPayload, bool) {
	return VerifyDeadDropText(clientkit.JSDecodeUTF8(raw), options)
}

// VerifyDeadDropText is VerifyDeadDropBlob for a blob held as a string.
func VerifyDeadDropText(text string, options VerifyDeadDropOptions) (DeadDropPayload, bool) {
	// Go strings are UTF-8, so len is Buffer.byteLength(text, "utf8").
	if len(text) == 0 || len(text) > maxDeadDropBlobBytes {
		return DeadDropPayload{}, false
	}

	envelope, ok := parseJSONObject(text)
	if !ok {
		return DeadDropPayload{}, false
	}
	payload, payloadIsString := envelope["payload"].(string)
	sig, sigIsString := envelope["sig"].(string)
	if !payloadIsString || !sigIsString {
		return DeadDropPayload{}, false
	}

	message, messageOK := decodeCanonicalBase64(payload)
	signature, signatureOK := decodeCanonicalBase64(sig)
	if !messageOK || !signatureOK || len(signature) != ed25519SignatureBytes {
		return DeadDropPayload{}, false
	}

	// `key` is a hint about which key signed, never a widening of what we accept.
	minSeq, reserve := options.MinSeq, false
	switch {
	case verifiesUnder(options.Keys.Active, message, signature):
		if options.ReserveMinSeq > 0 {
			return DeadDropPayload{}, false
		}
	case verifiesUnder(options.Keys.Reserve, message, signature):
		minSeq, reserve = options.ReserveMinSeq, true
	default:
		return DeadDropPayload{}, false
	}

	body, ok := parseJSONObject(clientkit.JSDecodeUTF8(message))
	if !ok {
		return DeadDropPayload{}, false
	}
	if v, isNumber := body["v"].(float64); !isNumber || v != deadDropPayloadVersion {
		return DeadDropPayload{}, false
	}

	seq, ok := acceptedSeq(body["seq"], minSeq)
	if !ok {
		return DeadDropPayload{}, false
	}
	if !validExpiry(body["expires"], options.NowMs) {
		return DeadDropPayload{}, false
	}

	hubIPs := cleanList(body["hubIps"], hubIPEntry)
	frontedEndpoints := cleanList(body["frontedEndpoints"], func(entry string) (string, bool) {
		return NormalizeFrontedEndpoint(entry)
	})

	// A blob that survives verification but names nothing usable is not an
	// instruction to forget what we already have.
	if len(hubIPs) == 0 && len(frontedEndpoints) == 0 {
		return DeadDropPayload{}, false
	}
	return DeadDropPayload{Seq: seq, HubIPs: hubIPs, FrontedEndpoints: frontedEndpoints, Reserve: reserve}, true
}

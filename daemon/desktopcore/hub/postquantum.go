// Package hub is the desktop core's channel to the Pangea hub: the sealed v2
// envelope (secureChannel.ts), the post-quantum types it shares with the
// daemon (shared/postQuantum.ts), the CONNECT-proxy transport
// (hubTransport.ts), the per-network route memory (hubRouteMemory.ts) and the
// TLS SNI probe (sniProbe.ts). Each is a line-by-line port of the Electron
// main process's TypeScript; the old TS tests run against it unchanged
// through apps/desktop/conformance.
package hub

import (
	"context"
	"errors"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of apps/desktop/src/shared/postQuantum.ts.

// PQAlgorithm is the KEM both ends name on the wire. A different KEM gets a different name.
const PQAlgorithm = "ml-kem-768"

// PostQuantumOffer is the daemon's half of a WireGuard pre-shared key
// exchange, carried to the hub.
type PostQuantumOffer struct {
	ID           string `json:"id"`
	Algorithm    string `json:"algorithm"`
	KEMPublicKey string `json:"kemPublicKey"`
}

// PostQuantumAnswer is the node's half, carried back through the hub to the daemon.
type PostQuantumAnswer struct {
	Algorithm     string `json:"algorithm"`
	KEMCiphertext string `json:"kemCiphertext"`
}

// Encapsulation is what the daemon returns when it encapsulates against
// someone else's key.
type Encapsulation struct {
	KEMCiphertext string `json:"kemCiphertext"`
	SharedSecret  string `json:"sharedSecret"`
}

// PostQuantumProvider is the daemon routes the app leans on for
// post-quantum key material.
type PostQuantumProvider interface {
	// PQOffer is nil when the daemon predates the exchange; the peer then goes unkeyed.
	PQOffer(ctx context.Context) (*PostQuantumOffer, error)
	// PQFinish returns the base64 pre-shared key. It fails when the answer
	// does not fit the offer.
	PQFinish(ctx context.Context, id string, answer PostQuantumAnswer) (string, error)
	// PQEncapsulate is nil when the daemon predates the route.
	PQEncapsulate(ctx context.Context, algorithm, kemPublicKey string) (*Encapsulation, error)
}

// ParsePostQuantumAnswer reads the node's answer from the hub's reply. raw is
// an untrusted JSON value (or clientkit.Undefined).
//
// Nil means an old server that did not take part. A present but unusable
// answer fails: the node has keyed its side, so an unkeyed tunnel would never handshake.
func ParsePostQuantumAnswer(offer *PostQuantumOffer, raw any) (*PostQuantumAnswer, error) {
	if offer == nil || raw == clientkit.Undefined || raw == nil {
		return nil, nil
	}
	// typeof raw !== "object": arrays are objects too, and read as having no fields.
	var fields map[string]any
	switch v := raw.(type) {
	case map[string]any:
		fields = v
	case []any:
		fields = map[string]any{}
	default:
		return nil, errors.New("Server answered the post-quantum offer with a malformed block")
	}
	algorithm, ok := fields["algorithm"]
	if !ok {
		algorithm = clientkit.Undefined
	}
	kemCiphertext, isString := fields["kemCiphertext"].(string)
	if !isString || kemCiphertext == "" {
		return nil, errors.New("Server answered the post-quantum offer without a ciphertext")
	}
	if s, isString := algorithm.(string); !isString || s != offer.Algorithm {
		return nil, errors.New("Server answered the post-quantum offer with " + clientkit.JSString(algorithm) + ", not " + offer.Algorithm)
	}
	return &PostQuantumAnswer{Algorithm: offer.Algorithm, KEMCiphertext: kemCiphertext}, nil
}

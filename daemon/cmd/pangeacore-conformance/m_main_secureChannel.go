package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
)

// src/main/secureChannel.ts -> daemon/desktopcore/hub/securechannel.go
//
// encryptRequestV2, deriveV2Keys and v2AssociatedData are synchronous in TS,
// so they run as pure calls, each in a fresh process: a sealed request's
// reply key therefore rides back to the adapter (opener) and returns with
// openReply. sealRequest is async and calls the test's encapsulator midway,
// so it runs as a bridged op: Go stops at the callback, the adapter runs it,
// and "resume" hands Go the outcome (see bridged below).

var b64 = base64.StdEncoding

func init() {
	registerPure("main/secureChannel.constants", func([]any) (any, error) {
		return map[string]any{"SERVER_KEM_PUBLIC_KEY_B64": hub.ServerKEMPublicKeyB64}, nil
	})
	registerPure("main/secureChannel.deriveV2Keys", func(a []any) (any, error) {
		dh, _ := b64.DecodeString(str(a, 0))
		kem, _ := b64.DecodeString(str(a, 1))
		c2s, s2c, err := hub.DeriveV2Keys(dh, kem)
		if err != nil {
			return nil, err
		}
		return map[string]any{"c2s": b64.EncodeToString(c2s), "s2c": b64.EncodeToString(s2c)}, nil
	})
	registerPure("main/secureChannel.v2AssociatedData", func(a []any) (any, error) {
		return b64.EncodeToString(hub.V2AssociatedData(str(a, 0), str(a, 1))), nil
	})
	registerPure("main/secureChannel.encryptRequestV2", func(a []any) (any, error) {
		headers, err := wireHeaders(arg(a, 2))
		if err != nil {
			return nil, err
		}
		var kem hub.Encapsulation
		if err := decodeInto(a, 4, &kem); err != nil {
			return nil, err
		}
		var serverKey []byte
		if k, ok := arg(a, 5).(string); ok {
			serverKey, _ = b64.DecodeString(k)
		}
		sealed, err := hub.EncryptRequestV2(str(a, 0), str(a, 1), headers, wireBody(arg(a, 3)), kem, serverKey)
		if err != nil {
			return nil, err
		}
		return sealedReply(sealed), nil
	})
	registerPure("main/secureChannel.openReply", func(a []any) (any, error) {
		var opener struct{ S2C, AAD string }
		var encrypted hub.EncryptedResponse
		if err := decodeInto(a, 0, &opener); err != nil {
			return nil, err
		}
		if err := decodeInto(a, 1, &encrypted); err != nil {
			return nil, err
		}
		s2c, _ := b64.DecodeString(opener.S2C)
		aad, _ := b64.DecodeString(opener.AAD)
		raw, err := hub.OpenReply(s2c, aad, encrypted)
		if err != nil {
			return nil, err
		}
		var value any
		err = json.Unmarshal(raw, &value)
		return value, err
	})

	registerOp("main/secureChannel.sealRequest", func(_ context.Context, _ *Session, raw json.RawMessage) (any, error) {
		var a struct {
			Method             string      `json:"method"`
			Route              string      `json:"route"`
			Headers            [][2]string `json:"headers"`
			Body               *string     `json:"body"`
			HasEncapsulator    bool        `json:"hasEncapsulator"`
			ServerKEMPublicKey *string     `json:"serverKemPublicKey"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		headers := make([]hub.Header, len(a.Headers))
		for i, h := range a.Headers {
			headers[i] = hub.Header{Name: h[0], Value: h[1]}
		}
		var body json.RawMessage
		if a.Body != nil {
			body = json.RawMessage(*a.Body)
		}
		// The TS parameter defaults to the pinned key only when left undefined.
		serverKEM := hub.ServerKEMPublicKeyB64
		if a.ServerKEMPublicKey != nil {
			serverKEM = *a.ServerKEMPublicKey
		}
		return startBridged(func(call func(name string, args any) json.RawMessage) (any, error) {
			var encapsulate hub.Encapsulator
			if a.HasEncapsulator {
				encapsulate = func(_ context.Context, algorithm, kemPublicKey string) (*hub.Encapsulation, error) {
					var outcome struct {
						Error  *string            `json:"error"`
						Result *hub.Encapsulation `json:"result"`
					}
					reply := call("encapsulate", map[string]string{"algorithm": algorithm, "kemPublicKey": kemPublicKey})
					if err := json.Unmarshal(reply, &outcome); err != nil {
						return nil, err
					}
					if outcome.Error != nil {
						return nil, errors.New(*outcome.Error)
					}
					return outcome.Result, nil
				}
			}
			sealed, err := hub.SealRequest(context.Background(), a.Method, a.Route, headers, body, encapsulate, serverKEM)
			if err != nil {
				return nil, secureChannelError(err)
			}
			return sealedReply(sealed), nil
		})
	})
	registerOp("main/secureChannel.resume", func(_ context.Context, _ *Session, raw json.RawMessage) (any, error) {
		return resumeBridged(raw)
	})
}

func secureChannelError(err error) error {
	var unavailable *hub.SecureChannelUnavailableError
	if errors.As(err, &unavailable) {
		return &ErrorReply{Kind: "secure_channel_unavailable", Message: err.Error(), Fields: map[string]any{"detail": unavailable.Detail}}
	}
	return err
}

func sealedReply(sealed *hub.SealedRequest) map[string]any {
	s2c, aad := sealed.ReplyKey()
	e := sealed.Envelope
	return map[string]any{
		"route":    sealed.Route,
		"envelope": map[string]any{"eph": e.Eph, "kem": e.KEM, "iv": e.IV, "ct": e.CT, "tag": e.Tag},
		"opener":   map[string]any{"s2c": b64.EncodeToString(s2c), "aad": b64.EncodeToString(aad)},
	}
}

// wireHeaders reads the adapter's Object.entries(headers), which keeps the
// TS object's key order.
func wireHeaders(v any) ([]hub.Header, error) {
	pairs, _ := v.([]any)
	headers := make([]hub.Header, 0, len(pairs))
	for _, p := range pairs {
		pair, _ := p.([]any)
		if len(pair) != 2 {
			return nil, errors.New("headers must be [name, value] pairs")
		}
		name, _ := pair[0].(string)
		value, _ := pair[1].(string)
		headers = append(headers, hub.Header{Name: name, Value: value})
	}
	return headers, nil
}

// wireBody is the adapter's JSON.stringify(body): undefined (no body key) or JSON text.
func wireBody(v any) json.RawMessage {
	if s, ok := v.(string); ok {
		return json.RawMessage(s)
	}
	return nil
}

// bridged runs a Go function that calls back into JavaScript: each callback
// is returned to the adapter as {bridgeId, call}, and the adapter's
// "<module>.resume" request carries the callback's outcome back in. The
// final result comes back as {done}.
type bridged struct {
	calls   chan map[string]any
	results chan json.RawMessage
	done    chan bridgedDone
}

type bridgedDone struct {
	result any
	err    error
}

var (
	bridgesMu  sync.Mutex
	bridges    = map[string]*bridged{}
	nextBridge int
)

func startBridged(run func(call func(name string, args any) json.RawMessage) (any, error)) (any, error) {
	b := &bridged{calls: make(chan map[string]any), results: make(chan json.RawMessage), done: make(chan bridgedDone, 1)}
	bridgesMu.Lock()
	nextBridge++
	id := strconv.Itoa(nextBridge)
	bridges[id] = b
	bridgesMu.Unlock()
	go func() {
		result, err := run(func(name string, args any) json.RawMessage {
			b.calls <- map[string]any{"name": name, "args": args}
			return <-b.results
		})
		b.done <- bridgedDone{result, err}
	}()
	return b.next(id)
}

func resumeBridged(raw json.RawMessage) (any, error) {
	var a struct {
		BridgeID string          `json:"bridgeId"`
		Outcome  json.RawMessage `json:"outcome"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	bridgesMu.Lock()
	b := bridges[a.BridgeID]
	bridgesMu.Unlock()
	if b == nil {
		return nil, errors.New("unknown bridged call " + a.BridgeID)
	}
	b.results <- a.Outcome
	return b.next(a.BridgeID)
}

func (b *bridged) next(id string) (any, error) {
	select {
	case call := <-b.calls:
		return map[string]any{"bridgeId": id, "call": call}, nil
	case d := <-b.done:
		bridgesMu.Lock()
		delete(bridges, id)
		bridgesMu.Unlock()
		if d.err != nil {
			return nil, d.err
		}
		return map[string]any{"done": d.result}, nil
	}
}

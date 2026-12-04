package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
)

// src/shared/postQuantum.ts -> daemon/desktopcore/hub/postquantum.go
func init() {
	registerPure("shared/postQuantum.constants", func([]any) (any, error) {
		return map[string]any{"PQ_ALGORITHM": hub.PQAlgorithm}, nil
	})
	registerPure("shared/postQuantum.parsePostQuantumAnswer", func(a []any) (any, error) {
		var offer *hub.PostQuantumOffer
		if o, ok := arg(a, 0).(map[string]any); ok {
			offer = &hub.PostQuantumOffer{}
			offer.ID, _ = o["id"].(string)
			offer.Algorithm, _ = o["algorithm"].(string)
			offer.KEMPublicKey, _ = o["kemPublicKey"].(string)
		}
		answer, err := hub.ParsePostQuantumAnswer(offer, arg(a, 1))
		if err != nil || answer == nil {
			return nil, err
		}
		return map[string]any{"algorithm": answer.Algorithm, "kemCiphertext": answer.KEMCiphertext}, nil
	})
}

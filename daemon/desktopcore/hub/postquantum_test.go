package hub

import (
	"strings"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

func TestParsePostQuantumAnswer(t *testing.T) {
	offer := &PostQuantumOffer{ID: "abc", Algorithm: PQAlgorithm, KEMPublicKey: "ek"}

	for _, raw := range []any{nil, clientkit.Undefined} {
		if got, err := ParsePostQuantumAnswer(offer, raw); got != nil || err != nil {
			t.Fatalf("absent answer: got %v, %v", got, err)
		}
	}
	if got, err := ParsePostQuantumAnswer(nil, map[string]any{"algorithm": PQAlgorithm, "kemCiphertext": "ct"}); got != nil || err != nil {
		t.Fatalf("no offer: got %v, %v", got, err)
	}

	got, err := ParsePostQuantumAnswer(offer, map[string]any{"algorithm": PQAlgorithm, "kemCiphertext": "ct", "extra": 1.0})
	if err != nil || *got != (PostQuantumAnswer{Algorithm: PQAlgorithm, KEMCiphertext: "ct"}) {
		t.Fatalf("got %v, %v", got, err)
	}

	for _, c := range []struct {
		raw  any
		want string
	}{
		{"yes", "malformed"},
		{map[string]any{}, "without a ciphertext"},
		{[]any{}, "without a ciphertext"},
		{map[string]any{"algorithm": PQAlgorithm, "kemCiphertext": ""}, "without a ciphertext"},
		{map[string]any{"algorithm": "ml-kem-1024", "kemCiphertext": "ct"}, "with ml-kem-1024, not ml-kem-768"},
		{map[string]any{"kemCiphertext": "ct"}, "undefined, not ml-kem-768"},
		{map[string]any{"algorithm": 7.0, "kemCiphertext": "ct"}, "with 7, not"},
	} {
		if _, err := ParsePostQuantumAnswer(offer, c.raw); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("ParsePostQuantumAnswer(%v) error %v, want %q", c.raw, err, c.want)
		}
	}
}

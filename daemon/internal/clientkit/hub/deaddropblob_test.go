package hub

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func deadDropKeyPair(t *testing.T) (string, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pub), priv
}

func signedBlob(t *testing.T, priv ed25519.PrivateKey, body string) string {
	t.Helper()
	envelope, err := json.Marshal(map[string]string{
		"payload": base64.StdEncoding.EncodeToString([]byte(body)),
		"sig":     base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(body))),
		"key":     "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(envelope)
}

const deadDropBody = `{"v":1,"seq":7,"expires":"2026-11-19T00:00:00Z","hubIps":[" 203.0.113.4 "],"frontedEndpoints":["Reserve-A.example.com"]}`

func TestVerifyDeadDropBlob(t *testing.T) {
	active, priv := deadDropKeyPair(t)
	reserve, _ := deadDropKeyPair(t)
	opts := VerifyDeadDropOptions{Keys: DeadDropKeys{Active: active, Reserve: reserve}, NowMs: 1787270400000}
	blob := signedBlob(t, priv, deadDropBody)

	got, ok := VerifyDeadDropText(blob, opts)
	if !ok || got.Seq != 7 || len(got.HubIPs) != 1 || got.HubIPs[0] != "203.0.113.4" ||
		len(got.FrontedEndpoints) != 1 || got.FrontedEndpoints[0] != "reserve-a.example.com" {
		t.Fatalf("got %+v, %v", got, ok)
	}

	// The 64 KiB cap counts the blob's bytes, whitespace padding included.
	padded := blob + strings.Repeat(" ", maxDeadDropBlobBytes-len(blob))
	if _, ok := VerifyDeadDropBlob([]byte(padded), opts); !ok {
		t.Fatal("a blob of exactly 64 KiB must be accepted")
	}
	if _, ok := VerifyDeadDropBlob([]byte(padded+" "), opts); ok {
		t.Fatal("a blob over 64 KiB must be rejected")
	}

	// Buffer#toString keeps a BOM, and JSON.parse refuses it.
	if _, ok := VerifyDeadDropBlob(append([]byte{0xef, 0xbb, 0xbf}, blob...), opts); ok {
		t.Fatal("a BOM-prefixed blob must be rejected")
	}
}

// node's createPublicKey reads the 32 bytes the SPKI header announces and
// ignores the rest; fewer than 32 throws.
func TestVerifyDeadDropBlobKeyLength(t *testing.T) {
	active, priv := deadDropKeyPair(t)
	raw, _ := base64.StdEncoding.DecodeString(active)
	blob := signedBlob(t, priv, deadDropBody)
	opts := func(key []byte) VerifyDeadDropOptions {
		return VerifyDeadDropOptions{Keys: DeadDropKeys{Active: base64.StdEncoding.EncodeToString(key)}, NowMs: 1787270400000}
	}
	if _, ok := VerifyDeadDropText(blob, opts(append(raw, 1, 2, 3))); !ok {
		t.Fatal("trailing key bytes must be ignored")
	}
	if _, ok := VerifyDeadDropText(blob, opts(raw[:31])); ok {
		t.Fatal("a short key must verify nothing")
	}
}

func TestVerifyDeadDropBlobSeq(t *testing.T) {
	active, priv := deadDropKeyPair(t)
	for _, c := range []struct {
		seq    string
		minSeq float64
		ok     bool
	}{
		{"9007199254740991", 0, true},
		{"9007199254740992", 0, false},
		{"7.0", 6.5, true},
		{"1e400", 0, false},
		{"-0", -1, true},
		{"-0", 0, false},
		{"7", math.NaN(), true},
	} {
		body := strings.Replace(deadDropBody, `"seq":7`, `"seq":`+c.seq, 1)
		opts := VerifyDeadDropOptions{Keys: DeadDropKeys{Active: active}, MinSeq: c.minSeq, NowMs: 1787270400000}
		if _, ok := VerifyDeadDropText(signedBlob(t, priv, body), opts); ok != c.ok {
			t.Errorf("seq %s over %v: ok = %v, want %v", c.seq, c.minSeq, ok, c.ok)
		}
	}
}

// A stolen active key can raise its own floor as high as it likes without
// locking the reserve key out, and is not believed once the reserve has spoken.
func TestVerifyDeadDropBlobFloorPerKey(t *testing.T) {
	active, activePriv := deadDropKeyPair(t)
	reserve, reservePriv := deadDropKeyPair(t)
	opts := VerifyDeadDropOptions{Keys: DeadDropKeys{Active: active, Reserve: reserve}, NowMs: 1787270400000, MinSeq: 1<<53 - 1}
	got, ok := VerifyDeadDropText(signedBlob(t, reservePriv, deadDropBody), opts)
	if !ok || !got.Reserve || got.Seq != 7 {
		t.Fatalf("reserve blob under a poisoned active floor: %+v %v", got, ok)
	}
	opts.MinSeq, opts.ReserveMinSeq = 0, 7
	if _, ok := VerifyDeadDropText(signedBlob(t, reservePriv, deadDropBody), opts); ok {
		t.Fatal("a replayed reserve blob was accepted")
	}
	if _, ok := VerifyDeadDropText(signedBlob(t, activePriv, deadDropBody), opts); ok {
		t.Fatal("the active key was believed after the reserve key")
	}
}

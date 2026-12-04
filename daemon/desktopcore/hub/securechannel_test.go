package hub

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type testHub struct {
	dh  *ecdh.PrivateKey
	kem *mlkem.DecapsulationKey768
}

func newTestHub(t *testing.T) *testHub {
	t.Helper()
	dh, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kem, err := mlkem.GenerateKey768()
	if err != nil {
		t.Fatal(err)
	}
	return &testHub{dh: dh, kem: kem}
}

func (h *testHub) encapsulate(_ context.Context, algorithm, kemPublicKey string) (*Encapsulation, error) {
	if algorithm != PQAlgorithm {
		return nil, errors.New("wrong algorithm " + algorithm)
	}
	raw, _ := base64.StdEncoding.DecodeString(kemPublicKey)
	ek, err := mlkem.NewEncapsulationKey768(raw)
	if err != nil {
		return nil, err
	}
	shared, ct := ek.Encapsulate()
	return &Encapsulation{KEMCiphertext: base64.StdEncoding.EncodeToString(ct), SharedSecret: base64.StdEncoding.EncodeToString(shared)}, nil
}

func (h *testHub) keysFor(t *testing.T, eph, kemB64 string) (c2s, s2c []byte) {
	t.Helper()
	ephRaw, _ := base64.StdEncoding.DecodeString(eph)
	ephKey, err := ecdh.X25519().NewPublicKey(ephRaw)
	if err != nil {
		t.Fatal(err)
	}
	dhSecret, err := h.dh.ECDH(ephKey)
	if err != nil {
		t.Fatal(err)
	}
	ct, _ := base64.StdEncoding.DecodeString(kemB64)
	kemSecret, err := h.kem.Decapsulate(ct)
	if err != nil {
		t.Fatal(err)
	}
	c2s, s2c, err = DeriveV2Keys(dhSecret, kemSecret)
	if err != nil {
		t.Fatal(err)
	}
	return c2s, s2c
}

func gcmFor(t *testing.T, key []byte) cipher.AEAD {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return gcm
}

func TestSealRequestRoundTripsAgainstAHub(t *testing.T) {
	hub := newTestHub(t)
	kemPublic := base64.StdEncoding.EncodeToString(hub.kem.EncapsulationKey().Bytes())
	sealed, err := SealRequest(context.Background(), "POST", "/api/register",
		[]Header{{"X-License-Key", "k"}, {"A", "<&> "}}, json.RawMessage(`{"region":"eu"}`),
		hub.encapsulate, kemPublic)
	// Sealed against the pinned X25519 key: it goes out, but only the real hub reads it.
	if err != nil || sealed.Route != "/v2/secure" || sealed.Envelope.KEM == "" {
		t.Fatalf("SealRequest = %+v, %v", sealed, err)
	}

	kem, err := hub.encapsulate(context.Background(), PQAlgorithm, kemPublic)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().UnixMilli()
	sealed, err = EncryptRequestV2("POST", "/api/register",
		[]Header{{"X-License-Key", "k"}, {"A", "<&> "}}, json.RawMessage(`{"region":"eu"}`),
		*kem, hub.dh.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if sealed.Route != "/v2/secure" || sealed.Envelope.KEM != kem.KEMCiphertext {
		t.Fatalf("envelope %+v", sealed.Envelope)
	}
	c2s, s2c := hub.keysFor(t, sealed.Envelope.Eph, sealed.Envelope.KEM)
	aad := []byte(sealed.Envelope.Eph + "." + sealed.Envelope.KEM)

	iv, _ := base64.StdEncoding.DecodeString(sealed.Envelope.IV)
	ct, _ := base64.StdEncoding.DecodeString(sealed.Envelope.CT)
	tag, _ := base64.StdEncoding.DecodeString(sealed.Envelope.Tag)
	if len(iv) != 12 || len(tag) != 16 {
		t.Fatalf("iv %d bytes, tag %d bytes", len(iv), len(tag))
	}
	plaintext, err := gcmFor(t, c2s).Open(nil, iv, append(ct, tag...), aad)
	if err != nil {
		t.Fatal(err)
	}
	// The exact bytes JSON.stringify wrote: key order kept, no HTML escaping.
	text := string(plaintext)
	wantPrefix := `{"method":"POST","route":"/api/register","headers":{"X-License-Key":"k","A":"<&>` + " " + `"},"body":{"region":"eu"},"ts":`
	if !strings.HasPrefix(text, wantPrefix) || !strings.HasSuffix(text, "}") {
		t.Fatalf("inner request %s", text)
	}
	var inner struct{ TS int64 }
	if err := json.Unmarshal(plaintext, &inner); err != nil || inner.TS < before || inner.TS > time.Now().UnixMilli() {
		t.Fatalf("ts %d is not the send time (%v)", inner.TS, err)
	}

	replyIV := make([]byte, 12)
	_, _ = rand.Read(replyIV)
	replySealed := gcmFor(t, s2c).Seal(nil, replyIV, []byte(`{"status":200,"body":{"assignedIP":"10.0.0.2"}}`), aad)
	enc := base64.StdEncoding.EncodeToString
	reply := EncryptedResponse{IV: enc(replyIV), CT: enc(replySealed[:len(replySealed)-16]), Tag: enc(replySealed[len(replySealed)-16:])}
	got, err := sealed.OpenInner(reply)
	if err != nil || got.Status != 200 || string(got.Body) != `{"assignedIP":"10.0.0.2"}` {
		t.Fatalf("OpenInner = %+v, %v", got, err)
	}

	// A reflected request, and a reply bound to other associated data, both fail.
	if _, err := sealed.Open(EncryptedResponse{IV: sealed.Envelope.IV, CT: sealed.Envelope.CT, Tag: sealed.Envelope.Tag}); err == nil {
		t.Fatal("reflected request opened")
	}
	other := gcmFor(t, s2c).Seal(nil, replyIV, []byte(`{"status":200}`), []byte("other"))
	if _, err := sealed.Open(EncryptedResponse{IV: enc(replyIV), CT: enc(other[:len(other)-16]), Tag: enc(other[len(other)-16:])}); err == nil {
		t.Fatal("misbound reply opened")
	}
	// A truncated tag is refused outright, though Node would still try it.
	if _, err := sealed.Open(EncryptedResponse{IV: reply.IV, CT: reply.CT, Tag: enc(replySealed[len(replySealed)-16 : len(replySealed)-4])}); err == nil || !strings.Contains(err.Error(), "tag length: 12") {
		t.Fatalf("short tag: %v", err)
	}
}

func TestInnerRequestOmitsAnUndefinedBody(t *testing.T) {
	got := innerRequestJSON("GET", "/x", nil, nil, time.UnixMilli(1700000000123))
	if want := `{"method":"GET","route":"/x","headers":{},"ts":1700000000123}`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	got = innerRequestJSON("GET", "/x", nil, json.RawMessage("null"), time.UnixMilli(5))
	if want := `{"method":"GET","route":"/x","headers":{},"body":null,"ts":5}`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestSealRequestRefusals(t *testing.T) {
	pinned := base64.StdEncoding.EncodeToString(make([]byte, 1184))
	none := func(context.Context, string, string) (*Encapsulation, error) { return nil, nil }
	failing := func(context.Context, string, string) (*Encapsulation, error) { return nil, errors.New("daemon down") }
	for _, c := range []struct {
		enc    Encapsulator
		key    string
		detail string
	}{
		{nil, pinned, "no daemon to encapsulate"},
		{none, "", "no hub KEM key pinned"},
		{none, pinned, "daemon has no encapsulate route"},
		{failing, pinned, "daemon down"},
	} {
		_, err := SealRequest(context.Background(), "GET", "/x", nil, nil, c.enc, c.key)
		var unavailable *SecureChannelUnavailableError
		if !errors.As(err, &unavailable) || unavailable.Detail != c.detail || err.Error() != "Secure channel unavailable: "+c.detail {
			t.Errorf("got %v, want detail %q", err, c.detail)
		}
	}
}

func TestEncryptRequestV2RefusesWrongSizes(t *testing.T) {
	ct := base64.StdEncoding.EncodeToString(make([]byte, 1088))
	ss := base64.StdEncoding.EncodeToString(make([]byte, 32))
	if _, err := EncryptRequestV2("GET", "/x", nil, nil, Encapsulation{KEMCiphertext: ct, SharedSecret: "AAAA"}, nil); err == nil || err.Error() != "KEM shared secret is 3 bytes, want 32" {
		t.Fatalf("shared secret: %v", err)
	}
	if _, err := EncryptRequestV2("GET", "/x", nil, nil, Encapsulation{KEMCiphertext: "AAAA", SharedSecret: ss}, nil); err == nil || err.Error() != "KEM ciphertext has the wrong length" {
		t.Fatalf("ciphertext: %v", err)
	}
	// Node's decoder skips whitespace, so a wrapped ciphertext still passes.
	wrapped := ct[:40] + "\n" + ct[40:]
	sealed, err := EncryptRequestV2("GET", "/x", nil, nil, Encapsulation{KEMCiphertext: wrapped, SharedSecret: ss}, nil)
	if err != nil || sealed.Envelope.KEM != wrapped {
		t.Fatalf("wrapped ciphertext: %v", err)
	}
}

// The hub pins the same vector; a drift in salt, label or order fails both suites.
func TestV2KeyScheduleMatchesThePinnedVector(t *testing.T) {
	c2s, s2c, err := DeriveV2Keys(make([]byte, 32), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(c2s) != "d443eb63dab3ae24d1c3c7ea022d229564c44ace58e2cdcc4a622de51adf1aa9" ||
		hex.EncodeToString(s2c) != "b22fe5e3f91412fd7a81a8c46dbf8f5ba54a565b688c8b52ad71335123c0e1b2" {
		t.Fatalf("c2s %x s2c %x", c2s, s2c)
	}
	if string(V2AssociatedData("ZXBo", "a2Vt")) != "ZXBo.a2Vt" {
		t.Fatal("associated data")
	}
}

func TestNodeBase64Decode(t *testing.T) {
	// Each expectation is Buffer.from(input, "base64") in Node 24.
	for _, c := range []struct{ in, want string }{
		{"QQ==", "41"}, {"QQ", "41"}, {"QQ=", "41"}, {"Q", ""}, {"QUJD", "414243"},
		{"QU JD", "414243"}, {"QU\nJD", "414243"}, {"QU*JD", "414243"}, {"QQ==QUJD", "41"},
		{"QUJD=QUJD", "414243"}, {"Q=Q", ""}, {"-_-_", "fbffbf"}, {"+/+/", "fbffbf"},
		{"QUI", "4142"}, {"QUJ=", "4142"}, {"QUJDR", "414243"}, {"QUJDRA", "41424344"},
		{"QUJDRA=x", "41424344"}, {"=QUJD", ""}, {"Q Q = =", "41"}, {"QU=JD", "41"},
	} {
		if got := hex.EncodeToString(nodeBase64Decode(c.in)); got != c.want {
			t.Errorf("nodeBase64Decode(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}
